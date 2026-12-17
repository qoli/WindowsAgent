"""First-party HTTPS for market reads and one hideout operation."""

import base64
import contextlib
import hashlib
import http.client
import io
import json
import os
import re
import secrets
import ssl
import time
from urllib.request import Request

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

import poe2_cookie_cdp
from poe2_evidence import StateError, read_input, require
from poe2_trade_limits import BUCKETS, locked_ledger, private_home

HOST = "www.pathofexile.com"
API = "/api/trade2/"
AGENT = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Safari/537.36"
INVALID = "MARKET_INVALID_RESPONSE"
COOKIE_NAMES = ("POESESSID", "cf_clearance")
COOKIE_VALUE = re.compile(r"[\x21-\x3a\x3c-\x7e]{1,4096}")


def _dotenv_unquote(value):
    value = (value or "").strip()
    if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
        value = value[1:-1]
    return value.replace("\\\\", "\\").replace('\\"', '"')


def read_dotenv(path):
    if not path.exists():
        return {}
    values = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith("#") or "=" not in stripped:
            continue
        key, value = stripped.split("=", 1)
        key = key.strip()
        if key:
            values[key] = _dotenv_unquote(value)
    return values


def resolve_cookie_header(path=None):
    raw = (os.environ.get("POE_COOKIE") or "").strip()
    if raw:
        return raw
    session = (os.environ.get("POESESSID") or "").strip()
    if session:
        clearance = (os.environ.get("POE_CF_CLEARANCE") or "").strip()
        return "POESESSID=" + session + (
            f"; cf_clearance={clearance}" if clearance else ""
        )
    try:
        values = read_dotenv(path or poe2_cookie_cdp.cookie_env_path())
    except (OSError, UnicodeError) as exc:
        raise StateError("TRADE_SESSION_INVALID") from exc
    raw = (values.get("POE_COOKIE") or "").strip()
    if raw:
        return raw
    session = (values.get("POESESSID") or "").strip()
    if not session:
        return ""
    clearance = (
        values.get("POE_CF_CLEARANCE") or values.get("cf_clearance") or ""
    ).strip()
    return "POESESSID=" + session + (
        f"; cf_clearance={clearance}" if clearance else ""
    )


def parse_cookie_header(raw):
    cookies = {}
    for part in raw.split(";"):
        part = part.strip()
        if not part:
            continue
        require("=" in part, "TRADE_SESSION_INVALID")
        key, value = part.split("=", 1)
        key, value = key.strip(), value.strip()
        require(
            key in COOKIE_NAMES
            and key not in cookies
            and COOKIE_VALUE.fullmatch(value or ""),
            "TRADE_SESSION_INVALID",
        )
        cookies[key] = value
    require("POESESSID" in cookies, "TRADE_SESSION_MISSING")
    return cookies


class TradeSession:
    """Cookie header read from the private trade profile (or POE_COOKIE in the environment).

    Run poe2_cookie_cdp.py from Arc to refresh the file. There is no separate
    cookie jar or automatic renewal.
    """

    def __init__(self, path=None):
        self.cookies = parse_cookie_header(resolve_cookie_header(path))
        self.header = "; ".join(
            f"{name}={self.cookies[name]}"
            for name in COOKIE_NAMES
            if name in self.cookies
        )
        # Stable opaque identity for this exact cookie value; never store it.
        self.revision = hashlib.sha256(self.header.encode("utf-8")).hexdigest()

    def ticket_cipher(self):
        # Domain separation from the stored revision. The cookie never
        # enters the ledger and the reference authenticates the market row.
        return AESGCM(
            hashlib.sha256(b"poe2-hideout-v1\0" + self.header.encode()).digest()
        )

    def authorize(self, request):
        require(
            request.type == "https"
            and request.host == HOST
            and request.selector.startswith(API),
            "TRADE_ORIGIN_MISMATCH",
        )
        request.add_header("Cookie", self.header)


REFRESHABLE_SESSION_ERRORS = (
    "TRADE_SESSION_MISSING",
    "TRADE_SESSION_INVALID",
    "MARKET_AUTH_REQUIRED",
)


