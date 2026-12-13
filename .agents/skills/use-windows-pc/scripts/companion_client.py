"""Read reviewed Skills over the configured PC connection. No redirects, persistent account data or downloaded code."""

import hashlib
import hmac
import http.client
import http.server
import ipaddress
import json
import os
import re
import tempfile
import socket
import ssl
import sys
import time
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


def digest(data):
    return hashlib.sha256(data).hexdigest()


IDENTITY = re.compile(r"[a-z0-9]+(?:[.-][a-z0-9]+)*")
OPERATION = re.compile(r"[a-z][a-z0-9-]+")
PIN = re.compile(r"[0-9a-f]{64}")
METADATA = {"id", "version", "description", "effects", "requiresForeground"}


def selection(meta):
    return meta["id"] + "@" + meta["version"]


def state_directory():
    root = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state")
    return root / "windowsagent" / "companion"


def validate_catalog(doc):
    if (
        not isinstance(doc, dict)
        or type(doc.get("protocol")) is not int
        or doc["protocol"] != 1
    ):
        raise SystemExit("Unsupported Skill catalog")
    fields = {"protocol", "skills", "accountSkill"}
    if set(doc) != fields:
        raise SystemExit("Unexpected Skill catalog fields")
    entries = doc.get("skills")
    if not isinstance(entries, list) or not (2 <= len(entries) <= 16):
        raise SystemExit("Unsupported Skill catalog")
    seen = set()
    for meta in entries:
        expected = METADATA | {"bundleSha256"}
        if not isinstance(meta, dict) or set(meta) != expected:
            raise SystemExit("Invalid Skill metadata")
        if (
            any(
                not isinstance(meta[k], str)
                or len(meta[k]) > 64
                or not IDENTITY.fullmatch(meta[k])
                for k in ("id", "version")
            )
            or meta["id"] in seen
        ):
            raise SystemExit("Invalid or duplicate Skill identity")
        seen.add(meta["id"])
        if (
            not isinstance(meta["description"], str)
            or not meta["description"].strip()
            or len(meta["description"].encode()) > 1024
        ):
            raise SystemExit("Invalid Skill description")
        if (
            meta["effects"] not in (["account.read"], ["public.read"])
            or (
                meta["id"] == doc["accountSkill"]
                and meta["effects"] != ["account.read"]
            )
            or meta["requiresForeground"] is not False
        ):
            raise SystemExit("Unsupported effects")
        if not isinstance(meta["bundleSha256"], str) or not PIN.fullmatch(
            meta["bundleSha256"]
        ):
            raise SystemExit("Invalid Skill digest")
    if not isinstance(doc.get("accountSkill"), str) or doc["accountSkill"] not in seen:
        raise SystemExit("Invalid account Skill")
    return doc


def release_pins():
    # The dynamic consent URL is outside the catalog. Both pins must come
    # from the local release, never from the peer or a selected guide.
    try:
        data = json.loads(Path(__file__).with_name("companion_trust.json").read_bytes())
        pins = data["catalogSha256"], data["authorizationSha256"]
        if all(PIN.fullmatch(pin) for pin in pins):
            return pins
    except (OSError, ValueError, KeyError, TypeError):
        pass
    raise SystemExit("Invalid Companion release pins")


REVIEWED_CATALOG, REVIEWED_AUTHORIZATION = release_pins()
PROTOCOL = "windowsagent-companion/1"
SERVER_NAME = "companion.windowsagent.invalid"
PRIVATE = tuple(
    ipaddress.ip_network(prefix)
    for prefix in (
        "127.0.0.0/8",
        "10.0.0.0/8",
        "172.16.0.0/12",
        "192.168.0.0/16",
        "100.64.0.0/10",
        "::1/128",
        "fc00::/7",
    )
)


def _dial(host, port):
    # Resolve the selected PC once per connection. Do not attempt a second
    # host, proxy, redirect, command or unencrypted request on failure.
    family, kind, proto, _, address = socket.getaddrinfo(
        host, port, type=socket.SOCK_STREAM
    )[0]
    if not any(ipaddress.ip_address(address[0]) in block for block in PRIVATE):
        raise SystemExit("Companion requires a trusted LAN address")
    sock = socket.socket(family, kind, proto)
    try:
        sock.settimeout(30)
        sock.connect(address)
        return sock
    except BaseException:
        sock.close()
        raise


