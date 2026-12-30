"""One decision per name and price band. Value is compared in Exalted Orbs, without rounding."""

from collections import defaultdict
from datetime import date

from market import CAT as C
from market import positive, require
from sources import BANDS, day

FLOOR = 26
SPECIAL = ("s79", "s82", "q79", "q82")
ROLL_CHECK = {
    "Crude Bow",
    "Gold Circlet",
    "Wrapped Greathelm",
    "Iron Greaves",
    "Leatherbound Hood",
    "Attuned Wand",
    "Dualstring Bow",
    "Silk Slippers",
    "Wrapped Sandals",
    "Rusted Greathelm",
    "Painted Tower Shield",
    "Leather Bracers",
}
STARS = {"Heavy Belt", "Utility Belt", "Silk Robe", "Wide Belt", "Diamond", "Sapphire"}


def price_kind(cell, mode):
    """Median of the selected regular band, or MrW's low asks for exceptional gear."""
    if cell is None:
        return "missing"
    require(
        positive(cell.get("ex")) and type(cell.get("n")) is int and cell["n"] > 0,
        "invalid market observation",
    )
    if cell["ex"] < FLOOR:
        return "hide"
    if mode in SPECIAL:
        enough = cell["n"] >= 20 and cell["hrs"] <= 24
        steady = cell["week"] is not None and -75 <= cell["week"] <= 200 and cell["n"] >= 40
        if not enough:
            return "thin"
        if cell["ex"] >= 260 and steady:
            return "premium"
        return "base"
    require(mode in BANDS, "invalid price group")
    if cell["n"] < 10 or cell["age"] > 2 or cell["lo"] < FLOOR:
        return "thin"
    if cell["ex"] >= 130 and cell["lo"] >= 78 and cell["n"] >= 15:
        return "premium"
    return "base"


def cells(m):
    out = {}
    for k in BANDS + SPECIAL:
        groups = defaultdict(list)
        data = m["exceptional" if k in SPECIAL else "normal"]
        for b, rows in sorted(data.items()):
            if k not in rows:
                continue
            require(b in C["study"] and b in C["proof"], "unreviewed equipment name")
            if k.startswith("s"):
                require(C["proof"][b][1] in (1, 2), "unexpected extra socket")
            groups[price_kind(rows[k], k)].append(b)
        out[k] = groups
    return out


def unique_groups(m):
    prices = m["prices"]
    floor = min(
        prices.get("Chance Shard", [None, 0])[1],
        prices.get("Orb of Chance", [None, 0])[1] / 10,
        0.003,
    )
    groups = defaultdict(list)
    for base, names in sorted(C["unique"].items()):
        rows = m["uniques"].get(base, [])
        scout = m["scout"].get(base, [])
        possible = set(names) | {r[0] for r in rows} | {r[0] for r in scout}
        high = max((r[2] for r in rows if positive(r[2])), default=0)
        top = high >= 1 or base in C["u1"] or base in STARS or base in C["special_multi_high"]
        if len(possible) > 1 or base in C["special_multi"]:
            kind = "potential" if top else "multi"
        elif top:
            kind = "chase"
        elif base in ROLL_CHECK:
            kind = "roll"
        elif high >= 0.05 or base in C["u2"]:
            kind = "value"
        elif base in C["shard_reviewed"] and len(possible) == 1 and len(scout) == len(rows) == 1:
            name, tw, d, count, confidence, stamp, corr, stable = rows[0]
            confirmed = (
                scout[0][0] == name
                and scout[0][2] is True
                and 0 <= (day(m["ts"]) - date.fromisoformat(scout[0][1])).days <= 2
            )
            if (
                confirmed
                and positive(d)
                and d <= floor
                and positive(count)
                and count >= 500
                and positive(confidence)
                and confidence >= 0.90
                and positive(stamp)
                and 0 <= m["ts"] - stamp <= 86400
                and corr is False
                and stable is True
            ):
                kind = "shard"
            else:
                kind = "check"
        else:
            kind = "check"
        groups[kind].append(base)
    return groups
