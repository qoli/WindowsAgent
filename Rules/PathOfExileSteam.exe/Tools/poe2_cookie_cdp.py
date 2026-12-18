"""Read the logged-in pathofexile.com cookie from Arc CDP into the private trade profile.

The script is only a cookie reader. It makes no trade request and prints no
cookie value. Run it while Arc is open with remote debugging enabled and the
pathofexile.com login is present in the browser. With --recover-challenge it
first reloads a pathofexile.com Arc page, clicks a visible Turnstile checkbox
through CDP when required, and waits for Cloudflare to settle before syncing
the cookie file.
"""

import argparse
import base64
import hashlib
import json
import os
import re
import socket
import struct
import sys
import tempfile
import time
import urllib.parse
import urllib.request
from pathlib import Path

from poe2_evidence import StateError
from poe2_paths import config_dir
from poe2_trade_limits import private_directory, private_file

SITE = "pathofexile.com"
POESESSID_PATTERN = re.compile(r"[A-Za-z0-9._~-]{1,4096}")
COOKIE_VALUE_PATTERN = re.compile(r"[\x21-\x3a\x3c-\x7e]{1,4096}")


class CookieRefreshError(Exception):
    def __init__(self, code, message):
        self.code = code
        self.message = message
        super().__init__(message)


def cookie_env_path():
    path = private_directory(config_dir()) / "market.env"
    private_file(path)
    return path


def _cdp_base(value=None):
    return (
        value or os.environ.get("POE2_CDP_BASE") or "http://localhost:9222"
    ).rstrip("/")


def _dotenv_quote(value):
    value = str(value or "").replace("\\", "\\\\").replace('"', '\\"')
    return f'"{value}"'


def _update_dotenv(path, updates):
    lines = path.read_text(encoding="utf-8").splitlines(keepends=True) if path.exists() else []
    seen = set()
    out = []
    for raw in lines:
        stripped = raw.strip()
        if not stripped or stripped.startswith("#") or "=" not in stripped:
            out.append(raw)
            continue
        key = stripped.split("=", 1)[0].strip()
        if key in updates:
            out.append(f"{key}={_dotenv_quote(updates[key])}\n")
            seen.add(key)
        else:
            out.append(raw)
    if out and not out[-1].endswith("\n"):
        out[-1] += "\n"
    if out and out[-1].strip():
        out.append("\n")
    for key, value in updates.items():
        if key not in seen:
            out.append(f"{key}={_dotenv_quote(value)}\n")
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(dir=path.parent, prefix=path.name + ".")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            stream.write("".join(out))
            stream.flush()
            os.fsync(stream.fileno())
        os.chmod(temporary, 0o600)
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)
    os.chmod(path, 0o600)


