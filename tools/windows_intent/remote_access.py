"""One operator-registered native client, one pinned HTTPS and WSS origin.

The account grant belongs to WindowsAgent. No Desktop or CLI login lookup,
shared application IDs, command-line secrets, HTTP redirects or proxy discovery.
"""

import contextlib
from base64 import urlsafe_b64decode
from http.client import HTTPSConnection, HTTPException
import os
import re
import ssl
import stat
import time
from urllib.parse import quote, urlencode, urlsplit

from codex_rpc import TIMEOUT
from inbox import decode, locked, put, require
from remote_device import Controller, digest, opaque
from remote_grant import (
    Credentials,
    MacKey,
    interactive_grant,
    validated_grant,
    ENROLL_SCOPE,
)
from remote_socket import RelaySocket
from remote_wire import CLIENT_NAME, encode, environments, identifier, pair_request


def private_file(directory, name):
    path = directory / name
    try:
        meta = path.lstat()
    except FileNotFoundError:
        raise ValueError("remote_controller_not_provisioned") from None
    require(
        (stat.S_ISDIR(meta.st_mode) if not name else stat.S_ISREG(meta.st_mode))
        and meta.st_uid == os.getuid()
        and not meta.st_mode & 0o077
        and (not name or 0 < meta.st_size <= 128 * 1024),
        "private_remote_profile_required",
    )
    return path


def origin_url(origin):
    require(identifier(origin, 320), "invalid_remote_origin")
    try:
        url = urlsplit(origin)
        port = url.port
    except ValueError:
        raise ValueError("invalid_remote_origin") from None
    require(
        url.scheme == "https"
        and url.hostname
        and port != 0
        and re.fullmatch(r"[a-z0-9.-]+(?::[0-9]{1,5})?", url.netloc)
        and origin == "https://" + url.netloc,
        "invalid_remote_origin",
    )
    return url


def check_path(path):
    require(
        identifier(path, 512)
        and re.fullmatch(r"/[A-Za-z0-9_./~-]+", path)
        and not path.endswith("/")
        and "//" not in path
        and not {".", ".."}.intersection(path.split("/")),
        "invalid_remote_path",
    )


def parse_profile(data):
    require(
        type(data) is dict and type(data.get("version")) is int,
        "invalid_remote_profile",
    )
    url = origin_url(data.get("origin"))
    require(
        data["version"] == 3
        and set(data)
        == {
            "version",
            "origin",
            "control",
            "pair",
            "issuer",
            "appId",
            "authorize",
            "token",
            "scope",
            "accountUserId",
            "workspaceId",
            "redirectPort",
        },
        "invalid_remote_profile",
    )
    origin_url(data["issuer"])
    for name in ("control", "pair", "authorize", "token"):
        check_path(data[name])
    require(
        identifier(data["appId"], 256)
        and identifier(data["accountUserId"], 256)
        and identifier(data["workspaceId"], 256)
        and opaque(data["workspaceId"])
        and type(data["redirectPort"]) is int
        and (data["redirectPort"] == 0 or 1024 <= data["redirectPort"] <= 65535)
        and identifier(data["scope"], 512)
        and re.fullmatch(r"[a-zA-Z0-9._:/ -]+", data["scope"])
        and ENROLL_SCOPE not in data["scope"].split()
        and data["authorize"] != data["token"],
        "invalid_remote_profile",
    )
    return url


def tls_context():
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    tls.load_default_certs(ssl.Purpose.SERVER_AUTH)
    tls.minimum_version = ssl.TLSVersion.TLSv1_2
    return tls


def http(tls, url, method, path, *, headers=None, body=None, receipt=False):
    conn = HTTPSConnection(url.hostname, url.port, timeout=TIMEOUT, context=tls)
    try:
        with contextlib.closing(conn):
            conn.request(
                method,
                path,
                body=body,
                headers={
                    **(headers or {}),
                    "User-Agent": CLIENT_NAME,
                    "originator": CLIENT_NAME,
                },
            )
            with conn.getresponse() as reply:
                require(reply.status not in (401, 403), "remote_authorization_required")
                if receipt:
                    require(reply.status in (200, 204), "remote_request_unconfirmed")
                    return
                require(
                    reply.status == 200,
                    "remote_hosts_unavailable"
                    if method == "GET"
                    else "remote_request_failed",
                )
                raw = reply.read(262145)
                require(
                    len(raw) <= 262144,
                    "remote_hosts_too_large"
                    if method == "GET"
                    else "remote_response_too_large",
                )
                return decode(raw)
    except (HTTPException, OSError):
        raise ValueError(
            "remote_request_unconfirmed"
            if method != "GET"
            else "remote_relay_unavailable"
        ) from None


