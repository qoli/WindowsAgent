"""Verify copied equipment and its resolved trade stats before local ranking."""

from collections import Counter
from dataclasses import dataclass
import hashlib
import json
import re
import time
import unicodedata

STRATEGY = "affix-weights-v1"
INDEX_REVISION = "7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d"
STAT = re.compile(r"explicit\.stat_[0-9]{1,10}")
NUMBER = re.compile(r"\+?([0-9]{1,5}(?:\.[0-9]{1,3})?)(?:\(([0-9.]+)-([0-9.]+)\))?")
_METRIC = {
    "ilvl",
    "quality",
    "crit",
    "ar",
    "ev",
    "es",
    "spirit",
    "dps",
    "life",
    "str",
    "dex",
    "int",
    "ms",
    "res",
}
WEAPON_METRICS = {"crit", "aps", "dps", "pdps", "edps"}
_GROUPS = {"weapon", "armour", "accessory", "jewel"}
_SLOTS = {
    "Body Armour": "胸甲",
    "Helmet": "頭部",
    "Boots": "鞋子",
    "Gloves": "手套",
    "Jewel": "珠寶",
    "Ring": "戒指",
    "Amulet": "項鍊",
    "Belt": "腰帶",
    "Staff": "長杖",
    "Wand": "法杖",
    "Bow": "弓",
    "Crossbow": "十字弓",
    "Warstaff": "細杖",
    "Quiver": "箭袋",
    "Shield": "盾牌",
    "Buckler": "輕盾",
    "Sceptre": "權杖",
    "Focus": "法器",
}
_ATTR = {"增加#%力量", "增加#%敏捷", "增加#%智慧"}
_SPEED = "增加#%移動速度"
_CAST = {"增加#%施法速度", "增加#%施放速度"}
_COMPONENTS = {
    "ev": {
        "#閃避值",
        "#護甲和閃避值",
        "增加#%閃避值",
        "增加#%護甲值和閃避",
        "增加#%閃避和能量護盾",
    },
    "ar": {
        "#護甲值",
        "#護甲和閃避值",
        "增加#%護甲值",
        "增加#%護甲值和閃避",
        "增加#%護甲值和能量護盾",
    },
    "es": {
        "#最大能量護盾",
        "增加#%能量護盾",
        "增加#%護甲值和能量護盾",
        "增加#%閃避和能量護盾",
    },
}
# These secondary rolls cannot define a standalone buyer use case. They
# should not displace a meaningful combination in the three-filter budget.
_INCIDENTAL = {
    "增加#%照亮範圍",
    "每個被擊殺的敵人,獲得#生命",
    "每個被擊殺的敵人,獲得#魔力",
}
_LABELS = {
    "#最大生命": "生命",
    "#最大魔力": "魔力",
    "增加#%移動速度": "跑速",
    "增加#%暴擊傷害加成": "暴傷",
    "增加#%施法速度": "施速",
    "增加#%施放速度": "施速",
    "增加#%攻擊速度": "攻速",
    "增加#%你的印記技能效果": "印記效果",
    "增加#%魔力回復率": "回魔率",
    "增加#%法術暴擊率": "法暴率",
    "增加#%找到的物品稀有度": "物品稀有度",
}


def require(value):
    if not value:
        raise ValueError("invalid smart pricing data")


@dataclass(frozen=True)
class Roll:
    key: str
    label: str
    value: int | float
    unit: str
    template: str
    line: str
    level: bool = False
    flat: bool = False

    def condition(self, minimum):
        return f"{self.label}≥{minimum}{self.unit}"


@dataclass(frozen=True)
class Observation:
    group: str
    slot: str
    base: str
    rarity: str
    unique: str | None
    rolls: tuple[Roll, ...]
    strategy: str = STRATEGY
    jewel_reference: bool = False
    pool: str = ""
    advanced: bool = False
    ilvl: int = 0


