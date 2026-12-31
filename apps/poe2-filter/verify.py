"""Offline parser, order checks and replays for the particular PoE2 DEFAULT releases."""

import json
import operator
import re
from collections import Counter
from dataclasses import dataclass, field
from functools import lru_cache
from itertools import product

import neversink as ns
from build import TARGET, generate
from market import CAT, ROOT, require
from policy import FLOOR, PRICE_GROUP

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
    "Width",
    "Height",
    "BaseArmour",
    "BaseEvasion",
    "BaseEnergyShield",
}
STRINGS = {"Rarity", "Class", "BaseType"}
GEAR = set(CAT["gear_classes"])
STUDY = set(CAT["study"])
CASH = set(CAT["currency_proof"]) | {"Gold", "Origin Core"}
TYPES = set(CAT["classes"])
ITEMS = set(CAT["names"]) | {
    n
    for block in ns.FOUR.values()
    for line in block.splitlines()
    if line.startswith("\tBaseType ")
    for n in re.findall('"([^"]+)"', line)
}
COLORS = set("Red Green Blue Brown White Yellow Cyan Grey Orange Pink Purple".split())
SHAPES = set(
    "Circle Diamond Hexagon Square Star Triangle Cross Moon Raindrop Kite Pentagon UpsideDownHouse".split()
)
RARITIES = {"Normal", "Magic", "Rare", "Unique"}


def matches(condition, x):
    k, op, v = condition
    value = x.get(k, False if k in BOOL else 0)
    if k in STRINGS:
        return any(w in value for w in v) if op == "partial" else value in v
    if k == "HasExplicitMod":
        return (
            bool(x.get("Identified"))
            and sum(any(w in mod for w in v) for mod in x.get("mods", [])) >= op
        )
    return OPS[op](value, v)


@dataclass
class Block:
    show: bool
    line: int
    group: str
    tier: str
    cond: list = field(default_factory=list)
    act: dict = field(default_factory=dict)

    @property
    def tag(self):
        return self.group + "/" + self.tier

    @property
    def kind(self):
        if not self.show:
            return "hide"
        if self.group == PRICE_GROUP:
            return "base"
        if self.group == "chancing" or self.tier.startswith("chancing"):
            return "chance"
        if self.group in ("exoticbases", "exotic->exceptional"):
            return "special"
        if self.group == "uniques":
            return "unique"
        return "native"

    def matches(self, x):
        return all(matches(c, x) for c in self.cond)


