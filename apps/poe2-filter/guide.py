"""Render a local Traditional Chinese handbook for this exact .filter."""

import json
import re
from datetime import datetime, timedelta, timezone

from build import TARGET
from market import CAT as C
from market import LEAGUE, ROOT
import neversink as ns
from policy import FLOOR, HIGHLIGHT, HIGHLIGHT_GROUP, PRICE_GROUP, PRICE_TABLE, PRICED, signal
from sources import BANDS
from filter_rules import CASH, indexed, item, parse


def encode(x):
    return (
        json.dumps(x, separators=(",", ":"), ensure_ascii=False, allow_nan=False)
        .replace("<", "\\u003c")
        .replace(">", "\\u003e")
        .replace("&", "\\u0026")
    )


def examples(fast):
    """Replay typical drops, including a pair where only socket count changes."""
    result = []

    def add(group, cls, base, description, rarity="Normal", title=None, **fields):
        drop = item(cls, base, rarity, **fields)
        block = fast(drop)
        result.append(
            dict(
                group=group,
                name=title or C["translations"].get(base, base),
                description=description,
                kind=block.kind,
                line=block.line,
                rarity=rarity,
                base=base,
                drop=drop,
            )
        )

    for name in ["Divine Orb", "Chaos Orb", "Exalted Orb", "Chance Shard", "Scroll of Wisdom"]:
        add("通貨", "Stackable Currency", name, "單顆")
    for count in (1, 8, 20):
        add("通貨", "Stackable Currency", "Breach Splinter", f"{count} 個", StackSize=count)
    add("通貨", "Stackable Currency", "Gold", "5,000 枚", title="金幣", StackSize=5000)
    for base, il, sockets, quality, rarity in [
        ("Gold Ring", 80, 0, 0, "Normal"),
        ("Gold Ring", 81, 0, 0, "Normal"),
        ("Heavy Belt", 81, 0, 0, "Normal"),
        ("Gold Ring", 80, 0, 0, "Magic"),
        ("Gold Ring", 81, 0, 0, "Magic"),
        ("Heavy Belt", 81, 0, 0, "Magic"),
        ("Ancestral Tiara", 81, 0, 0, "Normal"),
        ("Ancestral Tiara", 81, 2, 0, "Normal"),
        ("Warmonger Bow", 81, 0, 0, "Rare"),
    ]:
        text = {"Normal": "普通", "Magic": "魔法", "Rare": "稀有"}[rarity]
        detail = f"{text} · 物等 {il}"
        if C["proof"][base][1]:
            detail += f" · {sockets} 洞"
        if quality:
            detail += f" · 品質 {quality}%"
        add(
            "底材",
            C["proof"][base][0],
            base,
            detail,
            rarity,
            ItemLevel=il,
            Sockets=sockets,
            Quality=quality,
        )
    for name, extra in [
        ("Heavy Belt", {}),
        ("Aberrant Sledge", {}),
        ("Adorned Coat", {}),
        ("Amethyst Ring", {}),
        ("Crude Bow", {}),
        ("Acrid Wand", {}),
        ("Rusted Cuirass", {}),
        ("Rusted Cuirass", {"Sockets": 3}),
        ("Utility Belt", {}),
    ]:
        add(
            "傳奇",
            C["proof"].get(name, ["Other"])[0],
            name,
            "未鑑定 · 3 洞" if extra else "未鑑定",
            "Unique",
            **extra,
        )
    add("地圖與寶石", "Waystones", "Waystone", "階級 15", title="換界石", WaystoneTier=15)
    add("地圖與寶石", "Waystones", "Waystone", "階級 14", title="換界石", WaystoneTier=14)
    add("地圖與寶石", "Tablet", "Abyss Tablet", "碑牌")
    add("地圖與寶石", "Jewels", "Ruby", "稀有珠寶", "Rare")
    add("地圖與寶石", "Jewels", "Ruby", "魔法珠寶", "Magic")
    add("地圖與寶石", "Jewels", "Time-Lost Ruby", "時迭珠寶", "Magic")
    add(
        "地圖與寶石",
        "Stackable Currency",
        "Uncut Skill Gem",
        "等級 20",
        title="未切割的技能寶石",
        GemLevel=20,
    )
    add(
        "地圖與寶石",
        "Stackable Currency",
        "Uncut Skill Gem",
        "等級 1",
        title="未切割的技能寶石",
        GemLevel=1,
    )
    add("地圖與寶石", "Quest Items", "Quest Item", "任務進度", title="任務物品")
    return result


