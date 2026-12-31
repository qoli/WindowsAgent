"""Local, evidence-bound POE2WAY priorities. Multipliers are never item prices."""

from collections import defaultdict
from dataclasses import dataclass, field
import hashlib
import json
import math
import re
import sqlite3
import time

from appraisal import NUMBER
from way_source import WayError, remaining, require, valid_number

INDEX = "way_impact.json"
FORMAT = 1
MAX_AGE = 72 * 3600
PAGE = re.compile("[a-z][a-z0-9-]{0,47}")
MOD = re.compile("[A-Za-z0-9_]{1,128}")
STAT = re.compile("x[0-9]{1,10}")
# Avoid promoting a spectacular but thin single-mod association.
MIN_LISTINGS = 100
MIN_COMBO = 20


def check_table(doc, page, league, now):
    """Check the same identities and source date on a cache hit and a fresh read."""
    require(doc["page"] == page and doc["locale"] == "en")
    v = doc["values"]
    require(isinstance(v, dict) and v["league"] == league and v["kind"] == "reference")
    require(
        type(v["createdAt"]) is int and -60 <= now - v["createdAt"] / 1000 <= MAX_AGE,
        "STALE",
    )
    total = v["listings"]
    require(type(total) is int and 1 <= total <= 100_000_000)
    mods = v["byMod"]
    require(isinstance(mods, dict) and 0 < len(mods) <= 3000)
    ranks = v["ranks"]
    rows, links = ranks["rows"], ranks["byMod"]
    require(
        isinstance(rows, list)
        and len(rows) <= 256
        and isinstance(links, dict)
        and len(links) <= 3000
    )
    sets = v.get("sets", [])
    require(isinstance(sets, list) and len(sets) <= 256)
    for rec in (*mods.values(), *rows, *sets):
        require(type(rec["listings"]) is int and 0 < rec["listings"] <= total)
        require(valid_number(rec["x"], 10000) and rec["x"] >= 0.000001)
    for k, rec in mods.items():
        require(
            MOD.fullmatch(k)
            and rec.get("verdict") in (None, "up", "down", "flat", "open")
        )
        require("tierX" not in rec or valid_number(rec["tierX"], 10000))
    for row in rows:
        require(isinstance(row["labels"], list) and 2 <= len(row["labels"]) <= 4)
        require(all(isinstance(s, str) and 0 < len(s) <= 300 for s in row["labels"]))
    for group in sets:
        ids = group["mods"]
        require(
            isinstance(ids, list) and 2 <= len(ids) <= 4 and len(set(ids)) == len(ids)
        )
        require(all(key in mods for key in ids))
    for k, entries in links.items():
        require(MOD.fullmatch(k) and isinstance(entries, list) and len(entries) <= 3)
        for ix, pos in entries:
            require(type(ix) is int and 0 <= ix < len(rows))
            require(type(pos) is int and 0 <= pos < len(rows[ix]["labels"]))


@dataclass
class Impact:
    status: str
    page: str = ""
    updated: int = 0
    listings: int = 0
    cached: bool = False
    stats: dict = field(default_factory=dict)
    combos: list = field(default_factory=list)

    def receipt(self):
        result = dict(status=self.status, page=self.page)
        if self.updated:
            result.update(
                updated=self.updated,
                listings=self.listings,
                cached=self.cached,
                stats=list(self.stats.values()),
                combos=self.combos,
            )
        return result

    def bonus(self, key):
        return self.stats.get(key, {}).get("bonus", 0)

    def floor(self, key):
        return self.stats.get(key, {}).get("floor", 0)

    def synergy(self, keys):
        # Overlapping pairs/triples must not stack.
        return max(
            (g["bonus"] for g in self.combos if keys.issuperset(g["keys"])), default=0
        )


def bounds(roll):
    return tuple(
        (float(lo or n), float(hi or n))
        for n, lo, hi in (m.groups() for m in NUMBER.finditer(roll.line))
    )


def guard_floor(roll):
    # The trade client accepts integer averages for added damage. Never
    # demand a larger minimum than the original rounded comparison.
    intervals = bounds(roll)
    value = sum(low for low, _ in intervals) / len(intervals)
    return min(roll.value, math.ceil(value))


def positions(ranks, approved):
    """A modifier's reverse links stop at three rows. Reuse a cell only
    within the same response, with an exact, unambiguous ID-backed label.
    Never infer a stat from a substring, game translation or similar item.
    """
    by_label = defaultdict(set)
    labels_by_id = defaultdict(set)
    for ident, cells in ranks["byMod"].items():
        if ident in approved:
            for i, j in cells:
                label = ranks["rows"][i]["labels"][j]
                by_label[label].add(approved[ident])
                labels_by_id[ident].add(label)
    slots = defaultdict(list)
    for i, row in enumerate(ranks["rows"]):
        for j, label in enumerate(row["labels"]):
            keys = by_label[label]
            if len(keys) == 1:
                slots[label].append((i, j))
    return {
        ident: slots[next(iter(labels))]
        for ident, labels in labels_by_id.items()
        if len(labels) == 1
    }


