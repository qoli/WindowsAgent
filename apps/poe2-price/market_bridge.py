"""Mac companion for the existing authenticated, read-only PoE2 market client.

Connect outward to WindowsAgent SFTP. Never accept a URL, command, free-form
search, arbitrary stat ID, or path from the PC. No listener or cookie export.
"""

from concurrent.futures import ThreadPoolExecutor
from contextlib import suppress
import fcntl
import json
import math
import os
from pathlib import Path
import re
import select
import sqlite3
import subprocess
import sys
import tempfile
import time
import tty

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
HARNESS = ROOT / "Rules" / "PathOfExileSteam.exe" / "Tools" / "harness.sh"
CLIENT = Path.home() / ".agents/skills/use-windows-pc/scripts/sftp.sh"
STATE = Path.home() / ".local/state/poe2-price"
STATS = {
    "str": "pseudo.pseudo_total_strength",
    "dex": "pseudo.pseudo_total_dexterity",
    "int": "pseudo.pseudo_total_intelligence",
    "life": "pseudo.pseudo_total_life",
    "res": "pseudo.pseudo_total_elemental_resistance",
    "ms": "explicit.stat_2250533757",
}
EQUIPMENT = {"dps", "ar", "es", "ev", "spirit", "crit"}


def require(condition):
    if not condition:
        raise ValueError("invalid price request")


def build(
    req, league, known, variants=frozenset(), jewel_bases=frozenset(), jewel_ids=None
):
    require(
        isinstance(req, dict)
        and set(req) - {"name", "anyCorruption"}
        == {
            "id",
            "at",
            "league",
            "base",
            "rarity",
            "corrupted",
            "unidentified",
            "filters",
        }
    )
    require(isinstance(req["id"], str) and re.fullmatch("[0-9a-f]{32}", req["id"]))
    require(type(req["at"]) is int and -4 <= time.time() - req["at"] < 14)
    require(req["league"] == league and isinstance(req["base"], str))
    rarity = req["rarity"]
    if rarity in ("unique", "gem"):
        require(isinstance(req.get("name", ""), str))
        require((rarity, req.get("name", ""), req["base"]) in variants)
        require(not req["filters"])
    else:
        require(rarity in ("rare", "magic", "normal") and req["base"] in known)
    require(rarity == "unique" or ("anyCorruption" not in req and "name" not in req))
    require(type(req.get("anyCorruption", False)) is bool)
    require(type(req["corrupted"]) is bool and type(req["unidentified"]) is bool)
    fields = {
        "type_filters": {"filters": {"rarity": {"option": req["rarity"]}}},
        "misc_filters": {
            "filters": {
                "corrupted": {"option": str(req["corrupted"]).lower()},
                "identified": {"option": str(not req["unidentified"]).lower()},
            }
        },
    }
    query = {"status": {"option": "securable"}, "type": req["base"], "filters": fields}
    if rarity == "unique":
        require(not req["unidentified"] and bool(req["name"]))
        query["name"] = req["name"]
        if req.get("anyCorruption"):
            del fields["misc_filters"]["filters"]["corrupted"]
    elif rarity == "gem":
        query["filters"] = {
            "misc_filters": {
                "filters": {"corrupted": {"option": str(req["corrupted"]).lower()}}
            }
        }
    filters = [] if req["filters"] is None else req["filters"]
    require(isinstance(filters, list) and len(filters) <= 3)
    equipped, stats, seen = {}, [], set()
    for f in filters:
        require(isinstance(f, dict) and set(f) == {"key", "min"})
        k, n = f["key"], f["min"]
        require(
            type(n) is int and 0 < n <= 50000 and isinstance(k, str) and k not in seen
        )
        seen.add(k)
        if k in STATS:
            stats.append({"id": STATS[k], "value": {"min": n}})
        elif jewel_ids and k in jewel_ids:
            require(
                req["base"] in jewel_bases
                and rarity in ("magic", "rare")
                and not req["unidentified"]
                and n <= 999
            )
            stats.append({"id": jewel_ids[k], "value": {"min": n}})
        elif k in ("ilvl", "quality"):
            require(n <= 100)
            fields["type_filters"]["filters"][k] = {"min": n}
        elif k in EQUIPMENT:
            equipped[k] = {"min": n}
        else:
            raise ValueError("unknown metric")
    if equipped:
        fields["equipment_filters"] = {"filters": equipped}
    if stats:
        query["stats"] = [{"type": "and", "filters": stats}]
    return {"league": league, "query": query, "limit": 5, "sort": {"price": "asc"}}


