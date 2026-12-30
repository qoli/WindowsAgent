"""Offline grammar subset and first-match tests. Does not run the game."""

import json
import operator
import re
from collections import Counter
from dataclasses import dataclass, field
from itertools import product
from pathlib import Path

from build import TARGET, generate
from market import CAT, ROOT, require
from policy import FLOOR, unique_groups

OPS = {
    "": operator.eq,
    "=": operator.eq,
    "==": operator.eq,
    "<": operator.lt,
    ">": operator.gt,
    "<=": operator.le,
    ">=": operator.ge,
}
BOOL = {
    "Identified",
    "AlwaysShow",
    "Corrupted",
    "TwiceCorrupted",
    "Mirrored",
    "HasVaalUniqueMod",
    "IsVaalUnique",
    "AnyEnchantment",
}
NUM = {
    "AreaLevel",
    "ItemLevel",
    "UnidentifiedItemTier",
    "StackSize",
    "Sockets",
    "Quality",
    "WaystoneTier",
    "GemLevel",
}
ITEMS = set(CAT["names"])
TYPES = set(CAT["classes"])
COLORS = set("Red Green Blue Brown White Yellow Cyan Grey Orange Pink Purple".split())
SHAPES = set(
    "Circle Diamond Hexagon Square Star Triangle Cross Moon Raindrop Kite Pentagon UpsideDownHouse".split()
)


@dataclass
class Block:
    show: bool
    line: int
    tag: str
    kind: str
    cond: list = field(default_factory=list)
    act: dict = field(default_factory=dict)

    def matches(self, x):
        for k, op, v in self.cond:
            value = x.get(k, False if k in BOOL else 0)
            if k in ("Class", "BaseType", "Rarity"):
                if op == "partial":
                    if not any(word in value for word in v):
                        return False
                elif value not in v:
                    return False
            elif k == "HasExplicitMod":
                if sum(any(word in m for word in v) for m in x.get("mods", [])) < op:
                    return False
            elif not OPS[op](value, v):
                return False
        return True


def parse(text, original=False):
    blocks = []
    tag = kind = ""
    for i, raw in enumerate(text.splitlines(), 1):
        if raw.startswith("# ") and " / " in raw:
            tag, kind = raw[2:].split(" / ", 1)
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        if line in ("Show", "Hide"):
            blocks.append(Block(line == "Show", i, tag, kind))
            continue
        require(blocks, "directive before first rule")
        b = blocks[-1]
        k, _, s = line.partition(" ")
        a = s.split()
        if not original and b.act:
            require(k.startswith(("Set", "Play", "Minimap")), "condition after action")
        if k in ("Class", "BaseType"):
            require(re.fullmatch(r'(?:== )?"[^"]+"(?: "[^"]+")*', s), line[:70])
            words = re.findall(r'"([^"]+)"', s)
            exact = s.startswith("==")
            if not original:
                acceptable = (
                    (TYPES if k == "Class" else ITEMS)
                    if exact
                    else (
                        {"Tablet"}
                        if k == "Class"
                        else {"Uncut Skill Gem", "Uncut Spirit Gem", "Uncut Support Gem"}
                    )
                )
                require(set(words) <= acceptable and len(set(words)) == len(words), line[:90])
            b.cond.append((k, "==" if exact else "partial", frozenset(words)))
        elif k == "Rarity":
            require(
                a and len(set(a)) == len(a) and set(a) <= set("Normal Magic Rare Unique".split()),
                line,
            )
            b.cond.append((k, "==", frozenset(a)))
        elif k in BOOL:
            require(s in ("True", "False"), line)
            b.cond.append((k, "=", s == "True"))
        elif (
            k in NUM
            or original
            and k in ("Width", "Height", "BaseArmour", "BaseEvasion", "BaseEnergyShield")
        ):
            m = re.fullmatch(r"(?:(==|=|>=|<=|<|>) )?(\d+)", s)
            require(m, line)
            b.cond.append((k, m[1] or "", int(m[2])))
        elif original and k == "HasExplicitMod":
            b.cond.append((k, int(a[0][2:]), re.findall('"([^"]+)"', s)))
        else:
            if not original:
                require(k not in b.act, line)
                if k in ("SetBackgroundColor", "SetTextColor", "SetBorderColor"):
                    require(
                        len(a) == 4
                        and all(v.isdigit() and 0 <= int(v) <= 255 for v in a)
                        and int(a[-1]) >= 180,
                        line,
                    )
                elif k == "SetFontSize":
                    require(s.isdigit() and 23 <= int(s) <= 45, line)
                elif k == "PlayAlertSound":
                    require(len(a) == 2 and 1 <= int(a[0]) <= 16 and 0 < int(a[1]) <= 75, line)
                elif k == "PlayEffect":
                    require(a[0] in COLORS and a[1:] in ([], ["Temp"]), line)
                elif k == "MinimapIcon":
                    require(
                        len(a) == 3
                        and a[0] in ("0", "1", "2")
                        and a[1] in COLORS
                        and a[2] in SHAPES,
                        line,
                    )
                else:
                    raise ValueError("unknown or forbidden directive " + line)
            else:
                require(
                    k
                    in (
                        "SetBackgroundColor",
                        "SetTextColor",
                        "SetBorderColor",
                        "SetFontSize",
                        "PlayAlertSound",
                        "PlayEffect",
                        "MinimapIcon",
                        "Continue",
                        "DisableDropSound",
                    ),
                    line,
                )
            b.act[k] = s
    return blocks


