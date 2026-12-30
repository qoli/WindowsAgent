"""Read-only POE2WAY references. No market query can be built from these IDs."""

from collections import Counter
from contextlib import closing
from datetime import datetime
import json
import math
import re
import sqlite3
import threading
import time

from way_source import MAX_SECONDS, MarketData, WayError, as_day, require, valid_number

# Additional bilingual templates for comparing observed unique rolls only.
# The official planner and its trade-stat allowlist are deliberately separate.
EXTRA = {
    "你受到來自格擋擊中的#%傷害": (
        "2905515354",
        "You take #% of damage from Blocked Hits",
    ),
    "#最大符文保護": ("774059442", "+# to maximum Runic Ward"),
}
BANDS = {75: "75-79", 80: "80", 81: "81", 82: "82", 83: "83+"}
ID = re.compile("[0-9a-f]{32}")
STAT = re.compile(r"(explicit|implicit)\.stat_([0-9]{1,10})")
COMMON = {"mode", "id", "at", "league", "kind", "base"}


def level_band(n):
    return next((v for k, v in reversed(BANDS.items()) if n >= k), "<75")


def single(seq):
    found = list(seq)
    require(len(found) == 1, "AMBIGUOUS" if found else "NO_MATCH")
    return found[0]


def in_range(n, low, high):
    return type(n) in (float, int) and low <= n <= high and math.isfinite(n)


def price(row, asof, days, minimum):
    first, last = as_day(row["priceFrom"]), as_day(row["latestDay"])
    require(first <= last <= asof and (asof - first).days < days, "STALE")
    n = row["priceListings"]
    require(type(n) is int and minimum <= n <= 10**8, "THIN")
    low, med, high = row["p25Ex"], row["medianEx"], row["p75Ex"]
    require(all(valid_number(x) for x in (low, med, high)) and low <= med <= high)
    return dict(
        n=n, low=low, ex=med, high=high, first=row["priceFrom"], last=row["latestDay"]
    )


def validate_rolls(rolls, dictionary):
    require(type(rolls) is list and len(rolls) <= 32, "REQUEST")
    output = []
    for roll in rolls:
        require(
            isinstance(roll, dict)
            and set(roll) == {"kind", "template", "value", "min", "max"},
            "REQUEST",
        )
        kind, key = roll["kind"], roll["template"]
        require(
            kind in ("explicit", "implicit")
            and isinstance(key, str)
            and key.count("#") == 1,
            "REQUEST",
        )
        require(
            in_range(roll["min"], 0, 99999)
            and in_range(roll["max"], 0, 99999)
            and roll["min"] < roll["max"]
            and in_range(roll["value"], roll["min"], roll["max"]),
            "REQUEST",
        )
        if key in EXTRA:
            stat, label = EXTRA[key]
            require(kind == "explicit", "REQUEST")
            candidates = {kind + ".stat_" + stat}
        else:
            require(key in dictionary, "REQUEST")
            info = dictionary[key]
            label = info["ref"]
            candidates = {
                kind + ".stat_" + m[2]
                for stat in (info["stat"], info["local"])
                if isinstance(stat, str) and (m := STAT.fullmatch(stat))
            }
        output.append((candidates, label))
    return output


def comparable(rolls, candidates, doc, asof):
    # Require the type AND ID AND English template, including implicit vs.
    # explicit. A duplicate roll or overlapping bucket never gets a vote.
    labels = doc["optionLabels"]
    by_stat = {}
    for i, (ids, label) in enumerate(candidates):
        matches = [
            key
            for key in ids
            if key in labels
            and label.lstrip("+").casefold() == labels[key]["en"].lstrip("+").casefold()
        ]
        if len(matches) == 1:
            key = matches[0]
            by_stat[key] = None if key in by_stat else i
    buckets = {}
    for option in doc["options"]:
        conditions = option["conditions"]
        if not isinstance(conditions, list) or not 1 <= len(conditions) <= 2:
            continue
        group = []
        for key, low, high in conditions:
            idx = by_stat.get(key)
            if (
                idx is None
                or not in_range(low, 0, 99999)
                or not in_range(high, low, 99999)
            ):
                break
            if not low <= rolls[idx]["value"] <= high:
                break
            group.append(dict(index=idx, stat=key, min=low, max=high))
        indexes = tuple(sorted(x["index"] for x in group))
        if len(group) != len(conditions) or len(set(indexes)) != len(group):
            continue
        if indexes in buckets:
            buckets[indexes] = None
            continue
        try:
            buckets[indexes] = dict(price(option, asof, 7, 5), conditions=group)
        except WayError:
            buckets[indexes] = None
    found = [b for b in buckets.values() if b]
    size = max((len(b["conditions"]) for b in found), default=0)
    rows = [b for b in found if len(b["conditions"]) == size]
    return sorted(
        rows, key=lambda r: (-r["n"], sorted(x["stat"] for x in r["conditions"]))
    )[:3]


