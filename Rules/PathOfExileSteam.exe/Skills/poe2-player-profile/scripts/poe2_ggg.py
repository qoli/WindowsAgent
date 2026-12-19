"""Read PoE2 characters with the Harness's registered public OAuth client."""

import base64
from contextlib import closing
import hashlib
import hmac
import http.client
import http.server
import json
import math
import os
import re
from pathlib import Path
import secrets
import ssl
import sys
import time
from urllib.parse import quote, parse_qs, urlencode, urlsplit

from poe2_evidence import StateError, fields, number, read_input, require
from poe2_offline import private_dir, read_json, save_json, user_profile
from poe2_player_state import compose
from poe2_trade_limits import retry_after, windows

SCOPE = "account:characters"
SERVICE = "WindowsAgent/PoE2/" + SCOPE
ROSTER = "/character/poe2"


def stamp(at):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(at))


def registration():
    root = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    path = root / "windowsagent/companion/app.json"
    require(path.is_file() and not path.is_symlink(), "GGG_APP_NOT_CONFIGURED")
    private_dir(path.parent, create=False)
    stat = path.stat()
    require(
        path.is_absolute()
        and not path.resolve().is_relative_to(Path(__file__).resolve().parents[5])
        and stat.st_uid == os.getuid()
        and not stat.st_mode & 0o077,
        "GGG_PRIVATE_APP_REQUIRED",
    )
    cfg = read_json(path)
    fields(cfg, ["clientId", "contact", "port"])
    for text in (cfg["clientId"], cfg["contact"]):
        require(
            isinstance(text, str) and text and text.isascii() and text.isprintable(),
            "GGG_APP_INVALID",
        )
    require(number(cfg["port"], 1024, 65535), "GGG_APP_INVALID")
    return path, cfg


def arc(method, path):
    with closing(http.client.HTTPConnection("127.0.0.1", 9222, timeout=5)) as conn:
        conn.request(method, path)
        response = conn.getresponse()
        require(response.status == 200, "GGG_ARC_UNAVAILABLE")
        return read_input(response)