def item(cls, base, rar="Normal", **args):
    return dict(
        {
            "Class": cls,
            "BaseType": base,
            "Rarity": rar,
            "AreaLevel": 79,
            "ItemLevel": 80,
            "StackSize": 1,
        },
        **args,
    )


def play(blocks, x):
    for b in blocks:
        if b.matches(x) and "Continue" not in b.act:
            return b
    raise ValueError("unmatched " + str(x))


def check_blocks(bs):
    require(bs and bs[-1].show and not bs[-1].cond, "missing last Show")
    require(len({b.tag for b in bs}) == len(bs), "label collision")
    seen = set()
    for b in bs:
        require(b.cond or b is bs[-1], "premature catch-all")
        require(tuple(b.cond) not in seen, "duplicate " + b.tag)
        seen.add(tuple(b.cond))
        require(
            not any(k in ("HasExplicitMod", "UnidentifiedItemTier") for k, op, v in b.cond),
            "roll dependency",
        )
        require("Continue" not in b.act, "fallthrough unsupported")
        for k, n in Counter(k for k, op, v in b.cond).items():
            if n > 1:
                require(
                    k == "ItemLevel"
                    and n == 2
                    and {o for a, o, v in b.cond if a == k} == {">=", "<="},
                    "unexpected double condition",
                )
        if b.show:
            require("SetFontSize" in b.act and b.kind != "hide", "invalid visible rule")
        else:
            require(not b.act and b.kind == "hide", "unexpected action on Hide")
            r = {k: (op, v) for k, op, v in b.cond}
            require(
                set(r)
                <= {"Class", "BaseType", "AreaLevel", "ItemLevel", "Rarity", "Sockets", "Quality"},
                "unsafe Hide attributes",
            )
            require(
                {"Class", "BaseType", "AreaLevel", "ItemLevel", "Rarity", "Quality"} <= set(r),
                "unbounded Hide",
            )
            require(
                r["Class"][0] == "==" and r["Class"][1] <= set(CAT["gear_classes"]),
                "non-equipment Hide",
            )
            require(
                r["BaseType"][0] == "==" and r["BaseType"][1] <= set(CAT["study"]),
                "outside equipment catalog",
            )
            require(not (r["BaseType"][1] & set(CAT["currency_proof"])), "currency name in Hide")
            require(
                all(CAT["proof"][n][0] in r["Class"][1] for n in r["BaseType"][1]),
                "name/class discrepancy",
            )
            require(
                r["AreaLevel"] == (">=", 65) and r["Rarity"] == ("==", {"Normal", "Magic", "Rare"}),
                "rarity or campaign leak",
            )
    require(any(not b.show for b in bs), "no price gate")


def indexed(bs):
    # Preserve source order even for partial matches. The next function compares the result
    # with a literal forward scan for block witnesses.
    cache = {}

    def fast(x):
        key = x.get("BaseType", "")
        if key not in cache:
            cache[key] = [
                b
                for b in bs
                if all(op != "==" or key in v for k, op, v in b.cond if k == "BaseType")
            ]
        return play(cache[key], x)

    return fast