def money_index(bs, fast):
    # Only assign a preview class where the stock filter supplies a name/class mapping.
    classes = {}
    for row in bs:
        names = next((v for k, op, v in row.cond if k == "BaseType" and op == "=="), ())
        cl = next((v for k, op, v in row.cond if k == "Class" and op == "=="), ())
        if "Stackable Currency" in cl:
            cls = "Stackable Currency"
        elif "Support Gems" in cl:
            cls = "Support Gems"
        elif len(cl) == 1 and row.group in ns.CURRENCY:
            cls = next(iter(cl))
        else:
            continue
        for n in names:
            classes[n] = cls
    cash = []
    for name in sorted(CASH):
        gem = re.fullmatch(r"(Uncut .* Gem) \(Level (\d+)\)", name)
        b = gem[1] if gem else name
        if b == "Origin Core":
            cls = "Pinnacle Keys"
        elif "Reliquary Key" in b:
            cls = "Vault Keys"
        elif b.endswith(" Tablet"):
            cls = "Tablet"
        elif b.endswith(" Wombgift"):
            cls = "Wombgifts"
        elif b in ("Djinn Barya", "Inscribed Ultimatum") or b.endswith(" Barya"):
            cls = "Coin"
        else:
            cls = classes.get(b, "Stackable Currency")
        level = int(gem[2]) if gem else 0
        if fast(item(cls, b, GemLevel=level)).tier == "restex":
            continue
        cash.append([name, C["translations"].get(b, ""), b, cls, level])
    return cash


def render(m, source, checks, name=TARGET):
    bs = parse(source)
    fast = indexed(bs)
    tw = C["translations"]
    gear = []
    for n in C["study"]:
        prices = {}
        for group in ("normal", "exceptional"):
            for k, q in sorted(m[group].get(n, {}).items()):
                trend = (
                    q.get("slots", {}).get("0", {}).get("change") if k in BANDS else q.get("week")
                )
                prices[k] = [q["ex"], q["n"], *(signal(n, k, q, r) for r in PRICED), trend]
        gear.append([n, tw[n], *C["proof"][n], prices])
    pool = []
    lookup = {}

    def pack(blocks):
        rows = []
        for block in blocks:
            ids = []
            for k, op, v in block.cond:
                condition = (k, op, tuple(sorted(v)) if isinstance(v, (list, frozenset)) else v)
                if condition not in lookup:
                    lookup[condition] = len(pool)
                    pool.append(condition)
                ids.append(lookup[condition])
            rows.append([block.kind, block.line, ids, "Continue" in block.act, block.tag])
        return rows

    uniques = []
    for b, names in sorted(C["unique"].items()):
        cls = C["proof"].get(b, ["Other"])[0]
        t = fast(item(cls, b, "Unique"))
        info = [[n, C["unique_trad"].get(n, "")] for n in sorted(names)]
        uniques.append([b, tw.get(b, b), info, t.line])
    zone = timezone(timedelta(hours=8))
    data = dict(
        gear=gear,
        uni=uniques,
        money=money_index(bs, fast),
        editions={"4": pack(parse(ns.source(4))), "4.5": pack(bs), "5": pack(parse(ns.source(5)))},
        pool=pool,
        labels={b.line: b.act for b in bs if b.show},
        examples=examples(fast),
        checked=checks,
        date=datetime.fromtimestamp(m["ts"], zone).strftime("%Y-%m-%d %H:%M"),
        asOf=m["asOf"],
        file=name,
        league=LEAGUE,
        version=ns.VERSION,
    )
    return (
        (ROOT / "layout.html")
        .read_text(encoding="utf8")
        .replace("__FLOOR__", str(FLOOR))
        .replace("__HIGHLIGHT__", str(HIGHLIGHT))
        .replace("__HIGHLIGHT_GROUP__", HIGHLIGHT_GROUP)
        .replace("__PRICE_GROUP__", PRICE_GROUP)
        .replace("__PRICE_TABLE__", PRICE_TABLE)
        .replace("__FILE__", name)
        .replace("__RELEASE__", name.removeprefix("Ange-T15-").removesuffix(".filter"))
        .replace("__STEM__", name.removesuffix(".filter"))
        .replace("__NSURL__", ns.URL)
        .replace("__PAYLOAD__", encode(data))
    )
