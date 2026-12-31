"""Mac companion for the existing authenticated, read-only PoE2 market client.

Connect outward to WindowsAgent SFTP. Never accept a URL, command, free-form
search, arbitrary stat ID, or path from the PC. No listener or cookie export.
"""

from concurrent.futures import ThreadPoolExecutor
from contextlib import suppress
from dataclasses import dataclass
from datetime import datetime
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

from appraisal import (
    CHARGE_RATES,
    MAX_SOURCES,
    REDUCED_CHARGES,
    SOURCE_LABELS,
    domain_of,
    trade_stat,
)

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
WEAPON_FILTERS = {"crit", "aps", "dps", "pdps", "edps"}
TRIAL_BASES = {"Djinn Barya", "Inscribed Ultimatum"}
TRIAL_HINTS = {"Victorious", "Cowardly", "Deadly"}


def require(condition):
    if not condition:
        raise ValueError("invalid price request")


def build(
    req,
    league,
    known,
    variants=frozenset(),
    jewel_bases=frozenset(),
    jewel_ids=None,
    *,
    reviewed=None,
):
    require(
        isinstance(req, dict)
        and set(req) - {"name", "anyCorruption", "trial", "gemLevel", "wombgift"}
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
    if "gemLevel" in req:
        require(
            rarity == "gem"
            and type(req["gemLevel"]) is int
            and 1 <= req["gemLevel"] <= 20
            and req["unidentified"] is False
            and req["corrupted"] is False
            and req["filters"] is None
            and reviewed is None
        )
    if "wombgift" in req or req["base"].endswith(" Wombgift"):
        require(reviewed is None and rarity == "currency")
        require(req["base"].endswith(" Wombgift") and req["base"] in known)
        require(not ({"trial", "name", "anyCorruption", "gemLevel"} & req.keys()))
        require(
            req["filters"] is None
            and req["corrupted"] is False
            and req["unidentified"] is False
        )
        spec = req.get("wombgift")
        require(isinstance(spec, dict) and set(spec) == {"level", "hiveblood"})
        level, blood = spec["level"], spec["hiveblood"]
        require(type(level) is int and 1 <= level <= 100)
        require(type(blood) is int and 1 <= blood <= 999999)
        return {
            "league": league,
            "query": {
                "status": {"option": "securable"},
                "type": req["base"],
                "filters": {
                    "type_filters": {"filters": {"ilvl": {"min": level, "max": level}}}
                },
            },
            "limit": 10,
            "sort": {"price": "asc"},
        }
    if "trial" in req or req["base"] in TRIAL_BASES:
        require(reviewed is None and rarity == "currency")
        require(req["base"] in TRIAL_BASES and req["base"] in known)
        require(
            req["filters"] is None
            and req["corrupted"] is False
            and req["unidentified"] is False
        )
        require("name" not in req and "anyCorruption" not in req)
        spec = req.get("trial")
        require(
            isinstance(spec, dict) and set(spec) - {"hint"} == {"areaLevel", "count"}
        )
        require(
            all(
                type(spec[k]) is int and 1 <= spec[k] <= 100
                for k in ("areaLevel", "count")
            )
        )
        if "hint" in spec:
            require(
                req["base"] == "Inscribed Ultimatum"
                and isinstance(spec["hint"], str)
                and spec["hint"] in TRIAL_HINTS
            )
        level = spec["areaLevel"]
        return {
            "league": league,
            "query": {
                "status": {"option": "securable"},
                "type": req["base"],
                "filters": {
                    "misc_filters": {
                        "filters": {"area_level": {"min": level, "max": level}}
                    }
                },
            },
            "limit": 10 if "hint" in spec else 5,
            "sort": {"price": "asc"},
        }
    if rarity in ("unique", "gem"):
        require(isinstance(req.get("name", ""), str))
        require((rarity, req.get("name", ""), req["base"]) in variants)
        require(not req["filters"] or (rarity == "unique" and reviewed is not None))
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
        if "gemLevel" in req:
            level = req["gemLevel"]
            query["filters"]["misc_filters"]["filters"]["gem_level"] = {
                "min": level,
                "max": level,
            }
    filters = [] if req["filters"] is None else req["filters"]
    require(
        isinstance(filters, list)
        and len(filters) <= (4 + MAX_SOURCES if reviewed is not None else 3)
    )
    if reviewed is not None:
        # Only the local planner passes this side input. Never deserialize an
        # official ID, comparison mode, or arbitrary query supplied by Windows.
        require(filters and not req["unidentified"] and not req.get("anyCorruption"))
    equipped, stats, seen = {}, [], set()
    for f in filters:
        require(isinstance(f, dict) and set(f) == {"key", "min"})
        k, n = f["key"], f["min"]
        require(isinstance(k, str) and k not in seen)
        decimal = reviewed is not None and (k in WEAPON_FILTERS or k in CHARGE_RATES)
        require(
            (type(n) is int or (decimal and type(n) is float and round(n, 3) == n))
            and 0 < n <= 50000
        )
        seen.add(k)
        if reviewed is not None:
            require(k in reviewed and n <= reviewed[k])
        if reviewed is not None and domain_of(k):
            # Trade stores "increased Charges per use". A reduction of
            # at least 20% is a signed maximum of -20 on that exact stat.
            value = {"max": -n} if k == REDUCED_CHARGES else {"min": n}
            stats.append({"id": trade_stat(k), "value": value})
        elif k in STATS:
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
        elif k in EQUIPMENT or decimal:
            equipped[k] = {"min": n}
        else:
            raise ValueError("unknown metric")
    if reviewed is not None:
        special = sum(domain_of(k) in SOURCE_LABELS for k in seen)
        require(special <= MAX_SOURCES and len(seen) - special <= 4)
    if equipped:
        fields["equipment_filters"] = {"filters": equipped}
    if stats:
        query["stats"] = [{"type": "and", "filters": stats}]
    return {"league": league, "query": query, "limit": 5, "sort": {"price": "asc"}}


def gem_matches(item, base, level):
    """Compare the gem's own property, never its character requirement or ilvl."""
    if not (
        isinstance(item, dict)
        and item.get("baseType") == base
        and item.get("typeLine") == base
        and item.get("frameType") == 4
        and item.get("corrupted", False) is False
        and isinstance(item.get("properties"), list)
    ):
        return False
    levels = [
        p.get("values")
        for p in item["properties"]
        if isinstance(p, dict) and p.get("name") == "Level"
    ]
    return levels == [[str(level)]] or (level == 20 and levels == [["20 (Max)"]])


def _listing_fields(item, base):
    require(
        isinstance(item, dict)
        and item.get("baseType") == base
        and item.get("typeLine") == base
    )
    require(not item.get("corrupted"))
    fields = {}
    require(isinstance(item.get("properties"), list))
    for prop in item["properties"]:
        require(isinstance(prop, dict))
        label, values = prop.get("name"), prop.get("values")
        require(isinstance(label, str) and label not in fields)
        require(
            isinstance(values, list) and len(values) == 1 and isinstance(values[0], str)
        )
        fields[label] = values[0]
    return fields


def wombgift_matches(item, base, spec):
    """Only the level is server-filtered. A missing cost is not a match."""
    fields = _listing_fields(item, base)
    require(item.get("identified") is True and item.get("frameType") == 5)
    require(type(item.get("ilvl")) is int and item["ilvl"] == spec["level"])
    cost = "Requires {0} [Hiveblood]"
    require(set(fields) == {"Item Level", cost})
    require(fields["Item Level"] == str(spec["level"]))
    require(re.fullmatch(r"[1-9][0-9]{0,5}", fields[cost]))
    mods = item.get("explicitMods")
    require(
        isinstance(mods, list)
        and len(mods) == 1
        and isinstance(mods[0], dict)
        and isinstance(mods[0].get("description"), str)
        and re.fullmatch(
            r"Can grow into .+ on the Genesis Tree", mods[0]["description"]
        )
    )
    return fields[cost] == str(spec["hiveblood"])


def trial_matches(item, base, spec):
    """Exact area is server-filtered. Check the trial properties on each listing."""
    fields = _listing_fields(item, base)
    require(not item.get("explicitMods"))
    require(set(fields) - {""} == {"Area Level", "Number of Trials"})
    require(fields["Area Level"] == str(spec["areaLevel"]))
    require(re.fullmatch(r"[1-9][0-9]?|100", fields["Number of Trials"]))
    if "" in fields:
        require(base == "Inscribed Ultimatum" and fields[""] in TRIAL_HINTS)
    return fields["Number of Trials"] == str(spec["count"]) and fields.get(
        ""
    ) == spec.get("hint")


def market(payload, comparison=None, *, trial=None, wombgift=None):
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
        if re.fullmatch("[A-Z0-9_]{1,64}", code):
            bucket = error.get("bucket")
            log(
                "Market client "
                + code
                + (" " + bucket if bucket in ("fetch", "search") else "")
            )
        if (
            code == "TRADE_BUSY"
            and "completedSearch" not in error
            and "retryAfterSeconds" not in error
            and "bucket" not in error
        ):
            # The shared trade ledger lock failed before any HTTP attempt.
            return {"error": code}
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
    spread = payload.get("sample") == "spread"
    sellers, better = {}, set()
    if spread:
        require(comparison is not None and comparison.spread and payload["limit"] == 10)
        sample = data["sample"]
        window, ranks = sample["window"], sample["ranks"]
        require(
            sample["mode"] == "spread"
            and type(window) is int
            and 0 <= window <= data["total"]
        )
        require(
            isinstance(ranks, list)
            and len(ranks) == min(10, window)
            and all(type(n) is int and 1 <= n <= window for n in ranks)
            and sorted(set(ranks)) == ranks
        )
    offers = []
    excluded = 0
    query = payload.get("query", {})
    misc = query.get("filters", {}).get("misc_filters", {}).get("filters", {})
    gem = misc.get("gem_level")
    properties = trial if trial is not None else wombgift
    check = trial_matches if trial is not None else wombgift_matches
    checked = comparison is not None or properties is not None or gem is not None
    for row in data["listings"]:
        if checked and isinstance(row, dict) and row.get("gone"):
            # The listing disappeared after search. Its price is stale and
            # the resulting incomplete sample cannot trigger a wider query.
            log("Listing no longer available")
            continue
        require(isinstance(row, dict) and not row.get("gone"))
        if gem is not None and not gem_matches(
            row.get("item"), query["type"], gem["min"]
        ):
            log("Unverified gem listing")
            continue
        if properties is not None:
            try:
                if not check(row.get("item"), payload["query"]["type"], properties):
                    excluded += 1
                    continue
            except ValueError:
                log(
                    "Incomplete trial evidence"
                    if trial is not None
                    else "Incomplete wombgift evidence"
                )
                continue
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
            offer = {"amount": amount, "currency": currency}
            if comparison is not None:
                try:
                    excluded_for = comparison.exclusion(row.get("item"))
                    if excluded_for:
                        offer[excluded_for] = True
                    if spread:
                        group = row["sellerGroup"]
                        require(type(group) is int and 0 <= group <= 10)
                        if group and not excluded_for:
                            sellers[group] = sellers.get(group, 0) + 1
                            if sellers[group] > 2:
                                offer["repeat"] = True
                            elif group not in better and comparison.better(row["item"]):
                                # At most one superior quote per known seller.
                                offer["better"] = True
                                better.add(group)
                        elif not group:
                            offer["unknownSeller"] = True
                except (ValueError, TypeError, KeyError):
                    # Missing item evidence is a partial round, not a network
                    # failure or a complete response with zero matches.
                    log("Incomplete listing evidence")
                    continue
            offers.append(offer)
    result = {
        "offers": offers if spread else offers[:5],
        "total": data["total"],
        "partial": data["coverage"] != "complete"
        or len(offers) + excluded != data["returned"]
        or (
            checked
            and (
                len(offers) + excluded != min(payload["limit"], data["total"])
                or len(offers) + excluded != len(data["listings"])
                or bool(data.get("missingIds"))
                or bool(data.get("goneIds"))
            )
        ),
    }
    if properties is not None or spread:
        timestamp = data.get("searchedAt")
        require(isinstance(timestamp, str))
        sampled = datetime.fromisoformat(timestamp.replace("Z", "+00:00"))
        require(sampled.tzinfo is not None)
        result["sampledAt"] = int(sampled.timestamp())
        if spread:
            result.update(
                strategy=comparison.target.item.strategy, window=window, ranks=ranks
            )
        else:
            result["examined"] = len(data["listings"])
    return result


class Channel:
    def __init__(self, directory, scratch):
        require(re.fullmatch(r"/[A-Za-z]:/[^\\\r\n\"*?[\]]+/PoE2Price", directory))
        self.root, self.scratch = directory, scratch
        self.published = {}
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
        # A full 1,024-entry archive listing includes every absolute path.
        # Keep the smaller reply bound for normal lookups and transfers.
        limit = (
            1024 * 1024
            if command == f'-@ls -ln "{self.root}/scan-pending/"'
            else 256 * 1024
        )
        while b"Remote working directory: " not in self.buf or not self.buf.endswith(
            b"\n"
        ):
            if (
                len(self.buf) > limit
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

    def read(self, *, way=False):
        own = self.published.get(way)
        if own and time.monotonic() < own[2]:
            # Windows removes the request before the response. A repeated
            # GET can keep the request locked during that handoff. Stat only
            # our own reply until it retires, at most one idle poll plus
            # margin. A cancelled request can leave a late reply behind.
            if self.send(f'-@ls -ln "{own[1]}"').startswith("-"):
                return None
        req = self._read(way)
        # The reader normally retires its own offer. Cancellation can
        # race the SFTP rename, especially for a 1.15 s cache request.
        # Only remove an exact file we published after its request retires.
        if own and (not isinstance(req, dict) or req.get("id") != own[0]):
            self.send(f'-@rm "{own[1]}"')
            del self.published[way]
        return req

    def _read(self, way):
        path = self.root + ("/way-query.json" if way else "/query.json")
        info = self.send(f'-@ls -ln "{path}"')
        if "not found" in info or "No such file" in info:
            return None
        parts = info.split()
        if (
            not info.startswith("-")
            or len(parts) < 5
            or not parts[4].isdigit()
            or not 1 <= int(parts[4]) <= 16384
        ):
            if way:
                # An unusable secondary file must not disconnect a live
                # official query on the same SFTP channel.
                return None
            raise OSError("unable to stat query")
        dest = self.scratch / "in"
        dest.unlink(missing_ok=True)
        self.send(f'-@get "{path}" in')
        if not dest.exists():
            return None
        with dest.open("rb") as fp:
            body = fp.read(16385)
        dest.unlink()
        if way and len(body) > 16384:
            return None
        require(len(body) <= 16384)
        try:
            return json.loads(body)
        except (ValueError, RecursionError):
            return None

    def reply(self, req, result):
        require(isinstance(req["id"], str) and re.fullmatch("[0-9a-f]{32}", req["id"]))
        way = req.get("mode") == "poe2way"
        prefix = "/way-offer-" if way else "/offer-"
        target = self.root + prefix + req["id"]
        path = self.scratch / "out"
        path.write_bytes(
            json.dumps(
                dict(result, id=req["id"], at=int(time.time()), league=req["league"]),
                allow_nan=False,
                ensure_ascii=False,
                separators=(",", ":"),
            ).encode()
        )
        self.send(f'@put out "{target}.part"\n@rename "{target}.part" "{target}.json"')
        self.published[way] = (req["id"], target + ".json", time.monotonic() + 0.35)
        path.unlink()


def log(msg):
    print(time.strftime("%H:%M:%S"), msg, flush=True)


def read_tooltip(req, archive=None):
    # Import on demand so regular clipboard, cache and exchange lookups do
    # not require vision dependencies or a reachable capture service.
    evidence = ""
    reader = None
    try:
        from tooltip_reader import Reader

        reader = Reader(keep_frame=archive is not None)
        result = reader.once(req)
        evidence = reader.evidence
    except Exception as err:
        # A malformed frame or local vision error must not kill the bridge.
        # Exception messages may include recognized text or private paths.
        result = {"error": "READER"}
        evidence = " cause=" + type(err).__name__
    log(
        f"OCR {req['trigger']} {result.get('error', 'confirmed')} id={req['id']}{evidence}"
    )
    if archive is not None and reader is not None:
        archive.remember(req, reader, result)
    return result


def is_frame(req, settings):
    if not isinstance(req, dict) or req.get("mode") != "tooltip":
        return False
    require(set(req) == {"mode", "id", "league", "at", "atMs", "pid", "trigger"})
    require(
        (req["trigger"] == "F8-double" and settings.get("directOCR") is True)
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
    require(req["source"] in ("ocr", "clipboard", "memory"))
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


@dataclass
class MarketCall:
    request: dict
    payload: dict
    comparison: object
    task: object = None
    retry_at: float = 0
    cancelled: bool = False


class MarketWorker:
    """One market call at a time, without delaying a new double-tap observation."""

    def __init__(self, executor):
        self.executor = executor
        self.active = None
        self.next_market = 0
        self.limited_until = 0

    def _start(self, call, now):
        self.next_market = now + 3
        self.active = call
        call.task = self.executor.submit(
            market,
            call.payload,
            call.comparison,
            **{k: call.request[k] for k in ("trial", "wombgift") if k in call.request},
        )

    def cancel(self):
        if self.active:
            self.active.cancelled = True
            if self.active.task is None:
                self.active = None

    def poll(self, req, channel, now):
        call = self.active
        if not call:
            return
        original, task, comparison = call.request, call.task, call.comparison
        if req != original or now - original["at"] >= 15:
            self.cancel()
        if task is None:
            # Nonblocking backoff. The exact same file must still be live
            # on the poll that initiates the one permitted local-lock retry.
            if call.cancelled or now < call.retry_at:
                return
            if now >= original["at"] + 13 or (
                comparison and now >= comparison.target.until - 2
            ):
                self.active = None
                if comparison:
                    comparison.stop()
                channel.reply(original, {"error": "TRADE_BUSY"})
                return
            self._start(call, now)
            return
        if not task.done():
            return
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
        ) as err:
            log("Market worker " + type(err).__name__)
            result = {"error": "MARKET"}
        if result.get("wait"):
            self.limited_until = now + result["wait"]
        log(result.get("error", "sample " + str(len(result.get("offers", [])))))
        if not call.cancelled:
            if result.get("error") == "TRADE_BUSY" and not call.retry_at:
                retry_at = max(now + 0.4, self.next_market, self.limited_until)
                if retry_at < original["at"] + 13 and (
                    not comparison or retry_at < comparison.target.until - 2
                ):
                    call.task = None
                    call.retry_at = retry_at
                    self.active = call
                    log("TRADE_BUSY retry pending")
                    return
            if comparison is not None:
                result = comparison.finish(result, now)
            if call.retry_at:
                # A cached sample must not re-report an earlier lock wait.
                result = dict(result, busyRetry=True)
            channel.reply(original, result)

    def submit(self, req, payload, channel, now, comparison=None):
        if comparison is not None:
            hit = comparison.cached(now)
            if hit is not None:
                channel.reply(req, hit)
                return True
        if now < self.limited_until:
            if comparison is not None:
                comparison.stop()
            channel.reply(
                req, {"error": "LIMIT", "wait": math.ceil(self.limited_until - now)}
            )
            return True
        if self.active or now < self.next_market:
            # Recheck the latest request on each pass. Never queue an obsolete
            # item behind a slow listing query.
            return False
        self._start(MarketCall(req, payload, comparison), now)
        return True


def serve(state=STATE):
    os.umask(0o077)
    settings = json.loads((state / "connection.json").read_text())
    bases = json.loads((state / "bases.json").read_text())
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
    variant_rows = json.loads((state / "variants.json").read_text())
    with (state / "bridge.lock").open("a+") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            log("Bridge already running")
            return
        lock.truncate(0)
        lock.write(str(os.getpid()))
        lock.flush()
        _serve_locked(state, settings, bases, jewel_ids, variant_rows)


def _serve_locked(state, settings, bases, jewel_ids, variant_rows):
    known = {x["EN"] for x in bases}
    jewel_bases = {x["EN"] for x in bases if x["Group"] == "jewel"}
    variants = {(x["Rarity"], x["NameEN"], x["BaseEN"]) for x in variant_rows}
    journals = None
    if settings.get("logItems") or settings.get("logQuotes"):
        from history import Journals

        journals = Journals(state, settings["league"])
    archive = None
    if settings.get("saveOCRFailures") is True and settings.get("logQuotes") is True:
        from ocr_failures import FailureArchive

        archive = FailureArchive(state, log)
        log("OCR failure archive enabled")
    seen = {}
    backoff = 1
    drain_at = 0
    with (
        tempfile.TemporaryDirectory(prefix="poe-price-") as work,
        ThreadPoolExecutor(max_workers=1) as executor,
        ThreadPoolExecutor(max_workers=1) as selection,
        ThreadPoolExecutor(max_workers=1) as references,
    ):
        worker = MarketWorker(executor)
        way = None
        if settings.get("poe2way") is True:
            from way_market import ReferenceMarket, ReferenceWorker
            from way_source import MarketData, WayError

            try:
                public_data = MarketData(state, settings["league"])
                way = ReferenceWorker(
                    ReferenceMarket(
                        state,
                        settings["league"],
                        bases,
                        variant_rows,
                        market=public_data,
                    ),
                    references,
                    log,
                )
                log("POE2WAY public references enabled")
            except (
                KeyError,
                TypeError,
                ValueError,
                sqlite3.Error,
                OSError,
                WayError,
            ) as err:
                log("POE2WAY unavailable " + type(err).__name__)

        def build_reviewed(question, bounds):
            return build(question, settings["league"], known, variants, reviewed=bounds)

        planner = None
        if settings.get("smartPricing") is True:
            from appraisal_service import Planner

            try:
                planner = Planner.from_settings(
                    state, settings, bases, variant_rows, selection, build_reviewed, log
                )
                log(
                    "Weights enabled, index "
                    + planner.vocab.digest[:12]
                    + " table "
                    + planner.table.digest[:12]
                    + f" implicit bases {len(planner.vocab.base_implicits)}"
                )
            except (ValueError, KeyError, TypeError, OSError) as err:
                log("Weights settings unavailable " + type(err).__name__)
        if way and planner and settings.get("wayImpactSha256"):
            from way_impact import ImpactIndex

            try:
                planner.impact = ImpactIndex.load(
                    state, settings, planner.vocab, public_data
                )
                log(
                    f"POE2WAY impact enabled {len(planner.impact.pages)} pages {settings['wayImpactSha256'][:12]}"
                )
            except (
                WayError,
                KeyError,
                OSError,
                TypeError,
                ValueError,
                RecursionError,
            ) as err:
                log("POE2WAY impact unavailable " + type(err).__name__)
        while True:
            channel = None
            try:
                channel = Channel(settings["folder"], Path(work))
                # Each command already appends a unique pwd terminator.
                channel.send("@version")
                log("SFTP ready")
                while True:
                    busy = (
                        worker.active or planner and planner.job or way and way.active
                    )
                    time.sleep(0.14 if busy else 0.28)
                    try:
                        req = channel.read()
                        now = time.time()
                        if planner:
                            planner.poll(req, channel, now)
                        worker.poll(req, channel, now)
                        if way and not (
                            isinstance(req, dict)
                            and req.get("mode") == "cache"
                            and isinstance(req.get("id"), str)
                            and req["id"] not in seen
                            and type(req.get("at")) is int
                            and -4 <= now - req["at"] < 2
                        ):
                            way.poll(channel, now)
                        seen = {k: v for k, v in seen.items() if now - v < 60}
                        if archive:
                            archive.expire()
                        if (
                            req is None
                            or isinstance(req, dict)
                            and isinstance(req.get("id"), str)
                            and req.get("id") in seen
                        ):
                            if (
                                journals is not None
                                and not (way and way.active)
                                and time.monotonic() >= drain_at
                            ):
                                saved = journals.drain(
                                    channel, scans=settings.get("logItems") is True
                                )
                                if archive and archive.pending:
                                    archive.reconcile(journals.store.db)
                                drain_at = time.monotonic() + (0.25 if saved else 1.2)
                                if saved:
                                    log("recorded " + str(saved))
                            backoff = 1
                            continue
                        if isinstance(req, dict) and req.get("mode") in (
                            "appraise",
                            "appraise-round",
                        ):
                            if not planner:
                                require(
                                    isinstance(req.get("id"), str)
                                    and re.fullmatch("[0-9a-f]{32}", req["id"])
                                    and req.get("league") == settings["league"]
                                )
                                channel.reply(req, {"error": "WEIGHTS"})
                            elif not planner.dispatch(req, worker, channel, now):
                                continue
                            seen[req["id"]] = now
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
                        result = read_tooltip(req, archive)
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
                worker.cancel()
                if planner:
                    planner.cancel()
                if way:
                    way.cancel()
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