def codex_public_profile(*, accountUserId="pending", workspaceId="pending"):
    """Shared public Codex OAuth registration; endpoints confirmed live."""
    return dict(
        version=3,
        origin="https://chatgpt.com",
        control="/backend-api/codex/remote/control",
        pair="/backend-api/wham/remote/control/client/pair",
        issuer="https://auth.openai.com",
        appId="app_EMoamEEZ73f0CkXaXp7hrann",
        authorize="/oauth/authorize",
        token="/oauth/token",
        scope="openid profile email offline_access api.connectors.read api.connectors.invoke",
        accountUserId=accountUserId,
        workspaceId=workspaceId,
        redirectPort=0,
    )


def _jwt_claims(token):
    try:
        part = token.split(".")[1]
        part += "=" * (-len(part) % 4)
        import json

        claims = json.loads(urlsafe_b64decode(part))
        return claims if type(claims) is dict else {}
    except Exception:
        return {}


PENDING_BINDING = "account-setup"
PENDING_KEY_ID = "pending-account-refresh"


def pending_credentials():
    return Credentials(PENDING_BINDING, PENDING_KEY_ID)


def prepare_profile(root, *, cfg=None):
    """Phase 1 setup: player logs in once; derive and bind account/workspace IDs."""
    Credentials.check()
    directory = root / "remote-controller"
    require(not (directory / "enrollment.json").exists(), "remote_enrollment_exists")
    draft = dict(cfg or codex_public_profile())
    parse_profile(draft)
    tls = tls_context()
    grant = interactive_grant(
        draft,
        lambda fields: http(
            tls,
            origin_url(draft["issuer"]),
            "POST",
            draft["token"],
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=urlencode(fields).encode(),
        ),
    )
    require(opaque(grant.get("refresh_token")), "remote_refresh_required")
    claims = _jwt_claims(grant["access_token"]).get("https://api.openai.com/auth") or {}
    workspace = claims.get("chatgpt_account_id") or claims.get("account_id")
    user_id = (
        claims.get("chatgpt_account_user_id")
        or claims.get("account_user_id")
        or claims.get("user_id")
    )
    require(
        identifier(workspace, 256) and opaque(workspace) and identifier(user_id, 256),
        "remote_account_mismatch",
    )
    full = dict(draft, accountUserId=user_id, workspaceId=workspace)
    pending_store = pending_credentials()
    pending_store.save(grant["refresh_token"])
    try:
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        os.chmod(directory, 0o700)
        put(directory / "profile.json", full)
        os.chmod(directory / "profile.json", 0o600)
    except Exception:
        pending_store.clear()
        raise
    return local_status(root)


def local_status(root):
    """Report local prerequisites only. No Keychain or service calls."""
    directory = root / "remote-controller"
    result = dict(protocol=3, client="windowsagent", liveCheck=False)
    if not (directory / "profile.json").exists():
        return dict(result, state="profile_missing", next="setup-remote")
    private_file(directory, "")
    cfg = decode(private_file(directory, "profile.json").read_bytes())
    parse_profile(cfg)
    binding = digest(encode(sorted(cfg.items())).encode())
    if not (directory / "enrollment.json").exists():
        return dict(result, state="enrollment_required", next="enroll-remote")
    state = decode(private_file(directory, "enrollment.json").read_bytes())
    require(
        type(state) is dict and state.get("binding") == binding,
        "remote_profile_changed",
    )
    if state.get("state") != "enrolled":
        return dict(
            result, state="enrollment_unconfirmed", next="verify-remote-enrollment"
        )
    if (directory / "listing.json").exists():
        listing = decode(private_file(directory, "listing.json").read_bytes())
        if listing.get("binding") == binding and listing.get("identity") == state.get(
            "identity"
        ):
            result.update(lastListing=dict(count=listing["count"], at=listing["at"]))
    return dict(result, state="enrolled", next="remote-hosts")