def witness(bs, b):
    x = item("Unseen class", "Unseen name", AreaLevel=79)
    choices = {}
    for k, op, v in b.cond:
        if k in ("BaseType", "Rarity", "Class"):
            choices[k] = sorted(v)
        elif op == "<":
            x[k] = v - 1
        elif op == "<=":
            x[k] = v
        elif op == ">":
            x[k] = v + 1
        else:
            x[k] = v
    for n in choices.get("BaseType", [x["BaseType"]]):
        classes = choices.get("Class", [x["Class"]])
        if n in CAT["proof"] and CAT["proof"][n][0] in classes:
            classes = [CAT["proof"][n][0]]
        for c in classes:
            for r in choices.get("Rarity", ["Normal"]):
                a = dict(x, Class=c, BaseType=n, Rarity=r)
                if play(bs, a) is b:
                    return a
    return None


def expected(m, b, level, ns, quality):
    # Independent oracle: read the numeric observations directly, with no rule grouping code.
    cap = CAT["proof"][b][1]
    if quality >= 21 or cap and ns > cap:
        if level < 79:
            return True
        tier = "79" if level <= 81 else "82"
        checks = []
        if quality >= 21:
            checks.append("q" + tier)
        if cap and ns > cap:
            checks.append("s" + tier)
        return any(m["exceptional"].get(b, {}).get(tag, {}).get("ex", 26) >= 26 for tag in checks)
    j = "<75" if level < 75 else "75-79" if level < 80 else str(level) if level < 83 else "83+"
    return m["normal"].get(b, {}).get(j, {}).get("ex", 26) >= 26