def market(payload):
    """Project just the question's listing sample. Discard sellers, IDs and travel data."""
    p = subprocess.run(
        [str(HARNESS), "market"],
        input=json.dumps(payload).encode(),
        cwd=ROOT,
        capture_output=True,
        timeout=12,
    )
    if p.returncode:
        error = json.loads(p.stderr)["error"]
        code = str(error["code"])
        kind = (
            "LIMIT"
            if "RATE" in code or "COOLDOWN" in code
            else (
                "LOGIN"
                if "LOGIN" in code or "AUTH" in code
                else "CHALLENGE"
                if "CHALLENGE" in code
                else "MARKET"
            )
        )
        wait = error.get("retryAfterSeconds") or 0
        return {"error": kind, "wait": max(0, math.ceil(wait))}
    data = json.loads(p.stdout)
    require(data["league"] == payload["league"])
    require(type(data["total"]) is int and data["total"] >= 0)
    require(
        isinstance(data["listings"], list) and len(data["listings"]) <= payload["limit"]
    )
    offers = []
    for row in data["listings"]:
        require(isinstance(row, dict) and not row.get("gone"))
        price = row.get("price") or {}
        require(isinstance(price, dict))
        amount, currency = price.get("amount"), price.get("currency")
        if (
            type(amount) in (float, int)
            and math.isfinite(amount)
            and 0 < amount < 1e10
            and isinstance(currency, str)
            and re.fullmatch("[a-z0-9-]{1,38}", currency)
        ):
            offers.append({"amount": amount, "currency": currency})
    return {
        "offers": offers,
        "total": data["total"],
        "partial": data["coverage"] != "complete" or len(offers) != data["returned"],
    }


class Channel:
    def __init__(self, directory, scratch):
        require(re.fullmatch(r"/[A-Za-z]:/[^\\\r\n\"*?[\]]+/PoE2Price", directory))
        self.root, self.scratch = directory, scratch
        master, slave = os.openpty()
        self.master = master
        tty.setraw(slave)
        try:
            self.child = subprocess.Popen(
                [str(CLIENT), "-q", "-b", "-"],
                cwd=scratch,
                stdin=subprocess.PIPE,
                stdout=slave,
                stderr=slave,
                env={**os.environ, "LC_ALL": "C"},
            )
        finally:
            os.close(slave)
        self.buf = b""

    def close(self):
        with suppress(OSError):
            self.child.stdin.close()
        try:
            self.child.wait(2)
        except subprocess.TimeoutExpired:
            self.child.kill()
            self.child.wait()
        os.close(self.master)

    def send(self, command):
        self.child.stdin.write((command + "\n@pwd\n").encode())
        self.child.stdin.flush()
        stop = time.monotonic() + 6
        while b"Remote working directory: " not in self.buf or not self.buf.endswith(
            b"\n"
        ):
            if (
                len(self.buf) > 256 * 1024
                or not select.select(
                    [self.master], [], [], max(0, stop - time.monotonic())
                )[0]
            ):
                raise TimeoutError
            chunk = os.read(self.master, 8192)
            if not chunk:
                raise OSError
            self.buf += chunk
        reply, self.buf = self.buf, b""
        return (
            reply.split(b"Remote working directory: ")[0]
            .decode("utf8", "replace")
            .strip()
        )

    def read(self):
        path = self.root + "/query.json"
        info = self.send(f'-@ls -ln "{path}"')
        if "not found" in info or "No such file" in info:
            return None
        parts = info.split()
        if (
            not info.startswith("-")
            or len(parts) < 5
            or not parts[4].isdigit()
            or not 1 <= int(parts[4]) <= 2048
        ):
            raise OSError("unable to stat query")
        dest = self.scratch / "in"
        dest.unlink(missing_ok=True)
        self.send(f'-@get "{path}" in')
        if not dest.exists():
            return None
        with dest.open("rb") as fp:
            body = fp.read(2049)
        dest.unlink()
        require(len(body) <= 2048)
        try:
            return json.loads(body)
        except (ValueError, RecursionError):
            return None

    def reply(self, req, result):
        target = self.root + "/offer-" + req["id"]
        path = self.scratch / "out"
        path.write_bytes(
            json.dumps(
                dict(result, id=req["id"], at=int(time.time()), league=req["league"]),
                allow_nan=False,
            ).encode()
        )
        self.send(f'@put out "{target}.part"\n@rename "{target}.part" "{target}.json"')
        path.unlink()