def parse(text):
    blocks = []
    for i, raw in enumerate(text.splitlines(), 1):
        line = raw.partition("#")[0].strip()
        if not line:
            continue
        if line in ("Show", "Hide"):
            require(ns.LABEL.search(raw), f"missing block id at {i}")
            blocks.append(Block(line == "Show", i, *ns.key(raw)))
            continue
        require(blocks, "directive before first rule")
        b = blocks[-1]
        k, _, s = line.partition(" ")
        a = s.split()
        if k in STRINGS | NUM | BOOL | {"HasExplicitMod"}:
            require(not b.act, f"condition below action at {i}")
        if k in ("Class", "BaseType"):
            require(re.fullmatch(r'(?:== )?"[^"]+"(?: "[^"]+")*', s), line[:100])
            names = re.findall('"([^"]+)"', s)
            require(
                set(names) <= (TYPES if k == "Class" else ITEMS) and len(names) == len(set(names)),
                f"unknown or duplicate name at {i}",
            )
            b.cond.append((k, "==" if s.startswith("==") else "partial", frozenset(names)))
        elif k == "Rarity":
            require(a and len(a) == len(set(a)) and set(a) <= RARITIES, line)
            b.cond.append((k, "==", frozenset(a)))
        elif k in BOOL:
            require(s in ("True", "False"), line)
            b.cond.append((k, "=", s == "True"))
        elif k in NUM:
            m = re.fullmatch(r"(?:(==|=|>=|<=|<|>) )?(\d+)", s)
            require(m, line)
            b.cond.append((k, m[1] or "", int(m[2])))
        elif k == "HasExplicitMod":
            require(re.fullmatch(r'>=\d+(?: "[^"]+")+', s), line)
            b.cond.append((k, int(a[0][2:]), re.findall('"([^"]+)"', s)))
        else:
            require(k not in b.act and "Continue" not in b.act, f"duplicate action at {i}")
            if k in ("SetBackgroundColor", "SetTextColor", "SetBorderColor"):
                require(len(a) in (3, 4) and all(v.isdigit() and int(v) <= 255 for v in a), line)
            elif k == "SetFontSize":
                require(s.isdigit() and 18 <= int(s) <= 45, line)
            elif k == "PlayAlertSound":
                require(len(a) == 2 and 1 <= int(a[0]) <= 16 and 0 < int(a[1]) <= 300, line)
            elif k == "PlayEffect":
                require(a[0] in COLORS and a[1:] in ([], ["Temp"]), line)
            elif k == "MinimapIcon":
                require(
                    len(a) == 3 and a[0] in ("0", "1", "2") and a[1] in COLORS and a[2] in SHAPES,
                    line,
                )
            elif k == "Continue":
                require(not s and b.show, line)
            elif k == "DisableDropSound":
                require(s == "True", line)
            else:
                raise ValueError("unknown directive " + line[:100])
            b.act[k] = s
    return blocks


def item(cls, base, rar="Normal", **args):
    width, height = CAT["proof"].get(base, [None, None, None, [0, 0]])[-1]
    return dict(
        {
            "Class": cls,
            "BaseType": base,
            "Rarity": rar,
            "AreaLevel": 79,
            "ItemLevel": 80,
            "StackSize": 1,
            "Width": width,
            "Height": height,
        },
        **args,
    )


def play(bs, x):
    for b in bs:
        if b.matches(x) and "Continue" not in b.act:
            return b
    raise ValueError(f"no match for {x['BaseType']}")


def indexed(bs):
    # Split out the string tests once. Retain the same order as a forward scan.
    masks = {}
    partial = {}
    unconstrained = {}
    for key in STRINGS:
        masks[key] = {}
        partial[key] = []
        unconstrained[key] = 0
        for i, block in enumerate(bs):
            if "Continue" in block.act:
                continue
            cond = next((c for c in block.cond if c[0] == key), None)
            if not cond:
                unconstrained[key] |= 1 << i
            elif cond[1] == "partial":
                partial[key].append((cond, 1 << i))
            else:
                for word in cond[2]:
                    masks[key][word] = masks[key].get(word, 0) | (1 << i)

    remaining = [(b, tuple(c for c in b.cond if c[0] not in STRINGS)) for b in bs]

    @lru_cache(maxsize=4096)
    def mask(k, value):
        bits = unconstrained[k] | masks[k].get(value, 0)
        for condition, bit in partial[k]:
            if matches(condition, {k: value}):
                bits |= bit
        return bits

    @lru_cache(maxsize=8192)
    def prepare(cls, base, rarity):
        bits = mask("Class", cls) & mask("BaseType", base) & mask("Rarity", rarity)
        selected = []
        while bits:
            first = bits & -bits
            selected.append(remaining[first.bit_length() - 1])
            bits ^= first
        return selected

    def fast(x):
        for b, conds in prepare(x["Class"], x["BaseType"], x["Rarity"]):
            if all(matches(c, x) for c in conds):
                return b
        raise ValueError("unmatched item")

    return fast