def verify(text, m, canonical=True):
    bs = parse(text)
    check_blocks(bs)
    require(FLOOR == 26, "floor must be 26E")
    fast = indexed(bs)
    totals = Counter()
    hit = Counter()
    missing = []
    for b in bs:
        sample = witness(bs, b)
        if sample is None or fast(sample) is not b:
            missing.append(b.tag)
    require(not missing, "shadowed " + str(missing)[:240])

    def check(x, shown=True, group="protected"):
        b = fast(x)
        if b.show != shown:
            raise ValueError(str(x) + " -> " + b.tag + " expected " + str(shown))
        totals[group] += 1
        hit[b.tag] += 1
        return b

    cash = (
        "Stackable Currency",
        "Incubators",
        "Map Fragments",
        "Omen",
        "Augment",
        "Wombgifts",
        "Coin",
        "Vault Keys",
        "Pinnacle Keys",
        "Currency",
        "Unknown Currency",
        "Socketable",
        "Uncut Skill Gem",
    )
    for cls, area, level, stack in product(
        cash, [1, 64, 65, 79, 82, 100], [1, 79, 81, 82, 100], [1, 2, 4, 5, 19, 20, 100, 9999]
    ):
        check(
            item(cls, "Future currency", AreaLevel=area, ItemLevel=level, StackSize=stack),
            group="currency",
        )
    for name in sorted(set(m["prices"]) | set(CAT["currency_proof"])):
        group = m["prices"].get(name, [""])[0]
        cls = {
            "Runes": "Augment",
            "SoulCores": "Augment",
            "Idols": "Augment",
            "Ritual": "Omen",
            "Fragments": "Map Fragments",
            "LineageSupportGems": "Support Gems",
        }.get(group, "Stackable Currency")
        gem = re.fullmatch(r"(Uncut .* Gem) \(Level (\d+)\)", name)
        for area, stack in product((1, 64, 65, 79, 82, 100), (1, 2, 5, 20, 1000)):
            check(
                item(
                    cls,
                    name if not gem else gem[1],
                    AreaLevel=area,
                    ItemLevel=area,
                    StackSize=stack,
                    GemLevel=int(gem[2]) if gem else 0,
                ),
                group="currency",
            )
    for n in [
        "Scroll of Wisdom",
        "Orb of Augmentation",
        "Alchemy Shard",
        "Chance Shard",
        "Regal Shard",
        "Transmutation Shard",
        "Artificer's Shard",
        "Simulacrum Splinter",
        "Verisium",
        "Gold",
        "Breach Splinter",
        "Mirror of Kalandra",
    ]:
        check(item("Stackable Currency", n), group="currency")
    for c in [
        "Quest Items",
        "Instance Local Items",
        "Jewels",
        "Tablet",
        "Abyss Tablet",
        "Waystones",
        "Pinnacle Keys",
        "Fishing Rods",
        "Coin",
        "Skill Gems",
        "Support Gems",
        "Vault Keys",
        "New",
    ]:
        for n in ["Origin Core", "Future item", "Greatsword"]:
            check(item(c, n, ItemLevel=79))
    for c, n in [
        ("Coin", "Test of Time Barya"),
        ("New", "Expedition Logbook"),
        ("Stackable Currency", "Uncut Skill Gem"),
        ("Rings", "Future Ring"),
        ("Wands", "Future Wand"),
        ("Gloves", "Unknown unique"),
    ]:
        check(item(c, n))
    g = unique_groups(m)
    for base, names in CAT["unique"].items():
        c = CAT["proof"].get(base, ["Other"])[0]
        x = item(c, base, "Unique")
        b = check(x, group="unique")
        if len(names) > 1:
            require(b.kind in ("multi", "potential"), "ambiguous " + base)
        for name in names:
            test = check(
                dict(x, Identified=True, Name=name, mods=["unobservable", name]), group="unique"
            )
            require(b is test, "unique outcome leak")
        if b.kind == "shard":
            require(len(names) == 1 and base in g["shard"], "unsafe shard")
            for k in [
                "Corrupted",
                "Mirrored",
                "AnyEnchantment",
                "TwiceCorrupted",
                "HasVaalUniqueMod",
                "IsVaalUnique",
                "Quality",
                "Sockets",
            ]:
                r = check(
                    dict(x, **{k: 20 if k == "Quality" else 3 if k == "Sockets" else True}),
                    group="unique",
                )
                if k != "Sockets" or c in CAT["long"] + CAT["short"]:
                    require(r.kind != "shard", "exceptional shard")
    for name in ("Heavy Belt", "Utility Belt", "Silk Robe", "Diamond", "Sapphire"):
        require(
            check(item("Belts", name, "Unique")).kind == "potential", "top ambiguity lost " + name
        )
    require(check(item("Bows", "Crude Bow", "Unique")).kind in ("roll", "chase"), "roll-sensitive")
    for name in CAT["study"]:
        c, cap, _, _ = CAT["proof"][name]
        for area in (1, 64):
            for r in ("Normal", "Magic", "Rare"):
                check(item(c, name, r, AreaLevel=area))
        physical = {(0, 0), (cap, 20), (0, 21), (cap, 28)}
        if cap:
            physical.update({(cap + 1, 0), (cap + 1, 20), (cap + 1, 21)})
        for level, (ns, q) in product([74, 75, 79, 80, 81, 82, 83, 100], sorted(physical)):
            wanted = expected(m, name, level, ns, q)
            for rar in ("Normal", "Magic", "Rare"):
                x = item(c, name, rar, ItemLevel=level, Sockets=ns, Quality=q, Identified=False)
                r = check(x, wanted, "gear")
                if rar != "Normal" and level in (79, 82):
                    changed = check(
                        dict(
                            x,
                            mods=["T1 six rare mods"],
                            UnidentifiedItemTier=5,
                            Name="rolled",
                            DPS=9999,
                        ),
                        wanted,
                        "blind",
                    )
                    require(changed is r, "hidden result affected the label")
                if rar == "Normal" and level == 82 and ns == 0:
                    check(dict(x, AreaLevel=65), wanted, "zone")
                    check(dict(x, AreaLevel=100), wanted, "zone")
    if canonical:
        require(text == generate(m), "file differs from the validated build")
    return dict(
        total=sum(totals.values()),
        counts=dict(totals),
        blocks=len(bs),
        show=sum(b.show for b in bs),
        hide=sum(not b.show for b in bs),
        reachable=len(bs) - len(missing),
    )


if __name__ == "__main__":
    import sys

    path = Path(sys.argv[1]) if len(sys.argv) > 1 else ROOT / TARGET
    m = json.loads((path.parent / "market.json").read_text(encoding="utf-8"))
    print(json.dumps(verify(path.read_text(encoding="utf-8-sig"), m), ensure_ascii=False))