class _WebSocket:
    """Minimal masked client frame reader for local CDP JSON traffic."""

    def __init__(self, url, timeout=15.0):
        parsed = urllib.parse.urlparse(url)
        if parsed.scheme != "ws" or not parsed.hostname:
            raise ValueError(f"Unsupported CDP websocket URL: {url}")
        host = parsed.hostname
        port = parsed.port or 80
        self.sock = socket.create_connection((host, port), timeout=timeout)
        self.sock.settimeout(timeout)
        self.buffer = b""
        self.next_id = 1
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        target = parsed.path + ("?" + parsed.query if parsed.query else "")
        request = (
            f"GET {target} HTTP/1.1\r\n"
            f"Host: {host}:{port}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n\r\n"
        )
        self.sock.sendall(request.encode("ascii"))
        while b"\r\n\r\n" not in self.buffer:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise ConnectionError("CDP websocket closed during handshake")
            self.buffer += chunk
        head, self.buffer = self.buffer.split(b"\r\n\r\n", 1)
        lines = head.decode("latin-1").split("\r\n")
        if len(lines[0].split()) < 2 or lines[0].split()[1] != "101":
            raise ConnectionError(f"CDP websocket handshake failed: {lines[0]}")
        expected = base64.b64encode(
            hashlib.sha1(
                (key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode("ascii")
            ).digest()
        ).decode("ascii")
        headers = {}
        for line in lines[1:]:
            if ":" in line:
                name, value = line.split(":", 1)
                headers[name.strip().lower()] = value.strip()
        if headers.get("sec-websocket-accept") != expected:
            raise ConnectionError("CDP websocket handshake accept mismatch")

    def close(self):
        self.sock.close()

    def _read(self, size):
        while len(self.buffer) < size:
            chunk = self.sock.recv(max(4096, size - len(self.buffer)))
            if not chunk:
                raise ConnectionError("CDP websocket closed")
            self.buffer += chunk
        data, self.buffer = self.buffer[:size], self.buffer[size:]
        return data

    def _send_frame(self, opcode, payload):
        header = bytearray([0x80 | opcode])
        size = len(payload)
        if size < 126:
            header.append(0x80 | size)
        elif size < 65536:
            header.append(0x80 | 126)
            header += struct.pack(">H", size)
        else:
            header.append(0x80 | 127)
            header += struct.pack(">Q", size)
        mask = os.urandom(4)
        header += mask
        masked = bytes(value ^ mask[index % 4] for index, value in enumerate(payload))
        self.sock.sendall(bytes(header) + masked)

    def _recv_text(self):
        fragments = bytearray()
        while True:
            first, second = self._read(2)
            finished = first & 0x80
            opcode = first & 0x0F
            masked = second & 0x80
            size = second & 0x7F
            if size == 126:
                size = struct.unpack(">H", self._read(2))[0]
            elif size == 127:
                size = struct.unpack(">Q", self._read(8))[0]
            mask = self._read(4) if masked else None
            payload = self._read(size)
            if mask:
                payload = bytes(
                    value ^ mask[index % 4] for index, value in enumerate(payload)
                )
            if opcode == 0x8:
                raise ConnectionError("CDP websocket closed")
            if opcode == 0x9:
                self._send_frame(0xA, payload)
                continue
            if opcode == 0xA:
                continue
            if opcode in (0x0, 0x1):
                fragments += payload
                if finished:
                    return fragments.decode("utf-8")
            # Ignore binary frames; CDP JSON uses text frames.

    def call(self, method, params=None):
        message_id = self.next_id
        self.next_id += 1
        request = {"id": message_id, "method": method}
        if params is not None:
            request["params"] = params
        self._send_frame(0x1, json.dumps(request).encode("utf-8"))
        while True:
            message = json.loads(self._recv_text())
            if message.get("id") != message_id:
                continue
            if "error" in message:
                raise RuntimeError(f"CDP {method} failed: {message['error']}")
            return message.get("result") or {}


def _request_json(url, method="GET", timeout=5.0):
    request = urllib.request.Request(url, method=method)
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.loads(response.read(2**20).decode("utf-8"))


def _pathofexile_page(cdp_base):
    pages = _request_json(cdp_base + "/json/list")
    if not isinstance(pages, list):
        raise RuntimeError("CDP did not return page targets")
    candidates = [
        page
        for page in pages
        if isinstance(page, dict)
        and page.get("type") == "page"
        and isinstance(page.get("webSocketDebuggerUrl"), str)
        and page.get("webSocketDebuggerUrl")
        and "pathofexile.com" in str(page.get("url") or "")
        and "127.0.0.1" not in str(page.get("url") or "")
    ]
    if candidates:
        candidates.sort(key=lambda page: "trade2" not in str(page.get("url") or ""))
        return candidates[0], None
    new_url = (
        cdp_base
        + "/json/new?"
        + urllib.parse.quote("https://www.pathofexile.com/trade2", safe="")
    )
    try:
        created = _request_json(new_url, method="PUT")
    except Exception:
        created = _request_json(new_url)
    if not isinstance(created, dict) or not created.get("webSocketDebuggerUrl"):
        raise RuntimeError("Could not open an Arc pathofexile.com page")
    created["type"] = "page"
    return created, created.get("id")


def _site_cookies(client):
    result = client.call(
        "Network.getCookies", {"urls": ["https://www.pathofexile.com/"]}
    )
    cookies = result.get("cookies")
    if not isinstance(cookies, list):
        raise RuntimeError("CDP Network.getCookies returned no cookie list")
    return cookies


def _cookie_pair(cookies):
    return (
        pick_cookie(cookies, "POESESSID"),
        pick_cookie(cookies, "cf_clearance"),
    )


def _click_turnstile(client):
    """Click the visible Turnstile checkbox, including inside a closed shadow root."""
    document = client.call("DOM.getDocument", {"depth": -1, "pierce": True})
    root = document.get("root") if isinstance(document, dict) else None
    if not isinstance(root, dict):
        return False
    frames = []

    def walk(node):
        if not isinstance(node, dict):
            return
        attributes = node.get("attributes") or []
        attrs = {
            attributes[index]: attributes[index + 1]
            for index in range(0, len(attributes) - 1, 2)
        }
        if node.get("nodeName") == "IFRAME" and "challenges.cloudflare.com" in str(
            attrs.get("src") or ""
        ):
            frames.append(node.get("nodeId"))
        for child in node.get("children") or []:
            walk(child)
        for shadow in node.get("shadowRoots") or []:
            walk(shadow)

    walk(root)
    for node_id in frames:
        try:
            box = client.call("DOM.getBoxModel", {"nodeId": node_id})
            content = (box.get("model") or {}).get("content") or []
            if len(content) != 8:
                continue
            xs, ys = content[0::2], content[1::2]
            left, right = min(xs), max(xs)
            top, bottom = min(ys), max(ys)
            width, height = right - left, bottom - top
            if width < 40 or height < 20:
                continue
            x = left + min(30.0, max(14.0, width / 6.0))
            y = top + height / 2.0
            client.call(
                "Input.dispatchMouseEvent",
                {"type": "mouseMoved", "x": x, "y": y},
            )
            client.call(
                "Input.dispatchMouseEvent",
                {
                    "type": "mousePressed",
                    "x": x,
                    "y": y,
                    "button": "left",
                    "clickCount": 1,
                },
            )
            client.call(
                "Input.dispatchMouseEvent",
                {
                    "type": "mouseReleased",
                    "x": x,
                    "y": y,
                    "button": "left",
                    "clickCount": 1,
                },
            )
            return True
        except Exception:
            continue
    return False


def _reload_pathofexile_page(cdp_base):
    """Reload one Arc pathofexile.com page and wait for Cloudflare to settle."""
    page, created_id = _pathofexile_page(cdp_base)
    client = _WebSocket(page["webSocketDebuggerUrl"], timeout=15.0)
    try:
        try:
            client.call("Page.bringToFront")
        except Exception:
            pass
        try:
            client.call("DOM.enable")
        except Exception:
            pass
        before = client.call(
            "Runtime.evaluate",
            {"expression": "performance.timeOrigin", "returnByValue": True},
        )
        before_origin = (before.get("result") or {}).get("value")
        old_pair = _cookie_pair(_site_cookies(client))
        client.call("Page.reload", {"ignoreCache": True})
        expression = r"""(() => {
          const title = String(document.title || '');
          const text = String(document.body ? document.body.innerText : '').slice(0, 1000);
          const hasChlOpt = typeof window._cf_chl_opt !== 'undefined';
          const challengeFrame = !!document.querySelector('iframe[src*="challenges.cloudflare.com"], iframe[src*="turnstile"]');
          const challengeText = /Just a moment|Verify you are human|Checking your browser|Attention Required|請稍候|请稍候|正在執行安全驗證|正在验证|正在檢查|正在检查/i.test(title + ' ' + text);
          return {
            ready: document.readyState === 'complete',
            hasTitle: title.length > 0,
            challenge: hasChlOpt || challengeFrame || challengeText,
            timeOrigin: performance.timeOrigin
          };
        })()"""
        deadline = time.time() + 45.0
        saw_challenge = False
        normal_since = None
        stable_since = None
        last_pair = None
        challenge_origin = None
        last_click_at = 0.0
        click_attempts = 0
        while time.time() < deadline:
            now = time.time()
            try:
                result = client.call(
                    "Runtime.evaluate",
                    {"expression": expression, "returnByValue": True},
                )
                value = (result.get("result") or {}).get("value")
            except Exception:
                value = None
            if isinstance(value, dict) and value.get("timeOrigin") != before_origin:
                if value.get("challenge") is True:
                    saw_challenge = True
                    normal_since = None
                    stable_since = None
                    last_pair = None
                    origin = value.get("timeOrigin")
                    if origin != challenge_origin:
                        challenge_origin = origin
                        last_click_at = 0.0
                        click_attempts = 0
                    if click_attempts < 2 and now - last_click_at >= 5.0:
                        if _click_turnstile(client):
                            last_click_at = time.time()
                            click_attempts += 1
                        else:
                            # The Turnstile iframe is still loading; retry soon.
                            last_click_at = now - 4.5
                elif value.get("ready") and value.get("hasTitle") and value.get("challenge") is False:
                    if normal_since is None:
                        normal_since = now
                    try:
                        cookies = _site_cookies(client)
                        pair = _cookie_pair(cookies)
                    except Exception:
                        cookies = None
                        pair = None
                    if (
                        isinstance(pair, tuple)
                        and pair[0]
                        and pair[1]
                        and pair == last_pair
                    ):
                        if stable_since is None:
                            stable_since = now
                        quiet = 1.0
                        required = quiet
                        if saw_challenge and pair[1] == old_pair[1]:
                            # Give Cloudflare's clearance refresh a bounded grace period
                            # even if it reuses the old cookie value.
                            required = max(quiet, 3.0)
                        if stable_since + required <= now and normal_since + required <= now:
                            return cookies
                    else:
                        last_pair = pair
                        stable_since = now if pair else None
            time.sleep(0.25)
        raise CookieRefreshError(
            "CHALLENGE_NOT_CLEARED",
            "Arc pathofexile.com page did not clear the Cloudflare challenge.",
        )
    finally:
        client.close()
        if created_id:
            try:
                _request_json(cdp_base + "/json/close/" + urllib.parse.quote(str(created_id), safe=""))
            except Exception:
                pass

def fetch_cookies(cdp_base):
    cdp_base = cdp_base.rstrip("/")
    version = _request_json(cdp_base + "/json/version")
    websocket_url = version.get("webSocketDebuggerUrl") if isinstance(version, dict) else None
    if not isinstance(websocket_url, str) or not websocket_url:
        raise RuntimeError("CDP version endpoint did not expose a browser websocket URL")
    client = _WebSocket(websocket_url)
    try:
        result = client.call("Storage.getCookies", {})
    finally:
        client.close()
    cookies = result.get("cookies")
    if not isinstance(cookies, list):
        raise RuntimeError("CDP Storage.getCookies returned no cookie list")
    return cookies


def pick_cookie(cookies, name):
    matches = []
    for cookie in cookies:
        if not isinstance(cookie, dict) or cookie.get("name") != name:
            continue
        domain = str(cookie.get("domain") or "")
        if domain != SITE and not domain.endswith("." + SITE):
            continue
        value = cookie.get("value")
        if isinstance(value, str) and value:
            matches.append(cookie)
    if not matches:
        return ""

    def score(cookie):
        expires = cookie.get("expires")
        expires_number = int(expires) if isinstance(expires, (int, float)) else 0
        return (
            len(str(cookie.get("domain") or "")),
            len(str(cookie.get("path") or "")),
            expires_number,
        )

    return str(max(matches, key=score).get("value") or "")


def refresh(env_path=None, cdp_base=None, recover_challenge=False):
    """Read cookies from Arc CDP and update the env file. No secrets in result."""
    env_path = Path(env_path) if env_path else cookie_env_path()
    cdp_base = _cdp_base(cdp_base)
    cookies = None
    if recover_challenge:
        try:
            cookies = _reload_pathofexile_page(cdp_base)
        except CookieRefreshError:
            raise
        except Exception as exc:
            raise CookieRefreshError(
                "CDP_UNAVAILABLE", f"CDP page reload failed at {cdp_base}: {exc}"
            ) from exc
    if cookies is None:
        try:
            cookies = fetch_cookies(cdp_base)
        except Exception as exc:
            raise CookieRefreshError(
                "CDP_UNAVAILABLE", f"CDP cookie read failed at {cdp_base}: {exc}"
            ) from exc

    poesessid = pick_cookie(cookies, "POESESSID")
    cf_clearance = pick_cookie(cookies, "cf_clearance")
    if not poesessid:
        raise CookieRefreshError(
            "BROWSER_LOGIN_MISSING",
            "POESESSID not found for pathofexile.com. Log in through Arc first.",
        )
    if not POESESSID_PATTERN.fullmatch(poesessid):
        raise CookieRefreshError(
            "COOKIE_INVALID", "POESESSID has an unexpected format."
        )
    if cf_clearance and not COOKIE_VALUE_PATTERN.fullmatch(cf_clearance):
        raise CookieRefreshError(
            "COOKIE_INVALID", "cf_clearance has an unexpected format."
        )

    header = f"POESESSID={poesessid}"
    if cf_clearance:
        header += f"; cf_clearance={cf_clearance}"
    try:
        _update_dotenv(
            env_path,
            {
                "POESESSID": poesessid,
                "POE_CF_CLEARANCE": cf_clearance,
                "POE_COOKIE": header,
            },
        )
    except OSError as exc:
        raise CookieRefreshError(
            "ENV_WRITE_FAILED", f"Could not write cookie env file: {env_path}"
        ) from exc
    return {
        "envPath": str(env_path),
        "cookieCount": len(cookies),
        "cfClearance": bool(cf_clearance),
    }


def run(cdp_base, env_path, verbose=False, recover_challenge=False):
    try:
        result = refresh(env_path, cdp_base, recover_challenge=recover_challenge)
    except CookieRefreshError as exc:
        print(f"[ERROR] {exc.message}", file=sys.stderr)
        if exc.code == "BROWSER_LOGIN_MISSING":
            print(
                "[ACTION] Log in to pathofexile.com in Arc, then rerun.",
                file=sys.stderr,
            )
        elif exc.code == "CDP_UNAVAILABLE":
            print(
                "Hint: open Arc with --remote-debugging-port=9222 (see the arc-cdp-browser Skill).",
                file=sys.stderr,
            )
        return 2
    if verbose:
        print(
            f"[INFO] read {result['cookieCount']} browser cookies from {_cdp_base(cdp_base)}",
            file=sys.stderr,
        )
    print(
        f"[OK] wrote POE_COOKIE to {result['envPath']} "
        f"(cf_clearance={'yes' if result['cfClearance'] else 'no'})"
    )
    return 0


def main():
    parser = argparse.ArgumentParser(
        description="Read the logged-in pathofexile.com cookie from Arc CDP into .env"
    )
    parser.add_argument("--cdp-base", default="")
    parser.add_argument("--verbose", action="store_true")
    parser.add_argument("--recover-challenge", action="store_true")
    args = parser.parse_args()
    try:
        target = cookie_env_path()
    except StateError as exc:
        print(f"[ERROR] {exc.detail['code']}", file=sys.stderr)
        return 2
    return run(
        args.cdp_base,
        target,
        verbose=bool(args.verbose),
        recover_challenge=bool(args.recover_challenge),
    )


if __name__ == "__main__":
    raise SystemExit(main())