def check_blocks(bs):
    require(bs and bs[-1].show and not bs[-1].cond, "missing terminal Show")
    require(len({b.tag for b in bs}) == len(bs), "duplicate block id")
    custom = [b for b in bs if b.group == PRICE_GROUP]
    require(custom and any(not b.show for b in custom), "missing price rules")
    for b in bs:
        require(b.cond or b is bs[-1], "early catch-all")
        cond = {k: (op, v) for k, op, v in b.cond}
        if not b.show:
            test, classes = cond.get("Class", ("", set()))
            require(
                test == "==" and classes and classes <= GEAR | {"Jewels", "Waystones"},
                "currency or progression Hide " + b.tag,
            )
        if b.group != PRICE_GROUP:
            continue
        require(
            set(cond)
            == {
                "Rarity",
                "AreaLevel",
                "ItemLevel",
                "AlwaysShow",
                "Corrupted",
                "Mirrored",
                "Class",
                "BaseType",
                "Sockets",
                "Quality",
            },
            "base conditions changed",
        )
        require(
            cond["Rarity"] in (("==", {"Normal", "Magic"}), ("==", {"Magic"}))
            and cond["AreaLevel"] == (">=", 65),
            "rarity or campaign leak",
        )
        require(
            all(cond[k] == ("=", False) for k in ("AlwaysShow", "Corrupted", "Mirrored")),
            "special status leak",
        )
        test, names = cond["BaseType"]
        require(
            test == "=="
            and names <= STUDY
            and not names & (CASH | ns.EXOTIC)
            and not ("Normal" in cond["Rarity"][1] and names & ns.CHANCE_BASES),
            "unsafe base filter list",
        )
        op, classes = cond["Class"]
        require(
            op == "==" and classes <= GEAR and all(CAT["proof"][n][0] in classes for n in names),
            "price rule class mismatch",
        )
        require("Continue" not in b.act and (b.show or not b.act), "price rule actions")
    return custom


def market_expected(m, x, native):
    """Independent oracle. None means the underlying NS4.5 rule must stay intact."""
    if (
        x["Rarity"] not in ("Normal", "Magic")
        or x["AreaLevel"] < 65
        or any(x.get(k) for k in ("AlwaysShow", "Corrupted", "Mirrored"))
        or native.group in ("exoticbases", "chancing")
        or native.tier
        in {
            "overqual1q1",
            "oversockt1s3",
            "oversockt1s2",
            "chancingoverqual",
            "chancingoversocket3",
            "chancingoversocket2",
        }
    ):
        return None
    name, level = x["BaseType"], x["ItemLevel"]
    extra = x.get("Sockets", 0) > CAT["proof"][name][1]
    quality = x.get("Quality", 0) >= 21
    if extra or quality:
        if level < 79:
            return None
        keys = (["s"] if extra else []) + (["q"] if quality else [])
        prices = m["exceptional"].get(name, {})
        rows = [prices.get(k + ("79" if level < 82 else "82")) for k in keys]
        if all(row and row["ex"] < FLOOR for row in rows):
            return False
        return True if any(row and row["ex"] >= FLOOR for row in rows) else None
    band = "<75" if level < 75 else "75-79" if level <= 79 else str(level) if level <= 82 else "83+"
    row = m["normal"].get(name, {}).get(band)
    return None if row is None else row["ex"] >= FLOOR


def protected_region(text):
    # The same headings occur in the introductory table of contents.
    first = text.rindex("# [[2800]] Uniques")
    return text[first : text.index("# [[2900]]", first)]