class ReferenceMarket:
    def __init__(self, state, league, bases, variants, *, market=None):
        self.league = league
        self.bases = {
            x["EN"]
            for x in bases
            if x["Group"] in ("armour", "weapon", "accessory", "flask")
        }
        self.items = Counter((r["Rarity"], r["NameEN"], r["BaseEN"]) for r in variants)
        self.templates = json.loads((state / "appraisal.json").read_text())["modifiers"]
        self.market = market or MarketData(state, league)

    def validate(self, req):
        require(
            isinstance(req, dict)
            and COMMON <= req.keys()
            and req.get("mode") == "poe2way"
            and req["league"] == self.league,
            "REQUEST",
        )
        require(
            isinstance(req["id"], str)
            and ID.fullmatch(req["id"])
            and type(req["at"]) is int
            and -4 <= time.time() - req["at"] < 12,
            "REQUEST",
        )
        kind, base = req["kind"], req["base"]
        require(isinstance(base, str) and 0 < len(base) <= 180, "REQUEST")
        if kind == "unique":
            require(
                set(req) == COMMON | {"name", "variant", "rolls"}
                and req["variant"] in ("standard", "corrupted")
                and isinstance(req["name"], str)
                and req["name"]
                and self.items["unique", req["name"], base] == 1,
                "REQUEST",
            )
            return validate_rolls(req["rolls"], self.templates)
        if kind == "base":
            require(
                set(req) == COMMON | {"level", "variant", "sockets"}
                and base in self.bases
                and type(req["level"]) is int
                and 1 <= req["level"] <= 100
                and req["variant"] in ("normal", "q24", "q27", "socket")
                and type(req["sockets"]) is int
                and 0 <= req["sockets"] <= 6
                and (req["variant"] == "socket") == (req["sockets"] > 0),
                "REQUEST",
            )
        else:
            require(
                set(req) == COMMON
                and kind in ("exchange", "lineage")
                and self.items["gem" if kind == "lineage" else "currency", "", base]
                == 1
                and base not in ("Djinn Barya", "Inscribed Ultimatum")
                and not base.endswith(" Wombgift"),
                "REQUEST",
            )
        return []

    def reference(self, req, stop, deadline):
        candidates = self.validate(req)
        with closing(sqlite3.connect(self.market.path, timeout=0.3)) as db:
            return self._read(db, req, candidates, stop, deadline)

    def _read(self, db, req, candidates, stop, deadline):
        kind, name, base, variant = (
            req["kind"],
            req.get("name", ""),
            req["base"],
            req.get("variant", ""),
        )
        section, version = "exchange", ""
        if kind == "unique":
            section, version = "uniques", variant
        if kind == "base":
            section, version = (
                "bases",
                "normal" if variant == "normal" else "exceptional_normal",
            )
        doc, at, hit = self.market.get(db, section, version, stop, deadline)
        reply = dict(
            kind=kind,
            base=base,
            name=name,
            variant=variant,
            fetched=at,
            cached=hit,
            exPerDiv=doc["exPerDiv"],
        )
        if section == "exchange":
            row = single(x for x in doc["items"] if x["nameEn"] == base)
            require(
                valid_number(row["priceEx"]) and valid_number(row["volume24h"], 1e15),
                "THIN",
            )
            if kind == "lineage":
                require(
                    row["category"] == "gems" and not base.startswith("Uncut "),
                    "NO_MATCH",
                )
            end = (
                int(
                    datetime.fromisoformat(
                        doc["lastHour"].replace("Z", "+00:00")
                    ).timestamp()
                )
                + 3600
            )
            return dict(
                reply, hour=end, volume=row["volume24h"], rows=[dict(ex=row["priceEx"])]
            )
        asof = as_day(doc["asOfDay"])
        reply["day"] = doc["asOfDay"]
        if kind == "base":
            item = single(
                x
                for x in doc["items"]
                if x["nameEn"] == base and x["baseKind"] == version
            )
            band = level_band(req["level"])
            value = item["bands"].get(band)
            require(value is not None, "NO_MATCH")
            if variant in ("q24", "q27"):
                value = single(
                    x
                    for x in value.get("qualities", [])
                    if x["minQuality"] == int(variant[1:])
                )
            if variant == "socket":
                value = single(
                    x
                    for x in value.get("variants", [])
                    if x["sockets"] == req["sockets"] and x["maxQuality"] == 20
                )
            return dict(reply, band=band, rows=[price(value, asof, 14, 3)])
        key = name + "::" + base
        item = single(
            x
            for x in doc["items"]
            if x["nameEn"] == name and x["baseEn"] == base and x["variant"] == variant
        )
        require(item["uniqueKey"] == key)
        reply["rows"] = [price(item, asof, 7, 3)]
        if not candidates:
            reply["groups"] = "NO_ROLLS"
        elif not item.get("optionCount"):
            reply["groups"] = "NO_GROUP"
        else:
            try:
                groups, ts, cached = self.market.get(
                    db, section, version, stop, deadline, key=key, asof=doc["asOfDay"]
                )
                require(
                    groups["optionLabels"] == item["optionLabels"]
                    and item["optionCount"] == len(groups["options"])
                )
                matches = comparable(req["rolls"], candidates, groups, asof)
                reply.update(
                    groups="MATCH" if matches else "NO_GROUP",
                    groupsAt=ts,
                    groupsCached=cached,
                )
                reply["rows"].extend(matches)
            except WayError as err:
                if str(err) == "CANCELLED":
                    raise
                reply["groups"] = str(err)
            except (KeyError, TypeError, ValueError, AttributeError, OverflowError):
                # A changed options payload does not invalidate an independently
                # checked same-edition table. Never return a partial set of groups.
                reply["groups"] = "DATA"
        return reply