def _refresh_session(previous=None, recover_challenge=False):
    try:
        poe2_cookie_cdp.refresh(
            poe2_cookie_cdp.cookie_env_path(),
            recover_challenge=recover_challenge,
        )
    except poe2_cookie_cdp.CookieRefreshError as exc:
        code = (
            "TRADE_LOGIN_REQUIRED"
            if exc.code in ("BROWSER_LOGIN_MISSING", "COOKIE_INVALID")
            else "TRADE_COOKIE_REFRESH_FAILED"
        )
        failure = StateError(code)
        failure.detail["reason"] = exc.code
        raise failure from exc
    try:
        session = TradeSession()
    except StateError as exc:
        failure = StateError("TRADE_LOGIN_REQUIRED")
        failure.detail["reason"] = "COOKIE_INVALID"
        raise failure from exc
    if (
        not recover_challenge
        and previous is not None
        and session.revision == previous.revision
    ):
        failure = StateError("TRADE_LOGIN_REQUIRED")
        failure.detail["reason"] = "COOKIE_UNCHANGED"
        raise failure
    return session


def _require_active(ledger, revision):
    try:
        ledger.require_active(revision)
    except StateError as exc:
        if exc.detail["code"] == "MARKET_AUTH_REQUIRED":
            failure = StateError("TRADE_LOGIN_REQUIRED")
            failure.detail["reason"] = "COOKIE_REJECTED"
            raise failure from exc
        raise


def _active_session(ledger):
    try:
        session = TradeSession()
        ledger.require_active(session.revision)
        return session
    except StateError as exc:
        if exc.detail["code"] not in REFRESHABLE_SESSION_ERRORS:
            raise
    session = _refresh_session()
    _require_active(ledger, session.revision)
    return session


def response_error(response):
    status = response.status
    if response.getheader("cf-mitigated", "").lower() == "challenge":
        return "MARKET_CHALLENGE"
    if status == 429:
        return "MARKET_RATE_LIMITED"
    if status == 401:
        return "MARKET_AUTH_REQUIRED"
    if status == 403:
        return "MARKET_ACCESS_DENIED"
    if status in (400, 422):
        return "MARKET_QUERY_REJECTED"
    if status != 200:
        return "MARKET_HTTP_ERROR"
    if (
        response.getheader("Content-Type", "").split(";")[0].strip().lower()
        != "application/json"
    ):
        return "MARKET_NOT_JSON"
    return None


def _declared_expiry(token):
    try:
        _, body, _ = token.split(".")
        payload = json.loads(base64.urlsafe_b64decode(body + "==="))
        if isinstance(payload, dict) and type(payload.get("exp")) is int:
            return payload["exp"]
    except (ValueError, RecursionError):
        pass
    return None


def ticket_expiry(token):
    # An unsigned reading can only shorten local retention. The site is
    # authoritative for token validity. Opaque tickets use the same cap.
    bound = time.time() + 300
    expiry = _declared_expiry(token)
    return bound if expiry is None else min(bound, expiry)


def _travel_error_details(response):
    # Never echo arbitrary server text, identifiers or the one-use token.
    mime = response.getheader("Content-Type", "").split(";")[0].strip().lower()
    if mime != "application/json":
        return {"responseKind": "html" if mime == "text/html" else "other"}
    try:
        raw = response.read(16385)
        if len(raw) > 16384:
            return {"responseKind": "oversized"}
        data = read_input(io.BytesIO(raw))
    except (StateError, OSError, http.client.HTTPException):
        # The HTTP rejection is already known, even on a truncated body.
        return {"responseKind": "unreadable"}
    error = data.get("error") if isinstance(data, dict) else None
    if not isinstance(error, dict):
        return {"responseKind": "json"}
    details = {"responseKind": "apiError"}
    code = error.get("code")
    if type(code) is int and -32768 <= code <= 32767:
        details["apiCode"] = code
    message = error.get("message")
    if isinstance(message, str):
        reason = {
            "token expired": "TOKEN_EXPIRED",
            "expired token": "TOKEN_EXPIRED",
            "invalid token": "INVALID_TOKEN",
            "item not found": "ITEM_NOT_FOUND",
            "listing not found": "LISTING_NOT_FOUND",
            "resource not found": "RESOURCE_NOT_FOUND",
            "player not found": "PLAYER_NOT_FOUND",
            "player is offline": "PLAYER_OFFLINE",
        }.get(message.strip().rstrip(".").casefold())
        if reason:
            details["reason"] = reason
    return details