def log(msg):
    print(time.strftime("%H:%M:%S"), msg, flush=True)


def is_frame(req, settings):
    if not isinstance(req, dict) or req.get("mode") != "tooltip":
        return False
    require(set(req) == {"mode", "id", "league", "at", "atMs", "pid", "trigger"})
    require(
        (req["trigger"] == "F7" and settings.get("directOCR") is True)
        or (req["trigger"] == "timeout" and settings.get("tooltipOnTimeout") is True)
    )
    require(
        req["league"] == settings["league"]
        and type(req["pid"]) is int
        and 0 < req["pid"] < 2**32
    )
    require(
        type(req["at"]) is int
        and type(req["atMs"]) is int
        and req["atMs"] // 1000 == req["at"]
    )
    require(-4 <= time.time() - req["atMs"] / 1000 < 2)
    require(isinstance(req["id"], str) and re.fullmatch("[0-9a-f]{32}", req["id"]))
    return True


def cached_price(req, settings, journals):
    require(journals is not None and settings.get("priceCache") is True)
    require(set(req) == {"id", "at", "league", "mode", "itemKey", "source", "checkId"})
    require(req["league"] == settings["league"] and req["mode"] == "cache")
    require(req["source"] in ("ocr", "clipboard"))
    require(type(req["at"]) is int and -4 <= time.time() - req["at"] < 6)
    for key, size in (("id", 32), ("checkId", 32), ("itemKey", 64)):
        require(
            isinstance(req[key], str)
            and len(req[key]) == size
            and re.fullmatch("[0-9a-f]+", req[key])
        )
    return journals.store.cached(
        req["league"],
        req["source"],
        req["itemKey"],
        int(time.time() * 1000000),
        req["checkId"],
    )


class MarketWorker:
    """One market call at a time, without delaying a new F7 observation."""

    def __init__(self, executor):
        self.executor = executor
        self.active = None
        self.next_market = 0
        self.limited_until = 0

    def poll(self, req, channel, now):
        if not self.active or not self.active[1].done():
            return
        original, task = self.active
        self.active = None
        try:
            result = task.result()
        except (
            KeyError,
            ValueError,
            TypeError,
            OSError,
            OverflowError,
            subprocess.TimeoutExpired,
        ):
            result = {"error": "MARKET"}
        if result.get("wait"):
            self.limited_until = now + result["wait"]
        log(result.get("error", "sample " + str(len(result.get("offers", [])))))
        if req == original and now - original["at"] < 15:
            channel.reply(original, result)

    def submit(self, req, payload, channel, now):
        if now < self.limited_until:
            channel.reply(
                req, {"error": "LIMIT", "wait": math.ceil(self.limited_until - now)}
            )
            return True
        if self.active or now < self.next_market:
            # Recheck the latest request on each pass. Never queue an obsolete
            # item behind a slow listing query.
            return False
        self.next_market = now + 3
        self.active = (req, self.executor.submit(market, payload))
        return True