def consent(cfg):
    """Only AUTHORIZE may open this loopback PKCE flow. Never log a callback."""
    verifier, state = secrets.token_urlsafe(32), secrets.token_urlsafe(32)
    challenge = (
        base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest())
        .decode()
        .rstrip("=")
    )
    authority = "127.0.0.1:" + str(cfg["port"])
    redirect = "http://" + authority + "/callback"
    common = dict(client_id=cfg["clientId"], scope=SCOPE, redirect_uri=redirect)
    query = urlencode(
        dict(
            common,
            response_type="code",
            state=state,
            code_challenge=challenge,
            code_challenge_method="S256",
        )
    )
    result = []

    class Callback(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def setup(self):
            super().setup()
            self.connection.settimeout(3)

        def do_GET(self):
            url = urlsplit(self.path)
            if (
                self.headers.get("Host") != authority
                or url.path != "/callback"
                or url.scheme
                or url.netloc
                or len(url.query) > 8192
            ):
                self.send_error(404)
                return
            params = parse_qs(url.query, keep_blank_values=True)
            states, codes = params.get("state", []), params.get("code", [])
            if len(states) != 1 or not hmac.compare_digest(
                states[0].encode(), state.encode()
            ):
                self.send_error(400)
                return
            ok = "error" not in params and len(codes) == 1 and 0 < len(codes[0]) <= 4096
            result.append(codes[0] if ok else None)
            nonce = secrets.token_urlsafe(18)
            text = "已收到 GGG 授權回覆，可以關閉此分頁。" if ok else "授權未完成。"
            body = (
                f'<!doctype html><meta charset="utf-8"><title>PoE2</title>'
                f'<script nonce="{nonce}">history.replaceState(null,"","/done")</script><p>{text}</p>'
            ).encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header(
                "Content-Security-Policy",
                f"default-src 'none'; frame-ancestors 'none'; script-src 'nonce-{nonce}'",
            )
            self.end_headers()
            self.wfile.write(body)

    class Listener(http.server.HTTPServer):
        def handle_error(self, *args):
            pass

    with Listener(("127.0.0.1", cfg["port"]), Callback) as server:
        require(arc("GET", "/json/version").get("Browser"), "GGG_ARC_UNAVAILABLE")
        url = "https://www.pathofexile.com/oauth/authorize?" + query
        require(
            arc("PUT", "/json/new?" + quote(url, safe="")).get("type") == "page",
            "GGG_ARC_UNAVAILABLE",
        )
        server.timeout = 1
        end = time.monotonic() + 600
        while not result and time.monotonic() < end:
            server.handle_request()
    require(result, "GGG_CALLBACK_TIMEOUT")
    require(result[0], "GGG_CONSENT_DENIED")
    return dict(
        common, grant_type="authorization_code", code=result[0], code_verifier=verifier
    )


def check_limit(path):
    # All profile requests run under the existing cross-process app lock.
    if path.is_symlink() or path.exists():
        state = read_json(path)
        require(
            isinstance(state, dict)
            and type(state.get("until")) in (int, float)
            and 0 < state["until"] <= 10**12,
            "GGG_INVALID_COOLDOWN",
        )
        remaining = math.ceil(state["until"] - time.time())
        if remaining > 0:
            err = StateError("GGG_COOLDOWN")
            err.detail["retryAfterSeconds"] = remaining
            raise err


def observe_response(res, endpoint, limit_path):
    now = time.time()
    detail = dict(endpoint=endpoint, httpStatus=res.status, observedAt=stamp(now))
    kind = res.headers.get_content_type()
    if kind in ("application/json", "text/html", "text/plain"):
        detail["contentType"] = kind
    ray = res.getheader("CF-Ray", "")
    if re.fullmatch(r"[a-fA-F0-9]{12,32}(-[A-Z]{3})?", ray):
        detail["cfRay"] = ray
    challenge = res.getheader("cf-mitigated") == "challenge"
    if challenge:
        detail["cfMitigated"] = "challenge"
    policy = res.getheader("X-Rate-Limit-Policy", "")
    if re.fullmatch(r"[a-zA-Z0-9_.-]{1,100}", policy):
        detail["rateLimitPolicy"] = policy

    delay = 0
    for rule, maximum, used, period, penalty in windows(res.headers):
        detail.setdefault("rateLimits", []).append(
            dict(
                rule=rule,
                maximum=maximum,
                used=used,
                periodSeconds=period,
                restrictedSeconds=penalty,
            )
        )
        delay = max(delay, penalty)
        if maximum is not None and used >= maximum:
            delay = max(delay, period)
    retry = res.getheader("Retry-After", "")
    if retry or res.status == 429:
        delay = max(delay, retry_after(retry, now))
    if delay:
        save_json(limit_path, {"until": now + delay})
        detail["retryAfterSeconds"] = delay

    if res.status == 200 and not challenge:
        return
    code = "GGG_RATE_LIMITED" if res.status == 429 else f"GGG_HTTP_{res.status}"
    if challenge and res.status == 200:
        code = "GGG_CHALLENGE"
    err = StateError(code)
    err.detail.update(detail)
    if kind == "application/json" and not challenge:
        # Only expose numeric API codes, never bodies, messages or credentials.
        try:
            raw = res.read(65537)
            obj = json.loads(raw) if len(raw) <= 65536 else None
        except (ValueError, RecursionError, OSError, http.client.HTTPException):
            obj = None
        error = obj.get("error") if isinstance(obj, dict) else None
        if endpoint == "token" and res.status == 400 and error == "invalid_grant":
            err.detail["code"] = "GGG_INVALID_GRANT"
        elif isinstance(error, dict) and number(error.get("code"), 0):
            err.detail["gggCode"] = error["code"]
    raise err


def request(cfg, path, *, form=None, access=None):
    exchange = form is not None
    require(
        (exchange and access is None and path == "/oauth/token")
        or (
            not exchange
            and access
            and (path == ROSTER or path.startswith(ROSTER + "/"))
        ),
        "GGG_ENDPOINT",
    )
    endpoint = "token" if exchange else ("roster" if path == ROSTER else "character")
    limit_path = cfg["limit_path"]
    check_limit(limit_path)
    host = "www.pathofexile.com" if exchange else "api.pathofexile.com"
    headers = {
        "User-Agent": f"OAuth {cfg['clientId']}/1.0.0 (contact: {cfg['contact']})",
        "Accept": "application/json",
    }
    if exchange:
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    else:
        headers["Authorization"] = "Bearer " + access
    try:
        import certifi

        context = ssl.create_default_context()
        context.load_verify_locations(cafile=certifi.where())
        with closing(
            http.client.HTTPSConnection(host, timeout=20, context=context)
        ) as conn:
            conn.request(
                "POST" if exchange else "GET",
                path,
                body=urlencode(form).encode() if exchange else None,
                headers=headers,
            )
            res = conn.getresponse()
            observe_response(res, endpoint, limit_path)
            obj = read_input(res)
            require(isinstance(obj, dict), "GGG_INVALID_RESPONSE")
            return obj
    except (OSError, http.client.HTTPException) as exc:
        raise StateError("GGG_TRANSPORT") from exc


class Session:
    def __init__(self, cfg, store):
        self.cfg, self.store = cfg, store
        raw = store.get_password(SERVICE, cfg["clientId"])
        self.grant = json.loads(raw) if raw else {}
        require(isinstance(self.grant, dict), "GGG_GRANT_INVALID")

    def save(self, grant):
        raw = json.dumps(grant)
        self.store.set_password(SERVICE, self.cfg["clientId"], raw)
        require(
            self.store.get_password(SERVICE, self.cfg["clientId"]) == raw,
            "GGG_KEYCHAIN_WRITE",
        )
        self.grant = grant

    def status(self):
        expires = self.grant.get("expires", 0)
        return {
            "scope": SCOPE,
            "accessValid": expires > time.time(),
            "expiresAt": stamp(expires) if expires else None,
            "refreshAvailable": bool(self.grant.get("refresh")),
        }

    def access(self, *, authorize=False):
        if self.status()["accessValid"]:
            return self.grant["access"]
        refresh = self.grant.get("refresh")
        if refresh:
            form = dict(
                grant_type="refresh_token",
                client_id=self.cfg["clientId"],
                refresh_token=refresh,
            )
        else:
            require(authorize, "GGG_AUTH_REQUIRED")
            form = consent(self.cfg)
        start = time.time()
        try:
            reply = request(self.cfg, "/oauth/token", form=form)
        except StateError as exc:
            if refresh and exc.detail["code"] == "GGG_INVALID_GRANT":
                self.save({})
                raise StateError("GGG_AUTH_REQUIRED") from exc
            raise
        token, rotated, sub = (
            reply.get("access_token"),
            reply.get("refresh_token"),
            reply.get("sub"),
        )
        require(
            reply.get("scope") == SCOPE
            and reply.get("token_type", "bearer").lower() == "bearer"
            and isinstance(token, str)
            and token
            and token.isascii()
            and token.isprintable()
            and number(reply.get("expires_in"), 1, 365 * 86400)
            and (rotated is None or isinstance(rotated, str) and rotated)
            and (
                not refresh
                or rotated
                and rotated != refresh
                and sub == self.grant.get("sub")
            ),
            "GGG_INVALID_GRANT_RESPONSE",
        )
        self.save(
            dict(
                access=token,
                refresh=rotated,
                sub=sub,
                expires=start + reply["expires_in"],
                binding=self.grant["binding"] if refresh else secrets.token_hex(16),
            )
        )
        return token

    def read(self, path):
        for attempt in range(2):
            token = self.access()
            try:
                return request(self.cfg, path, access=token)
            except StateError as exc:
                if (
                    exc.detail["code"] != "GGG_HTTP_401"
                    or exc.detail.get("cfMitigated")
                    or "retryAfterSeconds" in exc.detail
                ):
                    raise
                if attempt or not self.grant.get("refresh"):
                    self.save({})
                    raise StateError("GGG_AUTH_REQUIRED") from exc
                self.save(dict(self.grant, access=None, expires=0))


def scrub(value):
    if isinstance(value, list):
        return [scrub(item) for item in value]
    if isinstance(value, dict):
        return {
            key: scrub(item)
            for key, item in value.items()
            if key
            not in {
                "id",
                "account",
                "accountName",
                "characterId",
                "owner",
                "access_token",
                "refresh_token",
                "token",
                "email",
            }
        }
    return value


def export(session, name):
    rows = session.read(ROSTER).get("characters")
    require(isinstance(rows, list), "GGG_INVALID_ROSTER")
    candidates = [row for row in rows if row.get("name") == name]
    require(
        len(candidates) == 1,
        "AMBIGUOUS_CHARACTER" if candidates else "CHARACTER_NOT_FOUND",
    )
    selected = candidates[0]
    require(
        isinstance(selected.get("id"), str)
        and selected["id"]
        and number(selected.get("level")),
        "GGG_INVALID_ROSTER",
    )
    binding = session.grant["binding"]
    ref = hashlib.sha256((binding + selected["id"]).encode()).hexdigest()

    def record(source):
        return dict(
            source=source,
            realm="poe2",
            accountBinding=binding,
            requestId=secrets.token_hex(16),
            fetchedAt=stamp(time.time()),
        )

    def identity(row):
        return dict(
            {k: row[k] for k in ("name", "class", "league", "level")}, characterRef=ref
        )

    roster = record("ggg.characters")
    roster["characters"] = [identity(selected)]
    detail = session.read(ROSTER + "/" + quote(name, safe="")).get("character")
    require(
        isinstance(detail, dict)
        and all(
            detail.get(k) == selected[k] for k in ("id", "name", "class", "league")
        ),
        "SUBJECT_MISMATCH",
    )
    profile = record("ggg.character")
    profile["character"] = identity(detail)
    profile["sections"] = {}
    for key in ("equipment", "skills"):
        items = detail.get(key)
        require(items is None or isinstance(items, list), "GGG_INVALID_SECTION")
        profile["sections"][key] = (
            dict(coverage="unknown")
            if items is None
            else dict(coverage="returned", items=scrub(items))
        )
    for key in (
        "experience",
        "classId",
        "ascendancyClass",
        "passives",
        "passiveSkills",
        "jewels",
        "stats",
    ):
        if key in detail:
            profile[key] = scrub(detail[key])
    return dict(selector={"name": name}, roster=roster, profile=profile)


def run(data):
    require(isinstance(data, dict))
    mode = data.get("mode")
    if "mode" in data:
        fields(data, ["mode"])
        require(mode in ("STATUS", "AUTHORIZE"))
    else:
        if "characterImage" in data:
            folder = user_profile(data["character"]["name"])
            require(read_json(folder / "snapshot.json") == data, "SNAPSHOT_MISMATCH")
            data = data["character"]
        fields(data, ["name"])
        name = data["name"]
        user_profile(name)
    require(sys.platform == "darwin", "GGG_MACOS_KEYCHAIN_REQUIRED")
    import fcntl

    try:
        import certifi
        from keyring.backends.macOS import Keyring
        from keyring.errors import KeyringError
    except ImportError as exc:
        raise StateError("GGG_DEPENDENCY_REQUIRED") from exc
    require(Path(certifi.where()).is_file(), "GGG_DEPENDENCY_REQUIRED")
    path, cfg = registration()
    # GGG refresh tokens are single-use. Serialize readers across processes.
    with path.open("rb") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise StateError("GGG_BUSY") from exc
        try:
            cfg["limit_path"] = path.with_name("profile-cooldown.json")
            session = Session(cfg, Keyring())
            if mode == "AUTHORIZE":
                session.access(authorize=True)
            if mode:
                return session.status()
            payload = export(session, name)
            state = compose(payload)
            dest = (
                private_dir(user_profile(name, create=True) / "data")
                / "poe_profile.json"
            )
            save_json(dest, payload)
            return state
        except KeyringError as exc:
            raise StateError("GGG_KEYCHAIN") from exc


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
    except (OSError, http.client.HTTPException):
        raise SystemExit(json.dumps({"error": {"code": "GGG_LOCAL_IO"}})) from None
    except (
        ValueError,
        TypeError,
        AttributeError,
        IndexError,
        KeyError,
        RecursionError,
    ):
        raise SystemExit(
            json.dumps({"error": {"code": "GGG_INVALID_RESPONSE"}})
        ) from None