def _parse_line(text):
    """Extract real values separately from advanced ranges. Reject malformed ranges before ranking."""
    clean = "".join(unicodedata.normalize("NFKC", text).split())
    if "無法變動" in clean or re.search(r"[^\u3400-\u9fff0-9%+().,\-]", clean):
        return None
    matches = list(NUMBER.finditer(clean))
    if not 1 <= len(matches) <= 2:
        return None
    template = NUMBER.sub("#", clean)
    values, tokens = [], []
    for m in matches:
        value = float(m[1])
        if not 0 < value <= 50000:
            return None
        if m[2] is not None:
            try:
                low, high = float(m[2]), float(m[3])
            except ValueError:
                return None
            if not 0 <= low <= value <= high <= 50000:
                return None
        values.append(value)
        tokens.append(m[0])
    if len(values) == 2 and values[0] > values[1]:
        return None
    return template, values, tokens


def _stat(spec, template, group, category):
    if template == "#精魂" and category not in (
        "Body Armour",
        "Amulet",
        "Helmet",
        "Shield",
    ):
        return None
    if not spec["local"]:
        return spec["stat"]
    # Only category-resolved local/global pairs from the pinned trade table.
    if template in ("#命中值", "增加#%攻擊速度"):
        if group == "weapon" and category in ("Staff", "Wand", "Sceptre"):
            return None
        local = group == "weapon"
    elif "格擋" in template:
        local = category in ("Shield", "Buckler")
    else:
        local = group == "armour"
    return spec["local" if local else "stat"]


def _roll(index, text, group, category):
    parsed = _parse_line(text)
    if not parsed:
        return None
    template, values, tokens = parsed
    spec = index.get(template)
    if not spec:
        return None
    stat = _stat(spec, template, group, category)
    if not stat:
        return None
    level = "to Level of" in spec["ref"]
    flat = len(values) == 2
    value = int(sum(values) / len(values))
    if not value:
        return None
    label = _LABELS.get(template) or template.replace("增加", "").replace(
        "#%", ""
    ).replace("#", "").replace("全部", "")
    if flat:
        label = label.replace("附加至", "").replace("傷害", "") + "均傷"
    if not label or len(label) > 16:
        return None
    line = template
    for number in tokens:
        line = line.replace("#", number, 1)
    return Roll(
        "x" + stat.split("_")[-1],
        label,
        value,
        "%" if "#%" in template else "",
        template,
        line,
        level,
        flat,
    )