def tls_category(error):
    # Never serialize a provider message, certificate, request URL or host.
    if isinstance(error, ssl.SSLCertVerificationError):
        return "CERTIFICATE_VERIFICATION"
    if isinstance(error, (ssl.SSLEOFError, ssl.SSLZeroReturnError)):
        return "CONNECTION_CLOSED"
    return {
        "CERTIFICATE_VERIFY_FAILED": "CERTIFICATE_VERIFICATION",
        "UNEXPECTED_EOF_WHILE_READING": "CONNECTION_CLOSED",
        "WRONG_VERSION_NUMBER": "PROTOCOL_VERSION",
        "TLSV1_ALERT_PROTOCOL_VERSION": "PROTOCOL_VERSION",
        "SSLV3_ALERT_HANDSHAKE_FAILURE": "HANDSHAKE_FAILURE",
        "NO_SHARED_CIPHER": "CIPHER_NEGOTIATION",
    }.get(getattr(error, "reason", None), "OTHER")


class TradeClient:
    def __init__(self, session, ledger):
        self.session = session
        self.ledger = ledger
        self.quotas = {}
        self._search_connection = None
        self.revision = session.revision
        self.ledger.require_active(self.revision)
        self.profile = ledger.bind(self.revision, secrets.token_hex(16))

    def close(self):
        if self._search_connection is not None:
            self._search_connection.close()
            self._search_connection = None

    def _adopt(self, session):
        _require_active(self.ledger, session.revision)
        self.session = session
        self.revision = session.revision
        self.profile = self.ledger.bind(self.revision, secrets.token_hex(16))

    def _request(self, bucket, path, payload=None, referer=None):
        refreshed = False
        while True:
            self.ledger.check(bucket)
            headers = {
                "Accept": "application/json",
                "User-Agent": AGENT,
                "X-Requested-With": "XMLHttpRequest",
                "Referer": referer or ("https://" + HOST + "/trade2"),
            }
            body = None
            if payload is not None:
                headers["Content-Type"] = "application/json"
                body = json.dumps(
                    payload, allow_nan=False, separators=(",", ":")
                ).encode()
            req = Request("https://" + HOST + API + path, data=body, headers=headers)
            self.session.authorize(req)
            # Only the immediately following listing read may reuse a search.
            reused = bucket == "fetch" and self._search_connection is not None
            if reused:
                conn, self._search_connection = self._search_connection, None
            else:
                self.close()
                conn = http.client.HTTPSConnection(HOST, timeout=5)
            try:
                conn.request(
                    req.get_method(),
                    req.selector,
                    body=body,
                    headers=dict(req.header_items()),
                )
                response = conn.getresponse()
                wait = self.ledger.observe(bucket, response.status, response.headers)
                code = response_error(response)
                if code == "MARKET_AUTH_REQUIRED":
                    self.ledger.reject(self.revision)
                    if bucket != "travel" and not refreshed:
                        try:
                            session = _refresh_session(self.session)
                            self._adopt(session)
                        except StateError as error:
                            error.detail.setdefault("httpStatus", response.status)
                            raise
                        refreshed = True
                        continue
                challenge_refresh_error = None
                if (
                    code == "MARKET_CHALLENGE"
                    and bucket != "travel"
                    and not refreshed
                ):
                    try:
                        session = _refresh_session(
                            self.session, recover_challenge=True
                        )
                        self._adopt(session)
                    except StateError as error:
                        if (
                            error.detail["code"] == "TRADE_COOKIE_REFRESH_FAILED"
                            and error.detail.get("reason") == "CHALLENGE_NOT_CLEARED"
                        ):
                            challenge_refresh_error = error.detail["reason"]
                        else:
                            error.detail.setdefault("httpStatus", response.status)
                            raise
                    else:
                        refreshed = True
                        continue
                if code:
                    failure = StateError(code)
                    failure.detail.update(httpStatus=response.status, bucket=bucket)
                    if challenge_refresh_error is not None:
                        failure.detail["refreshError"] = challenge_refresh_error
                    if response.status == 403 and bucket != "travel":
                        failure.detail["reusedSearchConnection"] = reused
                        ray = response.getheader("CF-Ray", "")
                        if re.fullmatch(r"[a-fA-F0-9]{16,32}(?:-[A-Z]{3})?", ray):
                            failure.detail["cfRay"] = ray
                    if bucket == "travel" and response.status in (400, 404, 410, 422):
                        failure.detail.update(_travel_error_details(response))
                    if wait:
                        failure.detail["retryAfterSeconds"] = wait
                    raise failure
                rules = {
                    r.strip().lower()
                    for r in response.getheader("X-Rate-Limit-Rules", "").split(",")
                }
                account = "account" in rules
                self.quotas[bucket] = "account" if account else "unconfirmed"
                if bucket != "travel":
                    if not account and not refreshed:
                        session = _refresh_session(self.session)
                        self._adopt(session)
                        refreshed = True
                        continue
                    require(account, "TRADE_ACCOUNT_QUOTA_UNCONFIRMED")
                try:
                    result = read_input(io.BytesIO(response.read(2**21 + 1)))
                except StateError as error:
                    raise StateError(INVALID) from error
                require(isinstance(result, dict), INVALID)
                if bucket == "search" and not response.will_close and response.isclosed():
                    self._search_connection = conn
                return result
            except TimeoutError as error:
                raise StateError("MARKET_TIMEOUT") from error
            except ssl.SSLError as error:
                failure = StateError("MARKET_TLS_ERROR")
                failure.detail.update(bucket=bucket, tlsCategory=tls_category(error))
                raise failure from None
            except (OSError, http.client.HTTPException) as error:
                raise StateError("MARKET_UNAVAILABLE") from error
            finally:
                if conn is not self._search_connection:
                    conn.close()

    def search(self, path, payload):
        self.ledger.check("fetch")
        return self._request("search", path, payload)

    def listings(self, path):
        return self._request("fetch", path)

    def remember_hideouts(self, tickets, gone_keys):
        cipher = self.session.ticket_cipher()
        sealed = []
        for key, token, listing_key in tickets:
            nonce = secrets.token_bytes(12)
            blob = cipher.encrypt(nonce, token.encode(), key.encode())
            sealed.append((key, nonce + blob, ticket_expiry(token), listing_key))
        self.ledger.remember_hideouts(sealed, gone_keys)

    def take_hideout(self, key):
        blob = self.ledger.take_hideout(key)
        require(isinstance(blob, bytes) and len(blob) > 28, "TRAVEL_UNAVAILABLE")
        try:
            return (
                self.session.ticket_cipher()
                .decrypt(blob[:12], blob[12:], key.encode())
                .decode()
            )
        except InvalidTag as exc:
            raise StateError("TRAVEL_UNAVAILABLE") from exc

    def travel(self, ticket, referer):
        expiry = _declared_expiry(ticket)
        sent = int(time.time())
        continuing = False
        try:
            result = self._request(
                "travel", "whisper", {"token": ticket}, referer=referer
            )
            # The official in-demand prompt returns a signed JS integer,
            # sometimes below INT32_MIN. Only this exact reply permits step 2.
            continuation = result.get("continue")
            if not (
                result.keys() == {"success", "continue"}
                and result["success"] is False
                and type(continuation) is int
                and 0 < abs(continuation) < 2**53
            ):
                return result
            continuing = True
            sent = int(time.time())
            require(expiry is None or expiry > sent, "TRAVEL_EXPIRED")
            result = self._request(
                "travel",
                "whisper",
                {"token": ticket, "continue": continuation},
                referer=referer,
            )
            # Never follow a second challenge or export either token.
            return result
        except StateError as exc:
            if continuing:
                exc.detail["phase"] = "continuation"
            if "responseKind" in exc.detail:
                # Unsigned hint only. Never infer server acceptance from it.
                exc.detail["declaredTtlSeconds"] = (
                    expiry - sent
                    if expiry is not None and 0 <= expiry < 2**32
                    else None
                )
            raise


@contextlib.contextmanager
def trade_client(*, travel=False):
    try:
        home = private_home()
        with locked_ledger(home) as ledger:
            # Travel cannot change the issuing session or open a browser.
            session = TradeSession() if travel else _active_session(ledger)
            with contextlib.closing(TradeClient(session, ledger)) as client:
                yield client
    except OSError as exc:
        raise StateError("TRADE_STORE_UNAVAILABLE") from exc


def status():
    """Inspect local readiness without validating an account over the network."""
    home = private_home()
    with locked_ledger(home) as ledger:
        try:
            _active_session(ledger)
            state = "PRESENT_UNVERIFIED"
        except StateError as exc:
            state = exc.detail["code"]
        return {
            "session": state,
            "network": False,
            "cooldownSeconds": {bucket: ledger.remaining(bucket) for bucket in BUCKETS},
        }