def match(page, values, matches, cached, approved):
    """Each slot needs independent evidence. A single roll cannot fill two."""
    result = Impact("OK", page, values["createdAt"] // 1000, values["listings"], cached)
    ranks = values["ranks"]
    linked = positions(ranks, approved)
    groups = defaultdict(lambda: defaultdict(set))
    verified = {}
    for key, (roll, tier, identity) in matches.items():
        rec = values["byMod"].get(identity)
        if not rec:
            continue
        x, tier_x, count = rec["x"], rec.get("tierX"), rec["listings"]
        up = rec.get("verdict") == "up" and count >= MIN_LISTINGS and x > 1
        bonus = 0
        floor = 0
        if up:
            # A bounded, logarithmic tie-breaker within a valid buyer group.
            # Do not multiply overall and tier effects or decrease a static score.
            # The overall factor repeats across tiers. Shrink it on weaker
            # rolls so a T6 component cannot displace a core T1/T2 mechanic.
            bonus = round(
                min(20, 6 * math.log2(x) + 2 * math.log2(max(tier_x or 1, 1)))
                * min(1, (2 / tier) ** 2)
            )
            if tier <= 2 and x >= 2 and (tier_x is None or tier_x >= 1):
                floor = guard_floor(roll)
        result.stats[key] = dict(
            key=key,
            tier=tier,
            label=roll.label,
            x=round(x, 6),
            listings=count,
            verdict=rec.get("verdict") or "unknown",
            bonus=bonus,
            floor=floor,
        )
        if tier_x:
            result.stats[key]["tierX"] = round(tier_x, 6)
        # The combo is its own observation. Avoid a known unverified or
        # negative leg, including tables that provide no validation yet.
        if rec.get("verdict") in ("up", "flat"):
            verified[identity] = key
            for index, position in linked.get(identity, []):
                groups[index][position].add(key)

    def add(keys, row):
        if (
            len(set(keys)) != len(keys)
            or row["listings"] < MIN_COMBO
            or row["x"] < 1.25
        ):
            return
        result.combos.append(
            dict(
                keys=keys,
                x=round(row["x"], 6),
                listings=row["listings"],
                bonus=min(32, round(24 * math.log2(row["x"]))),
            )
        )

    for index, slots in groups.items():
        row = ranks["rows"][index]
        if len(slots) != len(row["labels"]) or any(len(s) != 1 for s in slots.values()):
            continue
        add([next(iter(slots[i])) for i in range(len(slots))], row)
    for group in values.get("sets", []):
        if all(m in verified for m in group["mods"]):
            add([verified[m] for m in group["mods"]], group)
    result.combos.sort(key=lambda g: (-g["bonus"], -g["listings"], g["keys"]))
    distinct = {}
    for combo in result.combos:
        distinct.setdefault(frozenset(combo["keys"]), combo)
    result.combos = list(distinct.values())[:4]
    if not result.stats:
        result.status = "UNMAPPED"
    return result


class ImpactIndex:
    """Pinned base and stat crosswalk. It cannot authorize a new trade filter."""

    def __init__(self, document, vocab, market):
        require(document["format"] == FORMAT and document["appraisal"] == vocab.digest)
        self.market = market
        self.bases = {}
        self.pages = {}
        self.approved = {}
        self.unavailable = {}
        for slug, page in document["pages"].items():
            require(PAGE.fullmatch(slug))
            for base in page["bases"]:
                require(base in vocab.bases and base not in self.bases)
                self.bases[base] = slug
            mods = self.pages[slug] = {}
            approved = self.approved[slug] = {}
            for key, tier, ranges, ident in page["mods"]:
                require(STAT.fullmatch(key) and MOD.fullmatch(ident))
                require(
                    type(tier) is int and 1 <= tier <= 100 and 1 <= len(ranges) <= 2
                )
                require(
                    all(
                        len(pair) == 2 and 0 <= pair[0] <= pair[1] <= 50000
                        for pair in ranges
                    )
                )
                identity = key, tier, tuple(tuple(pair) for pair in ranges)
                require(identity not in mods)
                require(approved.setdefault(ident, key) == key)
                mods[identity] = ident
        require(self.bases)

    @classmethod
    def load(cls, state, settings, vocab, market):
        data = (state / INDEX).read_bytes()
        require(
            len(data) < 8 << 20
            and hashlib.sha256(data).hexdigest() == settings["wayImpactSha256"]
        )
        return cls(json.loads(data), vocab, market)

    def evaluate(self, base, item, table, stop, deadline):
        if item.unique or not item.advanced or item.rarity not in ("rare", "magic"):
            return None
        page = self.bases.get(base)
        if not page:
            return Impact("NO_PAGE")
        matches = {}
        for roll in item.rolls:
            if not STAT.fullmatch(roll.key):
                continue
            rank = table.rank(item, roll)
            if not rank.tier or not rank.score:
                continue
            ident = self.pages[page].get((roll.key, rank.tier, bounds(roll)))
            if ident:
                matches[roll.key] = (roll, rank.tier, ident)
        if not matches:
            return Impact("UNMAPPED", page)
        if stop.is_set():
            raise TimeoutError("cancelled")
        retry_at, status = self.unavailable.get(page, (0, ""))
        if time.monotonic() < retry_at:
            return Impact(status, page)
        try:
            # Cache misses cannot spend the whole official lookup deadline.
            until = min(deadline, time.monotonic() + 3)
            doc, _, cached = self.market.impact(page, stop, until)
            remaining(stop, deadline)
            return match(page, doc["values"], matches, cached, self.approved[page])
        except WayError as exc:
            if stop.is_set() or str(exc) == "CANCELLED":
                raise TimeoutError("cancelled") from None
            status = str(exc)
        except (OSError, sqlite3.Error):
            return Impact("STORE", page)
        except (
            KeyError,
            IndexError,
            ValueError,
            TypeError,
            OverflowError,
            RecursionError,
        ):
            status = "DATA"
        # Unsupported or stale pages must not stall every subsequent F8.
        # Global HTTP 429 cooldown is owned by the shared public client.
        if status in ("STALE", "DATA", "HTTP", "NETWORK", "TIMEOUT"):
            self.unavailable[page] = (time.monotonic() + 300, status)
        return Impact(status, page)