class Vocabulary:
    """Only this pinned vocabulary and the local catalog can supply query identities."""

    def __init__(self, vocab, bases, variants, digest):
        require(vocab["revision"] == INDEX_REVISION)
        self.digest = digest
        self.index = vocab["modifiers"]
        self.categories = vocab["categories"]
        self.bases = {
            x["EN"]: (x["Group"], x["TW"]) for x in bases if x["Group"] in _GROUPS
        }
        self.variants = {
            (v["NameEN"], v["BaseEN"]): v["NameTW"]
            for v in variants
            if v["Rarity"] == "unique"
        }
        for k, spec in self.index.items():
            require(
                STAT.fullmatch(spec["stat"])
                and (not spec["local"] or STAT.fullmatch(spec["local"]))
            )
            require(k.count("#") in (1, 2) and len(k) <= 48)
        self.level_keys = {
            "x" + v["stat"].split("_")[-1]
            for v in self.index.values()
            if "to Level of" in v["ref"]
        }

    @classmethod
    def load(cls, root, settings, bases, variants):
        body = (root / "appraisal.json").read_bytes()
        digest = hashlib.sha256(body).hexdigest()
        require(digest == settings["appraisalSha256"])
        return cls(json.loads(body), bases, variants, digest)

    def read(self, req):
        version = req.get("strategy")
        require(version == STRATEGY)
        require(
            set(req) - {"name", "strategy"}
            == {
                "mode",
                "id",
                "at",
                "league",
                "source",
                "base",
                "rarity",
                "corrupted",
                "advanced",
                "lines",
                "metrics",
            }
        )
        rarity = req["rarity"]
        require(
            rarity in ("rare", "magic", "unique")
            and req["source"] in ("clipboard", "ocr")
        )
        require(type(req["advanced"]) is bool and type(req["corrupted"]) is bool)
        require(req["source"] != "ocr" or not req["advanced"])
        base = req["base"]
        require(isinstance(base, str) and base in self.bases)
        group, tw = self.bases[base]
        category = self.categories.get(base, group)
        unique = None
        if rarity == "unique":
            require(isinstance(req.get("name"), str))
            unique = self.variants.get((req["name"], base))
            require(unique)
        else:
            require("name" not in req)
        lines, metrics = req["lines"], req["metrics"]
        require(
            isinstance(lines, list) and len(lines) <= 32 and isinstance(metrics, dict)
        )
        allowed = _METRIC | WEAPON_METRICS
        require(
            all(
                k in allowed and type(n) in (int, float) and 0 < n <= 1e7
                for k, n in metrics.items()
            )
        )
        parsed = []
        for row in lines:
            require(isinstance(row, dict) and set(row) == {"kind", "text"})
            kind, text = row["kind"], row["text"]
            require(
                kind in ("plain", "explicit", "implicit")
                and isinstance(text, str)
                and 0 < len(text) <= 180
                and text.isprintable()
            )
            require((kind == "plain") != req["advanced"])
            if kind == "implicit":
                continue
            roll = _roll(self.index, text, group, category)
            if roll and roll.template not in _INCIDENTAL:
                parsed.append(roll)
        counts = Counter(r.key for r in parsed)
        # Resist accidentally adding two hybrid affixes or selecting only one.
        rolls = [r for r in parsed if counts[r.key] == 1]
        if rarity != "unique":
            self._derived(rolls, group, category, metrics)
            from buyers import panel_rolls

            panel_rolls(rolls, group, category, metrics)
        rolls.sort(key=lambda r: r.key)
        require(len(rolls) <= 32)
        return Observation(
            group,
            _SLOTS.get(category, category),
            tw,
            rarity,
            unique,
            tuple(rolls[:32]),
            version,
            group == "jewel"
            and rarity == "magic"
            and req["advanced"]
            and len(rolls) == 1
            and sum(row["kind"] == "explicit" for row in lines) == 1
            and bool(re.search(r"\(\d+(?:\.\d+)?-\d+", rolls[0].line)),
            base if group == "jewel" else category,
            req["advanced"],
            int(metrics.get("ilvl", 0)),
        )

    @staticmethod
    def _derived(rolls, group, category, metrics):
        # Aggregate equipment metrics replace local component rolls, not global mods.
        replacements = {}
        if group == "weapon" and category not in ("Staff", "Sceptre", "Wand"):
            replacements["dps"] = (
                "武器DPS",
                lambda r: r.flat or r.template == "增加#%物理傷害",
            )
        if category == "Sceptre":
            replacements["spirit"] = ("精魂總值", lambda r: r.template == "#精魂")
        if group == "armour":
            for k, label in (("ev", "閃避"), ("ar", "護甲"), ("es", "能量護盾")):
                replacements[k] = (
                    label + "總值",
                    lambda r, k=k: r.template in _COMPONENTS[k],
                )
        for key, (label, replaced) in replacements.items():
            n = int(metrics.get(key, 0))
            if 1 <= n <= 50000:
                rolls[:] = [r for r in rolls if not replaced(r)]
                rolls.append(Roll(key, label, n, "", label + "#", label + str(n)))


def protected(item):
    """Mandatory comparisons cannot be removed to find more listings."""
    ids = set()
    attrs, damages, cast = set(), set(), set()
    for i, r in enumerate(item.rolls, 1):
        if r.level or r.template in (_SPEED, "#精魂") or r.key == "spirit":
            ids.add(i)
        if r.template in _ATTR:
            attrs.add(i)
        if r.flat and item.group != "weapon":
            damages.add(i)
        if r.template in _CAST:
            cast.add(i)
    if len(attrs) >= 2 and item.rarity == "unique":
        ids |= attrs
    if len(damages) >= 2:
        ids |= damages
    if any(item.rolls[i - 1].level for i in ids) and item.slot in ("長杖", "法杖"):
        ids |= cast
    return ids


def plan(item, table, deadline, cancelled):
    from buyers import buyer_plan

    if cancelled.is_set() or time.monotonic() > deadline:
        raise TimeoutError("expired plan")
    steps = buyer_plan(item, table) if item.rolls else []
    if cancelled.is_set() or time.monotonic() > deadline:
        raise TimeoutError("late plan")
    return steps
