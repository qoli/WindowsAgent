"""Local semantic review of identified equipment. No trade requests or price inputs."""

from collections import Counter
from dataclasses import dataclass
import hashlib
import json
import math
import re
import time
import unicodedata

from qwen_client import ModelUnavailable
from research.qwen4 import protocol

STRATEGY = "qwen4-equipment-v1"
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
    value: int
    unit: str
    template: str
    line: str
    level: bool = False
    flat: bool = False

    def condition(self, minimum):
        return f"{self.label}≥{minimum}{self.unit}"

    def threshold(self, step):
        # Skill levels and discrete mechanics are not continuous rolls.
        if self.level or self.template == _SPEED or self.value < 7:
            return self.value
        if step == 1:
            return max(1, self.value - max(1, round(self.value * 0.065)))
        if step == 2:
            return max(1, math.floor(self.value * 0.85))
        return self.value


@dataclass(frozen=True)
class Observation:
    group: str
    slot: str
    base: str
    rarity: str
    unique: str | None
    rolls: tuple[Roll, ...]


def _parse_line(text):
    """Extract real values separately from advanced ranges. No raw text in prompts."""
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
        require(
            set(req) - {"name"}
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
        require(
            all(
                k in _METRIC and type(n) in (int, float) and 0 < n <= 1e7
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
        rolls.sort(key=lambda r: r.key)
        return Observation(
            group, _SLOTS.get(category, category), tw, rarity, unique, tuple(rolls[:32])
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
    """These identities are independent of the order proposed by the model."""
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


def _steps(item, approved, focus, anchors):
    """Rank by overlap and specificity, never by asking price or last response."""
    rolls = dict(enumerate(item.rolls, 1))

    def priority(rows):
        return (len(set(focus).intersection(rows)), len(rows), tuple(-i for i in rows))

    choices = [rows for rows in approved if anchors.issubset(rows)]
    if not choices:
        return []
    strict = max(choices, key=priority)
    # Require at least two original conditions when removing a secondary.
    pairs = [rows for rows in choices if len(rows) == 2 and set(rows) < set(strict)]

    def thresholds(rows, step):
        return {i: rolls[i].threshold(step) for i in rows}

    path = [thresholds(strict, 0), thresholds(strict, 1)]
    if pairs:
        pair = max(pairs, key=priority)
        path.append(thresholds(pair, 1))
    path.append(thresholds(strict, 2))
    floors = thresholds(anchors or strict, 2)
    if not anchors and pairs:
        floors = thresholds(pair, 2)
    chain = protocol.relaxation_chain(approved, anchors=floors, steps=path)
    result = []
    prev = {}
    for step in chain[:3]:
        missing = set(prev) - set(step)
        change = (
            "原值"
            if not prev
            else ("不限" + rolls[min(missing)].label if missing else "放寬數值")
        )
        result.append(
            {
                "detail": "  ".join(rolls[i].condition(n) for i, n in step.items()),
                "change": change,
                "filters": [{"key": rolls[i].key, "min": n} for i, n in step.items()],
            }
        )
        prev = step
    return result


def plan(item, model, deadline, cancelled):
    if not item.rolls:
        return []
    data = dict(
        slot=item.slot,
        rarity=item.rarity,
        base=item.base,
        affixes=[("傳奇詞綴" if item.unique else "詞綴", r.line) for r in item.rolls],
    )
    messages, row_map = protocol.prepare(**data, unique_name=item.unique)
    if not row_map:
        return []
    anchors = protected(item)
    if item.unique:
        # Same-name unique searches already constrain the type. Only rolls
        # with visible ranges are eligible to be additional search anchors.
        anchors.intersection_update(row_map)
    if not anchors.issubset(row_map) or len(anchors) > 3:
        return []
    try:
        focus = row_map
        if messages:
            schema = {
                "type": "object",
                "properties": {
                    k: {"type": "integer", "enum": list(range(len(row_map) + 1))}
                    for k in "abc"
                },
                "required": list("abc"),
                "additionalProperties": False,
            }
            content = model.complete(messages, schema, deadline, cancelled)
            focus = protocol.selected_rows(content, row_map)
        if not focus:
            return []
        options = list(protocol.proposals(row_map, focus))
        if anchors and not any(anchors.issubset(rows) for rows in options):
            essential = sorted(anchors) + [i for i in focus if i not in anchors]
            options = [tuple(essential[:3])] + options[:4]
        # Review independently even when the original item has three or fewer mods.
        messages, schema, mapping = protocol.review(
            **data, focus=focus, options=options, unique_name=item.unique
        )
        content = model.complete(messages, schema, deadline, cancelled)
        approved = protocol.reviewed_rows(content, mapping)
        if cancelled.is_set() or time.monotonic() > deadline:
            raise ModelUnavailable("late result")
        return _steps(item, approved, focus, anchors)
    except ValueError as exc:
        raise ModelUnavailable("invalid selector response") from exc