class RelayAccess:
    def __init__(self, root, *, enrolling=False):
        self.directory = root / "remote-controller"
        private_file(self.directory, "")
        self.profile = cfg = decode(
            private_file(self.directory, "profile.json").read_bytes()
        )
        self.origin = parse_profile(cfg)
        self.tls = tls_context()
        self.authorization = {}
        self.binding = digest(encode(sorted(cfg.items())).encode())
        self.state = self.directory / "enrollment.json"
        if not enrolling:
            self._restore()

    def _exchange(self, fields):
        return http(
            self.tls,
            origin_url(self.profile["issuer"]),
            "POST",
            self.profile["token"],
            headers={"Content-Type": "application/x-www-form-urlencoded"},
            body=urlencode(fields).encode(),
        )

    def _use(self, grant):
        self.authorization = {
            "Authorization": "Bearer " + grant["access_token"],
            "ChatGPT-Account-Id": self.profile["workspaceId"],
        }

    def _request(self, method, path, data=None, *, receipt=False):
        return http(
            self.tls,
            self.origin,
            method,
            path,
            headers={
                "Content-Type": "application/json",
                **self.authorization,
            },
            body=encode(data).encode() if data is not None else None,
            receipt=receipt,
        )

    def _restore(self, *, verify_pending=False):
        with locked(self.directory):
            require(self.state.exists(), "remote_enrollment_required")
            state = decode(private_file(self.directory, self.state.name).read_bytes())
            require(
                type(state) is dict and state.get("binding") == self.binding,
                "remote_profile_changed",
            )
            if verify_pending:
                require(
                    state.get("state") == "pending", "remote_enrollment_not_pending"
                )
            else:
                require(
                    state.get("state") == "enrolled", "remote_enrollment_unconfirmed"
                )
            self.client = state["clientId"]
            key = MacKey(state["key"])
            self.device = Controller(
                self.profile["origin"], self.profile["accountUserId"], self.client, key
            )
            require(
                state.get("identity") == self.device.identity_hash,
                "remote_device_mismatch",
            )
            store = Credentials(self.binding, key.identifier)
            refreshed = validated_grant(
                self._exchange(
                    dict(
                        grant_type="refresh_token",
                        client_id=self.profile["appId"],
                        refresh_token=store.read(),
                    )
                ),
                self.profile["scope"],
            )
            if "refresh_token" in refreshed:
                store.save(refreshed["refresh_token"])
            self._use(refreshed)
            if verify_pending:
                # Verify the same device through a fresh proof. Never repeat
                # the original registration, claim a host or start a turn.
                self._session()
                put(self.state, dict(state, state="enrolled"))

    def verify_pending(self):
        self._restore(verify_pending=True)
        return dict(state="enrolled", protocol=3)

    def _account_grant(self, cfg):
        """Reuse Keychain refresh grant so retries only ask for step-up."""
        pending_store = pending_credentials()
        try:
            pending = pending_store.read()
        except ValueError:
            pending = None
        if opaque(pending):
            try:
                g = validated_grant(
                    self._exchange(
                        dict(
                            grant_type="refresh_token",
                            client_id=cfg["appId"],
                            refresh_token=pending,
                        )
                    ),
                    cfg["scope"],
                )
            except ValueError:
                g = None
            if g is not None:
                rt = g.get("refresh_token") or pending
                require(opaque(rt), "remote_refresh_required")
                pending_store.save(rt)
                return dict(g, refresh_token=rt)
        grant = interactive_grant(cfg, self._exchange)
        require(opaque(grant.get("refresh_token")), "remote_refresh_required")
        pending_store.save(grant["refresh_token"])
        return grant

    def enroll(self, *, grant=None):
        """Only the explicitly interactive command can create a new identity."""
        cfg = dict(self.profile)
        require(not self.authorization, "remote_authorization_already_active")
        with locked(self.directory):
            require(not self.state.exists(), "remote_enrollment_exists")
            MacKey.check()
            Credentials.check()
            if grant is None:
                grant = self._account_grant(cfg)
            require(opaque(grant.get("refresh_token")), "remote_refresh_required")
            self._use(grant)
            base = cfg["control"] + "/client/enroll"
            start = self._request("POST", base + "/start", {})
            auth_claims = (
                _jwt_claims(grant["access_token"]).get("https://api.openai.com/auth")
                or {}
            )
            candidates = {
                cfg["accountUserId"],
                auth_claims.get("chatgpt_account_user_id"),
                auth_claims.get("account_user_id"),
                auth_claims.get("user_id"),
            }
            candidates.discard(None)
            require(
                isinstance(start, dict)
                and start.get("account_user_id") in candidates
                and identifier(start.get("client_id")),
                "remote_account_mismatch",
            )
            if start["account_user_id"] != cfg["accountUserId"]:
                cfg["accountUserId"] = start["account_user_id"]
                put(self.directory / "profile.json", cfg)
                os.chmod(self.directory / "profile.json", 0o600)
                self.profile = dict(cfg)
                self.binding = digest(encode(sorted(cfg.items())).encode())
            key = MacKey.create()
            device = Controller(
                cfg["origin"], cfg["accountUserId"], start["client_id"], key
            )
            finish = base + "/finish"
            # Keep the refresh token in the pending Keychain slot before step-up
            # so a cancelled or timed-out device confirmation never forces a
            # second account login, without leaving a device-bound grant behind.
            pending_store = pending_credentials()
            pending_store.save(grant["refresh_token"])
            body = device.enrollment(
                start,
                finish,
                step_up=lambda: interactive_grant(cfg, self._exchange, step_up=True)[
                    "access_token"
                ],
            )
            record = dict(
                state="pending",
                binding=self.binding,
                clientId=device.client,
                key=key.reference,
                identity=device.identity_hash,
            )
            store = Credentials(self.binding, key.identifier)
            store.save(grant["refresh_token"])
            try:
                put(self.state, record)
            except Exception:
                store.clear()
                raise
            # From this point the service may have accepted the enrollment.
            # A lost reply keeps a pending record, never a blind re-enrollment.
            result = self._request("POST", finish, body)
            device.session(result)
            put(self.state, dict(record, state="enrolled"))
            try:
                pending_credentials().clear()
            except ValueError:
                pass
            return dict(state="enrolled", protocol=3)

    def list_hosts(self):
        path = (
            self.profile["control"]
            + "/clients/"
            + quote(self.client, safe="")
            + "/environments"
        )

        def fetch(cursor):
            query = {"limit": 100}
            if cursor is not None:
                query["cursor"] = cursor
            return self._request("GET", path + "?" + urlencode(query))

        return environments(fetch)

    def record_listing(self, count):
        put(
            self.directory / "listing.json",
            dict(
                binding=self.binding,
                identity=self.device.identity_hash,
                count=count,
                at=int(time.time()),
            ),
        )

    def pair(self, code):
        data = pair_request(self.client, code)
        try:
            self._request("POST", self.profile["pair"], data, receipt=True)
        except ValueError as exc:
            if str(exc) == "remote_request_unconfirmed":
                raise ValueError("remote_pair_unconfirmed") from None
            raise

    def _socket(self, path, headers):
        try:
            return RelaySocket("wss://" + self.origin.netloc + path, self.tls, headers)
        except TimeoutError:
            raise ValueError("remote_handshake_timeout") from None
        except ValueError as exc:
            if str(exc) in ("websockets_required", "websockets_version_unsupported"):
                raise
            raise ValueError("remote_relay_unavailable") from None
        except Exception:
            raise ValueError("remote_relay_unavailable") from None

    def _session(self):
        path = self.profile["control"] + "/client"
        finish = path + "/refresh/finish"
        start = self._request(
            "POST", path + "/refresh/start", {"client_id": self.client}
        )
        proof = self.device.enrollment(start, finish)
        session = self._request("POST", finish, proof)
        secret, _ = self.device.session(session)
        return path, session, secret

    def connect(self):
        path, session, secret = self._session()
        headers = {
            **self.authorization,
            "x-codex-client-id": self.client,
            "x-codex-protocol-version": "3",
            "x-codex-client-session-token": secret,
        }
        ws = self._socket(path, headers)
        try:
            event = decode(ws.recv(timeout=TIMEOUT))
            proof = self.device.connection(event, path, session)
            ws.send(encode(proof))
        except BaseException:
            with contextlib.suppress(Exception):
                ws.close()
            raise
        self.authorization.clear()
        return ws