def _upgrade(sock):
    sock.sendall(
        (
            "GET /v1/companion HTTP/1.1\r\nHost: windowsagent.invalid\r\n"
            f"Connection: Upgrade\r\nUpgrade: {PROTOCOL}\r\n\r\n"
        ).encode("ascii")
    )
    with http.client.HTTPResponse(sock) as response:
        response.begin()
        if response.status != 101:
            if (
                response.status == 503
                and response.read(128).strip() == b"COMPANION_IDENTITY_UNAVAILABLE"
            ):
                raise SystemExit("COMPANION_IDENTITY_UNAVAILABLE")
            raise SystemExit(f"COMPANION_UNAVAILABLE (HTTP {response.status})")
        pin = response.getheader("Companion-Certificate-SHA256", "")
        if (
            response.getheader("Upgrade") != PROTOCOL
            or response.getheader("Connection", "").lower() != "upgrade"
            or not PIN.fullmatch(pin)
        ):
            raise SystemExit("Invalid Companion upgrade")
        return pin


class Client:
    def __init__(self, origin, state):
        url = urlsplit(origin)
        if (
            url.scheme != "http"
            or not url.hostname
            or not url.port
            or url.username is not None
            or url.password is not None
            or url.path
            or url.query
            or url.fragment
        ):
            raise SystemExit("Invalid configured PC")
        self.host, self.port = url.hostname, url.port
        self.known = state / (digest(origin.encode()) + ".sha256")
        self.pin = None
        if self.known.exists():
            self.pin = self.known.read_text().strip()
            if not PIN.fullmatch(self.pin):
                raise SystemExit("Invalid saved Companion identity")
        self.bundle = REVIEWED_CATALOG

    def _remember(self, pin):
        # Public installation identity only, with the same first-use trust
        # boundary as the configured PC. Never overwrite a different key.
        if self.pin is not None:
            return
        self.known.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        with tempfile.NamedTemporaryFile(dir=self.known.parent, delete=False) as temp:
            temp.write((pin + "\n").encode("ascii"))
        try:
            try:
                os.link(temp.name, self.known)
            except FileExistsError:
                if self.known.read_text().strip() != pin:
                    raise SystemExit("Companion certificate mismatch")
            self.pin = pin
        finally:
            Path(temp.name).unlink()

    def request(self, path, payload=None, *, expected=None):
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        ctx.check_hostname = False
        ctx.verify_mode = ssl.CERT_NONE  # Compare exact DER before any inner HTTP.
        ctx.minimum_version = ssl.TLSVersion.TLSv1_3
        with _dial(self.host, self.port) as sock:
            pin = _upgrade(sock)
            if self.pin is not None and not hmac.compare_digest(self.pin, pin):
                raise SystemExit("Companion certificate mismatch")
            if self.pin is None and (
                path != "/v1/skills" or expected != REVIEWED_CATALOG
            ):
                raise SystemExit("Verify the Companion catalog first")
            conn = http.client.HTTPSConnection(SERVER_NAME, timeout=30, context=ctx)
            try:
                conn.sock = ctx.wrap_socket(sock, server_hostname=SERVER_NAME)
                conn.auto_open = False
                if not hmac.compare_digest(digest(conn.sock.getpeercert(True)), pin):
                    raise SystemExit("Companion certificate mismatch")
                body = None if payload is None else json.dumps(payload).encode()
                conn.request(
                    "GET" if body is None else "POST",
                    path,
                    body,
                    {"Content-Type": "application/json", "Connection": "close"},
                )
                response = conn.getresponse()
                data = response.read(2**22 + 1)
                if len(data) > 2**22:
                    raise SystemExit("Response too large")
                if response.status != 200:
                    if expected is not None or 300 <= response.status < 400:
                        raise SystemExit(
                            f"Companion request failed (HTTP {response.status})"
                        )
                    raise SystemExit(json.dumps(json.loads(data)))
                if expected is not None and not hmac.compare_digest(
                    digest(data), expected
                ):
                    raise SystemExit("Unreviewed Skill bundle or catalog")
                doc = json.loads(data)
                if self.pin is None:
                    validate_catalog(doc)
                    self._remember(pin)
                return doc
            finally:
                conn.close()

    def _catalog(self):
        return validate_catalog(self.request("/v1/skills", expected=self.bundle))

    def discover(self):
        return self._catalog()

    def _fetch(self, meta):
        base = "/v1/skills/{id}/versions/{version}".format(**meta)
        pin = meta["bundleSha256"]
        skill = self.request(base, expected=pin)
        if not isinstance(skill, dict) or any(
            skill.get(k) != meta[k] for k in METADATA
        ):
            raise SystemExit("Skill metadata changed")
        ops = skill.get("operations")
        if (
            not isinstance(skill.get("SKILL.md"), str)
            or not skill["SKILL.md"].strip()
            or not isinstance(ops, dict)
            or not 1 <= len(ops) <= 64
        ):
            raise SystemExit("Invalid Skill bundle")
        for name, op in ops.items():
            if (
                len(name) > 64
                or not OPERATION.fullmatch(name)
                or not isinstance(op, dict)
                or not all(
                    isinstance(op.get(k), dict) for k in ("inputSchema", "outputSchema")
                )
            ):
                raise SystemExit("Invalid Skill operation")
        return base, skill

    def select(self, selector=None, *, account=False):
        doc = self._catalog()
        for meta in doc["skills"]:
            owner = meta["id"] == doc["accountSkill"]
            match = owner if selector is None else selection(meta) == selector
            if not match:
                continue
            if account and not owner:
                raise SystemExit("Account Skill mismatch")
            base, skill = self._fetch(meta)
            return doc, base, skill
        raise SystemExit("SKILL_VERSION_OR_OPERATION_UNAVAILABLE")

    def load(self, selector=None):
        _, base, skill = self.select(selector)
        return base, skill

    def operation(self, path, payload, selector):
        if not isinstance(payload, dict):
            raise SystemExit("Operation requires a JSON object")
        reply = self.request(path, payload)
        if (
            not isinstance(reply, dict)
            or not isinstance(reply.get("requestId"), str)
            or not reply["requestId"]
            or not isinstance(reply.get("result"), dict)
            or (reply.get("skillId"), reply.get("version"))
            != tuple(selector.split("@"))
        ):
            raise SystemExit("Skill identity changed or invalid operation response")
        return reply

    def invoke(self, operation, payload, selector=None):
        base, skill = self.load(selector)
        if operation not in skill["operations"]:
            raise SystemExit("Undeclared operation")
        return self.operation(
            base + "/operations/" + operation, payload, selection(skill)
        )


