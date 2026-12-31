"""Filter parser and ordered matching for the particular PoE2 DEFAULT releases."""

import operator
import re
from dataclasses import dataclass, field
from functools import lru_cache

import neversink as ns
from market import CAT, require
from policy import HIGHLIGHT_GROUP, PRICE_GROUP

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
        if self.group == HIGHLIGHT_GROUP:
            return self.tier.split("-", 1)[0]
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
