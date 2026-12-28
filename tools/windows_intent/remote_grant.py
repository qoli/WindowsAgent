"""Interactive OAuth for an independently registered WindowsAgent native app.

No ambient login, shared application ID, browser cookies or tokens supplied on
the command line. Runs only when a player explicitly enrolls a new controller.
"""

from base64 import b64decode, b64encode
from http.server import BaseHTTPRequestHandler, HTTPServer
import os
from pathlib import Path
import secrets
import subprocess
import sys
import time
from urllib.parse import parse_qs, urlencode, urlsplit
import uuid
import webbrowser

from inbox import decode, require
from remote_device import digest, opaque
from remote_wire import CLIENT_NAME, encode

ENROLL_SCOPE = "codex.remote_control.enroll"
CALLBACK_PATH = "/auth/callback"


def native(operation, **params):
    script = Path(__file__).resolve().with_name("remote_key.swift")
    try:
        result = subprocess.run(
            ["/usr/bin/swift", str(script)],
            input=encode(dict(op=operation, **params)).encode(),
            env={"HOME": str(Path.home()), "PATH": "/usr/bin:/bin"},
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            timeout=20,
            cwd="/",
        )
        require(result.returncode == 0, "remote_secure_enclave_unavailable")
        return decode(result.stdout)
    except (OSError, subprocess.TimeoutExpired):
        raise ValueError("remote_secure_enclave_unavailable") from None


class MacKey:
    protection = "os_protected_nonextractable"

    @staticmethod
    def check():
        require(
            native("available").get("device") == "secure-enclave",
            "remote_secure_enclave_unavailable",
        )

    @classmethod
    def create(cls):
        return cls(dict(id=str(uuid.uuid4()), **native("create")))

    def __init__(self, reference):
        self.reference = reference
        self.identifier = reference["id"]
        self.public = b64decode(reference["public"], validate=True)

    def sign(self, data):
        reply = native(
            "sign",
            wrapped=self.reference["wrapped"],
            public=self.reference["public"],
            payload=b64encode(data).decode(),
        )
        return b64decode(reply["signature"], validate=True)


class Credentials:
    """Only the rotating grant for our own enrolled key lives in macOS Keychain."""

    @staticmethod
    def check():
        """Fail before opening a browser when Keychain is locked or not in GUI session."""
        backend = Credentials.backend()
        name = digest(encode(["preflight-probe", str(os.getpid())]).encode())
        try:
            backend.set_password("WindowsAgent.F9.Remote", name, "preflight-nonsecret")
            require(
                backend.get_password("WindowsAgent.F9.Remote", name)
                == "preflight-nonsecret",
                "remote_keychain_unavailable",
            )
            backend.delete_password("WindowsAgent.F9.Remote", name)
        except Exception:
            raise ValueError("remote_keychain_unavailable") from None

    @staticmethod
    def backend():
        try:
            from keyring.backends.macOS import Keyring
        except ImportError:
            raise ValueError("remote_keychain_required") from None
        return Keyring()

    def __init__(self, binding, key_id):
        self.keychain = self.backend()
        self.service = "WindowsAgent.F9.Remote"
        self.name = digest(encode([binding, key_id]).encode())

    def read(self):
        try:
            grant = self.keychain.get_password(self.service, self.name)
        except Exception:
            raise ValueError("remote_keychain_unavailable") from None
        require(opaque(grant), "remote_authorization_required")
        return grant

    def save(self, grant):
        require(opaque(grant), "remote_authorization_required")
        try:
            self.keychain.set_password(self.service, self.name, grant)
        except Exception:
            raise ValueError("remote_keychain_unavailable") from None

    def clear(self):
        try:
            self.keychain.delete_password(self.service, self.name)
        except Exception:
            raise ValueError("remote_keychain_unavailable") from None


def callback_result(target, state, issuer):
    url = urlsplit(target)
    require(
        not url.scheme
        and not url.netloc
        and url.path == CALLBACK_PATH
        and not url.fragment,
        "invalid_remote_callback",
    )
    try:
        params = parse_qs(
            url.query, keep_blank_values=True, strict_parsing=True, max_num_fields=12
        )
    except ValueError:
        raise ValueError("invalid_remote_callback") from None
    require(
        params.get("state") == [state]
        and params.get("iss", [issuer]) == [issuer]
        and all(len(entries) == 1 for entries in params.values()),
        "invalid_remote_callback",
    )
    require(
        "error" not in params and opaque(params.get("code", [None])[0]),
        "remote_authorization_required",
    )
    return params["code"][0]