class ReferenceWorker:
    """At most one active public lookup. No backlog or late replies."""

    def __init__(self, market, executor, log):
        self.market, self.executor, self.log = market, executor, log
        self.active = None
        self.last = None
        self.next_poll = 0

    def cancel(self):
        if self.active:
            self.active[1].set()
            self.active[2].cancel()

    def _lookup(self, req, stop, deadline):
        try:
            return {"way": self.market.reference(req, stop, deadline)}
        except WayError as err:
            return {"error": str(err)}
        except (OSError, sqlite3.Error):
            return {"error": "STORE"}
        except Exception as err:
            self.log("POE2WAY invalid data " + type(err).__name__)
            return {"error": "DATA"}

    def poll(self, channel, now):
        if now < self.next_poll:
            return
        self.next_poll = now + (0.13 if self.active else 0.27)
        req = channel.read(way=True)
        if self.active:
            previous, stop, task = self.active
            if previous != req or now - previous["at"] >= 12:
                self.cancel()
            if not task.done():
                return
            self.active = None
            if not stop.is_set():
                result = task.result()
                channel.reply(previous, result)
                self.last = previous["id"]
                self.log(
                    "POE2WAY "
                    + previous["kind"]
                    + " "
                    + result.get("error", "reference")
                    + " id="
                    + self.last
                )
                return
        if not (
            isinstance(req, dict)
            and req.get("mode") == "poe2way"
            and isinstance(req.get("id"), str)
            and ID.fullmatch(req["id"])
            and req.get("league") == self.market.league
            and req["id"] != self.last
            and type(req.get("at")) is int
            and -4 <= now - req["at"] < 4
        ):
            return
        try:
            self.market.validate(req)
        except (KeyError, ValueError, TypeError, WayError):
            channel.reply(req, {"error": "REQUEST"})
            self.last = req["id"]
            return
        stop = threading.Event()
        deadline = time.monotonic() + MAX_SECONDS
        self.active = (
            req,
            stop,
            self.executor.submit(self._lookup, req, stop, deadline),
        )
