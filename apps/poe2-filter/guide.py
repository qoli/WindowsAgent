"""Render a local Traditional Chinese handbook for this exact .filter."""

import json
import re
from datetime import datetime, timedelta, timezone

from build import PALETTE, TARGET
from market import CAT as C
from market import LEAGUE, ROOT
from policy import price_kind
from sources import BANDS
from verify import indexed, item, parse


def encode(x):
    return (
        json.dumps(x, separators=(",", ":"), ensure_ascii=False, allow_nan=False)
        .replace("<", "\\u003c")
        .replace(">", "\\u003e")
        .replace("&", "\\u0026")
    )


def render(m, source, checks):
    bs = parse(source)
    fast = indexed(bs)
    tw = C["translations"]

    def pack(q, k):
        return [
            q["ex"],
            q["n"],
            price_kind(q, k),
            q.get("lo"),
            q.get("age") if k in BANDS else q.get("hrs"),
            q.get("slots", {}).get("0", {}).get("change") if k in BANDS else q.get("week"),
        ]

    gear = []
    for n in C["study"]:
        q = {
            k: pack(z, k)
            for group in ("normal", "exceptional")
            for k, z in m[group].get(n, {}).items()
        }
        gear.append([n, tw[n], *C["proof"][n], q])
    conditions = []
    for block in bs:
        cond = [[k, op, sorted(v) if isinstance(v, frozenset) else v] for k, op, v in block.cond]
        conditions.append([block.kind, block.line, cond])
    uniques = []
    for b, names in sorted(C["unique"].items()):
        cls = C["proof"].get(b, ["Other"])[0]
        t = fast(item(cls, b, "Unique"))
        v = m["uniques"].get(b, [])
        allnames = sorted(set(names) | {r[0] for r in v})
        info = []
        for key in allnames:
            p = next((q for q in v if q[0] == key and q[6] is False), None)
            info.append(
                [
                    key,
                    C["unique_trad"].get(key) or (p[1] if p else ""),
                    p[2] if p else None,
                    p[3] if p else None,
                ]
            )
        uniques.append([b, tw.get(b, b), t.kind, info, t.line])
    money = []
    ex = m["prices"].get("Exalted Orb", [None, 0])[1]
    for k, (group, div, vol) in sorted(m["prices"].items(), key=lambda z: -z[1][1]):
        gem = re.fullmatch(r"(Uncut .* Gem) \(Level (\d+)\)", k)
        base = gem[1] if gem else k
        cls = {
            "Runes": "Augment",
            "SoulCores": "Augment",
            "Idols": "Augment",
            "Ritual": "Omen",
            "Fragments": "Map Fragments",
            "LineageSupportGems": "Support Gems",
        }.get(group, "Stackable Currency")
        if "Reliquary Key" in base:
            cls = "Vault Keys"
            base = base.split(":")[0]
        if base == "Origin Core":
            cls = "Pinnacle Keys"
        money.append(
            [
                k,
                tw.get(base, ""),
                base,
                cls,
                round(div / ex, 4) if ex else None,
                int(gem[2]) if gem else 0,
            ]
        )
    zone = timezone(timedelta(hours=8))

    def local(t):
        return datetime.fromtimestamp(t, zone).strftime("%Y-%m-%d %H:%M")

    data = dict(
        gear=gear,
        uni=uniques,
        money=money,
        conditions=conditions,
        palette=PALETTE,
        checked=checks,
        date=local(m["ts"]),
        radar=local(m["latest"]),
        asOf=m["asOf"],
        file=TARGET,
        league=LEAGUE,
        fx=round(m["wayFX"], 2),
        exalted=round(1 / ex, 2) if ex else None,
    )
    return (
        (ROOT / "layout.html")
        .read_text(encoding="utf8")
        .replace("__PAYLOAD__", encode(data))
        .replace("__FILE__", TARGET)
    )