def serve(state=STATE):
    os.umask(0o077)
    settings = json.loads((state / "connection.json").read_text())
    bases = json.loads((state / "bases.json").read_text())
    known = {x["EN"] for x in bases}
    jewel_bases = {x["EN"] for x in bases if x["Group"] == "jewel"}
    jewel_ids = {
        x["key"]: x["id"]
        for x in json.loads((state / "jewels.json").read_text()).values()
    }
    require(
        bool(jewel_ids)
        and all(
            re.fullmatch(r"j[0-9]{1,10}", key) and stat == "explicit.stat_" + key[1:]
            for key, stat in jewel_ids.items()
        )
    )
    variants = {
        (x["Rarity"], x["NameEN"], x["BaseEN"])
        for x in json.loads((state / "variants.json").read_text())
    }
    lock = (state / "bridge.lock").open("a+")
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        log("Bridge already running")
        return
    lock.truncate(0)
    lock.write(str(os.getpid()))
    lock.flush()
    journals = None
    if settings.get("logItems") or settings.get("logQuotes"):
        from history import Journals

        journals = Journals(state, settings["league"])
    seen = {}
    reader = None
    backoff = 1
    drain_at = 0
    with (
        tempfile.TemporaryDirectory(prefix="poe-price-") as work,
        ThreadPoolExecutor(max_workers=1) as executor,
    ):
        worker = MarketWorker(executor)
        while True:
            channel = None
            try:
                channel = Channel(settings["folder"], Path(work))
                # Each command already appends a unique pwd terminator.
                channel.send("@version")
                log("SFTP ready")
                while True:
                    time.sleep(0.19 if worker.active else 0.32)
                    try:
                        req = channel.read()
                        now = time.time()
                        worker.poll(req, channel, now)
                        seen = {k: v for k, v in seen.items() if now - v < 60}
                        if (
                            req is None
                            or isinstance(req, dict)
                            and isinstance(req.get("id"), str)
                            and req.get("id") in seen
                        ):
                            if journals is not None and time.monotonic() >= drain_at:
                                saved = journals.drain(channel)
                                drain_at = time.monotonic() + (0.25 if saved else 1.2)
                                if saved:
                                    log("recorded " + str(saved))
                            backoff = 1
                            continue
                        if isinstance(req, dict) and req.get("mode") == "cache":
                            saved = cached_price(req, settings, journals)
                            seen[req["id"]] = now
                            channel.reply(req, {"cache": saved})
                            log("SQLite hit" if saved["hit"] else "SQLite miss")
                            continue
                        frame = is_frame(req, settings)
                        if not frame:
                            payload = build(
                                req,
                                settings["league"],
                                known,
                                variants,
                                jewel_bases,
                                jewel_ids,
                            )
                    except (ValueError, KeyError, TypeError, RecursionError):
                        continue
                    if frame:
                        seen[req["id"]] = now
                        try:
                            if reader is None:
                                from tooltip_reader import Reader

                                reader = Reader()
                            result = reader.once(req)
                        except ImportError:
                            result = {"error": "MODEL"}
                        log(
                            "OCR "
                            + req["trigger"]
                            + " "
                            + result.get("error", "confirmed")
                        )
                        if channel.read() == req:
                            channel.reply(req, result)
                    elif worker.submit(req, payload, channel, now):
                        seen[req["id"]] = now
            except sqlite3.Error as err:
                log(
                    "SQLite unavailable "
                    + type(err).__name__
                    + " / pending transfers retained"
                )
            except (OSError, TimeoutError):
                log("SFTP disconnected")
            finally:
                if channel:
                    channel.close()
            time.sleep(backoff)
            backoff = min(45, backoff * 2)


def start():
    os.umask(0o077)
    with (STATE / "bridge.lock").open("a+") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            print("PoE 2 市集連線程式已在執行。")
            return
    path = STATE / "status.log"
    if path.exists() and path.stat().st_size > 131072:
        path.replace(STATE / "status.previous.log")
    with path.open("ab") as log_file:
        proc = subprocess.Popen(
            [sys.executable, "-B", str(Path(__file__).resolve())],
            stdin=subprocess.DEVNULL,
            stdout=log_file,
            stderr=log_file,
            cwd=ROOT,
            start_new_session=True,
        )
    for _ in range(25):
        time.sleep(0.1)
        if proc.poll() is not None:
            break
        if (STATE / "bridge.lock").read_text().strip() == str(proc.pid):
            print("PoE 2 市集連線程式已啟動，可以關閉這個視窗。")
            return
    raise SystemExit("啟動失敗，請檢查 ~/.local/state/poe2-price/status.log")


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["--start"]:
            start()
        elif len(sys.argv) == 1:
            serve()
        else:
            raise SystemExit("usage: market_bridge.py [--start]")
    except KeyboardInterrupt:
        pass