def verify(text, m):
    bs = parse(text)
    custom = check_blocks(bs)
    unique_body = protected_region(text)
    require(
        unique_body == protected_region(ns.source(4))
        and len([b for b in bs if b.group == "uniques"])
        == unique_body.count("Rarity Unique")
        == 18,
        "NS4 unique section changed",
    )
    require(ns.FOUR[ns.CHANCING] + "\n\n" in text, "NS4 chancing changed")
    require(text == generate(m), "unexpected edits to generated filter")
    totals = Counter()
    four = indexed(parse(ns.source(4)))
    five = indexed(parse(ns.source(5)))
    unpriced = indexed(parse(ns.assemble("")))
    actual = indexed(bs)
    reached = set()

    def replay(x, group, expected=None):
        out = actual(x)
        if expected is not None and out.show != expected:
            raise ValueError(f"{group} {x} matched {out.tag}, visibility expected {expected}")
        reached.add(out.line)
        totals[group] += 1
        return out

    def replay_gear(x, group):
        ref = unpriced(x)
        expected = market_expected(m, x, ref)
        hit = replay(x, group, ref.show if expected is None else expected)
        if expected is None:
            require(hit.tag == ref.tag and hit.act == ref.act, "stock rule changed " + str(x))
        elif x["Rarity"] == "Magic" and not (
            x.get("Quality", 0) >= 21 or x.get("Sockets", 0) > CAT["proof"][x["BaseType"]][1]
        ):
            require(hit.group == PRICE_GROUP, "blue price rule bypassed " + str(x))
        return hit

    # No match can fall through a Hide for a currency class, including a new class.
    cash_types = TYPES - GEAR - {"Waystones", "Jewels"}
    cash_types |= {"Currency", "Unknown Currency", "Socketable", "Uncut Skill Gem", "Unknown"}
    for cls, area, level, count, rarity in product(
        sorted(cash_types),
        (1, 64, 65, 79, 83, 100),
        (1, 81, 100),
        (1, 2, 5, 20, 9999),
        ("Normal", "Magic", "Rare"),
    ):
        replay(
            item(cls, "Unpriced", rarity, AreaLevel=area, ItemLevel=level, StackSize=count),
            "specialClasses",
            True,
        )
    for name in sorted(CASH):
        for cls in ("Stackable Currency", "Augment", "Omen", "Map Fragments", "Wombgifts"):
            for area, stack in (
                (1, 1),
                (64, 2),
                (65, 1),
                (79, 1),
                (79, 4),
                (79, 8),
                (83, 20),
                (100, 9999),
            ):
                x = item(cls, name, AreaLevel=area, ItemLevel=area, StackSize=stack)
                hit = replay(x, "currency", True)
                require(int(hit.act.get("SetFontSize", 32)) >= 30, "minimized currency " + name)
    for b in sorted(set(CAT["unique"]) | STUDY | {"New unique"}):
        cls = CAT["proof"].get(b, ["New"])[0]
        for extra in (
            {},
            {"Corrupted": True},
            {"Sockets": 3},
            {"Quality": 27},
            {"TwiceCorrupted": True},
        ):
            x = item(cls, b, "Unique", **extra)
            hit = replay(x, "unique", True)
            require(hit.tag == four(x).tag, "wrong NS4 unique " + b)
        for unique in CAT["unique"].get(b, []):
            # Change the hidden identity and affixes of a drop without changing its label.
            x = item(cls, b, "Unique", Name=unique, Identified=False, mods=["unobservable", unique])
            require(
                replay(x, "unique", True).tag == four(item(cls, b, "Unique")).tag,
                "unidentified outcome leak",
            )
    for b in ns.CHANCE_BASES:
        for level in (1, 65, 79, 80, 81, 82, 83, 100):
            for r, corrupt, mirror in product(
                ("Normal", "Magic", "Rare", "Unique"), (True, False), (True, False)
            ):
                x = item("Belts", b, r, ItemLevel=level, Corrupted=corrupt, Mirrored=mirror)
                hit = replay_gear(x, "chance")
                require(
                    (hit.group == "chancing") == (r == "Normal" and not corrupt and not mirror),
                    "chancing rarity/state",
                )
                if hit.group == PRICE_GROUP:
                    require(r == "Magic", "belt price leak")
    # These decisions are computed from ungrouped prices independently of the generator.
    for b in sorted(STUDY):
        cls, cap, _, _ = CAT["proof"][b]
        for level in (1, 74, 75, 78, 79, 80, 81, 82, 83, 100):
            for sockets, q in (
                (0, 0),
                (cap, 20),
                (0, 21),
                (cap, 24),
                (cap, 27),
                *(([(cap + 1, 0), (cap + 1, 21), (cap + 1, 27)]) if cap else []),
            ):
                for rarity, group in (("Normal", "white"), ("Magic", "blue")):
                    x = item(cls, b, rarity, ItemLevel=level, Quality=q, Sockets=sockets)
                    replay_gear(x, group)
            if level == 81:
                for rarity in ("Normal", "Magic", "Rare"):
                    for state in (
                        {"AreaLevel": 64},
                        {"AreaLevel": 65},
                        {"Corrupted": True},
                        {"Mirrored": True},
                        {"AlwaysShow": True},
                    ):
                        x = item(cls, b, rarity, ItemLevel=level, **state)
                        hit = replay_gear(x, "status")
                        if state != {"AreaLevel": 65}:
                            require(hit.group != PRICE_GROUP, "gate outside scope")
        for r, level, tier in product(("Magic", "Rare"), (65, 74, 79, 80, 81, 82, 83), range(6)):
            x = item(cls, b, r, ItemLevel=level, UnidentifiedItemTier=tier, Identified=False)
            hit = replay_gear(x, "unidentified")
            require(five(x).show <= unpriced(x).show <= four(x).show, "unpriced NS envelope")
            if r == "Rare":
                require(hit.group != PRICE_GROUP, "price rule reached rare gear")
            if level == 81 and tier == 0:
                require(
                    actual(dict(x, mods=["Hellion's", "Runic", "Merciless"])) is hit,
                    "unknown affix used for gear",
                )
        for state in ({"Quality": 21}, {"Sockets": cap + 1}, {"AreaLevel": 64}):
            x = item(cls, b, "Rare", ItemLevel=80, **state)
            hit = replay_gear(x, "rare")
            require(five(x).show <= hit.show <= four(x).show, "rare envelope " + b)
    for tier, region, r in product(range(1, 17), (64, 77, 78, 79, 82), ("Normal", "Magic", "Rare")):
        x = item("Waystones", "Waystone", r, AreaLevel=region, WaystoneTier=tier)
        hit = replay(x, "maps")
        require(five(x).show <= hit.show <= four(x).show, "map envelope")
        if region == 79 and r == "Normal":
            require(hit.show == (tier >= 13), "mapping threshold")
    for cls, name in [
        ("Quest Items", "Quest"),
        ("Instance Local Items", "Unknown"),
        ("Pinnacle Keys", "Origin Core"),
        ("Coin", "Djinn Barya"),
        ("Vault Keys", "New Key"),
        ("Quest Items", "Silver Key"),
        ("Coin", "Inscribed Ultimatum"),
    ]:
        replay(item(cls, name), "progress", True)
    # Prove each new block has a winning match in the full ordered filter, including low bands.
    for b in custom:
        require(b.line in reached, "unreachable price rule " + b.tag)
        base = sorted(next(v for k, op, v in b.cond if k == "BaseType"))[0]
        x = item(CAT["proof"][base][0], base, "Magic", ItemLevel=1)
        for k, op, v in b.cond:
            if k in NUM and op in (">=", "", "=", "=="):
                x[k] = v
        for rarity in next(v for k, _, v in b.cond if k == "Rarity"):
            x["Rarity"] = rarity
            require(play(bs, x) is b and actual(x) is b, "shadowed rule " + b.tag)
            totals["order"] += 1
    return {
        "total": sum(totals.values()),
        "blocks": len(bs),
        "reachable": len(reached),
        "priceBlocks": len(custom),
        "ns4UniquesIdentical": True,
        **totals,
    }


if __name__ == "__main__":
    market = json.loads((ROOT / "market.json").read_bytes())
    print(
        json.dumps(verify((ROOT / TARGET).read_text(encoding="utf8"), market), ensure_ascii=False)
    )