def interactive_grant(config, exchange, *, step_up=False):
    require(sys.stdin.isatty() and sys.stderr.isatty(), "local_terminal_required")
    verifier = secrets.token_urlsafe(48)
    state = secrets.token_urlsafe(32)
    issuer = config["issuer"]
    scope = ENROLL_SCOPE if step_up else config["scope"]

    class Callback(BaseHTTPRequestHandler):
        def setup(self):
            super().setup()
            self.connection.settimeout(3)

        def log_message(self, *_):
            pass

        def do_GET(self):
            req_path = urlsplit(self.path).path
            host_hdr = self.headers.get("Host")
            if host_hdr != address or not self.path.startswith(CALLBACK_PATH + "?"):
                print(
                    f"[callback-debug] ignored request: host={host_hdr!r} expected={address!r} path={req_path!r} (expected {CALLBACK_PATH})",
                    file=sys.stderr,
                    flush=True,
                )
                self.reply(
                    404,
                    "Wrong callback URL or old login tab. Close this tab and use the newest browser tab opened for WindowsAgent.",
                )
                return
            try:
                self.server.result = callback_result(self.path, state, issuer)
            except ValueError as exc:
                self.server.result = exc
                print(
                    f"[callback-debug] rejected callback: {exc}",
                    file=sys.stderr,
                    flush=True,
                )
                self.reply(
                    400,
                    "Callback rejected (state or authorization check failed). Return to the terminal to see the error.",
                )
                return
            print("[callback-debug] callback accepted", file=sys.stderr, flush=True)
            self.reply(200, "Return to the WindowsAgent terminal for the result.")

        def reply(self, status, message):
            payload = message.encode()
            self.send_response(status)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.send_header("Content-Length", str(len(payload)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.end_headers()
            self.wfile.write(payload)

    class Loopback(HTTPServer):
        allow_reuse_address = True

        def handle_error(self, *_):
            pass

    candidates = []
    for port in ([config["redirectPort"]] if config["redirectPort"] else []) + [
        1455,
        1457,
    ]:
        if port not in candidates:
            candidates.append(port)
    server = None
    for port in candidates:
        try:
            server = Loopback(("127.0.0.1", port), Callback)
            break
        except OSError:
            continue
    require(server is not None, "remote_callback_port_busy")
    with server:
        server.timeout = 1
        server.result = None
        address = f"127.0.0.1:{server.server_port}"
        callback = f"http://{address}{CALLBACK_PATH}"
        query = dict(
            response_type="code",
            client_id=config["appId"],
            originator=CLIENT_NAME,
            redirect_uri=callback,
            code_challenge_method="S256",
            code_challenge=digest(verifier.encode()),
            scope=scope,
            state=state,
        )
        if step_up:
            query.update(reauth="remote_control", max_age="0")
        url = issuer + config["authorize"] + "?" + urlencode(query)
        print(
            f"Confirm {scope} for {CLIENT_NAME} at {issuer}.",
            file=sys.stderr,
            flush=True,
        )
        require(webbrowser.open(url, new=2), "remote_browser_unavailable")
        end = time.monotonic() + 300
        while server.result is None and time.monotonic() < end:
            server.handle_request()
        if isinstance(server.result, ValueError):
            raise server.result
        require(server.result is not None, "remote_authorization_timeout")
        fields = dict(
            grant_type="authorization_code",
            client_id=config["appId"],
            code=server.result,
            code_verifier=verifier,
            redirect_uri=callback,
        )
    return validated_grant(exchange(fields), scope)


def validated_grant(data, expected_scope):
    require(
        type(data) is dict
        and data.get("token_type", "Bearer") in ("bearer", "Bearer")
        and opaque(data.get("access_token"))
        and (
            "expires_in" not in data
            or (type(data["expires_in"]) is int and data["expires_in"] > 0)
        )
        and (
            "scope" not in data
            or (
                type(data["scope"]) is str
                and sorted(data["scope"].split()) == sorted(expected_scope.split())
            )
        ),
        "remote_authorization_required",
    )
    return data