def authorization_digest(owner, endpoint, scope):
    return digest(json.dumps([owner, endpoint, scope], separators=(",", ":")).encode())


def validate_authorization(url, config, owner):
    if not isinstance(url, str) or not re.fullmatch(r"[!-~]+", url) or "#" in url:
        raise SystemExit("Unexpected OAuth request")
    target = urlsplit(url)
    params = parse_qs(target.query, keep_blank_values=True)
    expected = {
        "client_id": [config["clientId"]],
        "response_type": ["code"],
        "redirect_uri": [f"http://127.0.0.1:{config['port']}/callback"],
        "code_challenge_method": ["S256"],
    }
    if (
        target.scheme != "https"
        or set(params) != set(expected) | {"scope", "state", "code_challenge"}
        or any(len(v) != 1 or not v[0] for v in params.values())
        or any(params[k] != v for k, v in expected.items())
        or not re.fullmatch(r"[\w-]{43}", params["code_challenge"][0], re.ASCII)
        or not hmac.compare_digest(
            authorization_digest(owner, url.partition("?")[0], params["scope"][0]),
            REVIEWED_AUTHORIZATION,
        )
    ):
        raise SystemExit("Unexpected OAuth request")
    return params["state"][0]


def login(client, config, owner):
    class Callback(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass  # A callback request contains a one-time code.

        def do_GET(self):
            target = urlsplit(self.path)
            params = parse_qs(target.query)
            if target.path != "/callback" or params.get("state") != [state]:
                self.send_error(400, "Invalid authorization callback")
                return
            if "error" in params or len(params.get("code", [])) != 1:
                self.server.denied = True
                self.send_error(400, "Authorization unsuccessful")
                return
            self.server.code = params["code"][0]
            self.send_response(200)
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            self.wfile.write(
                b"Callback received. Check the Companion client for authorization status."
            )

    with http.server.HTTPServer(("127.0.0.1", config["port"]), Callback) as server:
        server.code = None
        server.denied = False
        url = client.operation("/v1/account/begin", config, owner)["result"]["url"]
        state = validate_authorization(url, config, owner)
        print(url, file=sys.stderr, flush=True)
        deadline = time.monotonic() + 290
        while not server.code and time.monotonic() < deadline:
            server.timeout = 2
            server.handle_request()
            if server.denied:
                raise SystemExit("Account authorization denied")
        if not server.code:
            raise SystemExit("Callback timeout")
        return client.operation(
            "/v1/account/finish", {"code": server.code, "state": state}, owner
        )


def run(client, directory, command, operation=None, payload=None, selector=None):
    if selector is not None and command not in ("guide", "invoke"):
        raise SystemExit("Explicit Skill selection requires guide or invoke")
    if command == "catalog":
        return client.discover()
    if command == "guide":
        return client.load(selector)[1]
    if command in ("status", "login"):
        _, _, skill = client.select(account=True)
        owner = selection(skill)
        if command == "status":
            return client.operation("/v1/account/status", {}, owner)
        return login(client, json.loads((directory / "app.json").read_text()), owner)
    if command == "invoke":
        return client.invoke(operation, payload, selector)
    raise SystemExit("Expected catalog, guide, status, login, invoke")
