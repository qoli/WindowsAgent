"""Slot priorities and exact, locally verified PoE2DB tier matches. No I/O per item."""

from collections import defaultdict
import csv
from dataclasses import dataclass
import hashlib
import io
import json
from pathlib import Path
import re

from appraisal import FLASK_AFFIXES, FLASK_TABLE, NUMBER, require
from prepare_tiers import FORMAT, SOURCE, _PAGES

TABLE = Path(__file__).with_name("affix_weights.csv")
OVERRIDES = TABLE.with_name("affix_overrides.csv")
COLUMNS = "攻擊武器 法術 權杖 防具 手套 鞋子 箭袋 飾品 珠寶 傳奇".split()
CODES = set(
    """level speed spirit pdps dps crit aps ally minion presence cast spell_crit
spell extra flat attack_speed attack critical penetration projectile damage mark ailment
mechanic life defence guard conversion chaos res all_res resist mana regen attributes
rarity flask sustain incidental unknown arrow surpassing craft_slot component""".split()
)
PANEL = {
    "dps": "dps",
    "pdps": "pdps",
    "edps": "pdps",
    "crit": "crit",
    "aps": "aps",
    "spirit": "spirit",
    "res": "res",
    "ar": "defence",
    "ev": "defence",
    "es": "defence",
}
DROP = (
    "擊殺",
    "照亮",
    "暈眩門檻",
    "能力值需求",
    "每秒生命回復",
    "荊棘",
    "受招架減益",
    "沙盤",
    "偷取",
    "每擊中一名敵人",
    "命中值",
    "每秒回復",
    "擊退距離",
)
RANGE = re.compile(r"\([0-9.]+-[0-9.]+\)")


def kind(roll):
    """Match only templates already resolved to a verified positive trade ID."""
    if roll.key in PANEL:
        return PANEL[roll.key]
    t = roll.template
    if t == "弓的攻擊額外發射#支箭矢":
        return "arrow"
    if t == "弓攻擊擁有#%滿溢機率發射一個額外投射物":
        return "surpassing"
    if t == "可以有#個額外工藝詞綴":
        return "craft_slot"
    if roll.level:
        return "level"
    if t in ("#最大元素灌注數量", "增加#%對完全破甲敵人造成的傷害") or any(
        word in t for word in DROP
    ):
        return "incidental"
    if "友方" in t or "盟友" in t:
        return "ally"
    if "召喚物" in t or "幽影" in t:
        return "minion"
    if t == "增加#%移動速度":
        return "speed"
    if t == "#精魂":
        return "spirit"
    if "存在範圍" in t:
        return "presence"
    if "護甲值也會套用" in t or "減免" in t or "等同#%閃避值的偏斜" in t:
        return "conversion"
    if "藥劑" in t or "護符" in t:
        return "flask"
    if "傷害補償" in t or "消耗轉換" in t:
        return "sustain"
    if t in ("#最大生命", "增加#%最大生命"):
        return "life"
    if "最大魔力" in t:
        return "mana"
    if "魔力回復率" in t:
        return "regen"
    if "稀有度" in t:
        return "rarity"
    if t in (
        "#點力量",
        "#點敏捷",
        "#點智慧",
        "#點全部能力值",
        "增加#%力量",
        "增加#%敏捷",
        "增加#%智慧",
    ):
        return "attributes"
    if "穿透" in t and "抗性" in t:
        return "penetration"
    if "全元素抗性" in t or "最大" in t and "抗性" in t:
        return "all_res"
    if t == "#%混沌抗性":
        return "chaos"
    if t in ("#%火焰抗性", "#%冰冷抗性", "#%閃電抗性"):
        return "resist"
    if any(s in t for s in ("印記", "詛咒")):
        return "mark"
    if "你身上" in t or "門檻" in t:
        return "incidental"
    if (
        t == "擊中時有#%機率造成癱瘓"
        or "異常狀態" in t
        or any(
            s in t
            for s in (
                "感電",
                "冰凍累積",
                "中毒",
                "穿刺",
                "點燃",
                "冰緩",
                "易燃",
                "流血",
            )
        )
    ):
        return "ailment"
    if "施法速度" in t or "施放速度" in t:
        return "cast"
    if "法術暴擊" in t:
        return "spell_crit"
    if "暴擊" in t and ("暴擊率" in t or "暴擊傷害" in t):
        return "critical"
    if "攻擊速度" in t:
        return "attack_speed"
    if roll.flat and "附加" in t:
        return "flat"
    if "額外" in t and "傷害" in t:
        return "extra"
    if "法術傷害" in t:
        return "spell"
    if any(s in t for s in ("投射物", "弓技能", "箭袋")):
        return "projectile"
    if "傷害" in t and any(
        s in t for s in ("攻擊", "近戰", "持弓", "匕首", "劍", "細杖")
    ):
        return "attack"
    if any(
        s in t
        for s in (
            "圖騰",
            "陷阱",
            "戰吼",
            "危險",
            "植物",
            "招架",
            "碎片技能",
            "捷光環",
            "盛怒",
        )
    ):
        return "mechanic"
    if t.endswith("傷害") and "承受" not in t and "敵人" not in t:
        return "damage"
    if any(s in t for s in ("能量護盾", "閃避值", "護甲值", "格擋機率")):
        return "guard"
    return "unknown"


def column(item):
    if item.unique:
        return "傳奇"
    if item.slot in ("鞋子", "手套", "箭袋", "權杖"):
        return item.slot
    if item.slot in ("法器", "法杖", "長杖"):
        return "法術"
    return {
        "jewel": "珠寶",
        "accessory": "飾品",
        "weapon": "攻擊武器",
        "armour": "防具",
    }[item.group]


@dataclass(frozen=True)
class Rank:
    role: str
    base: int
    score: int
    tier: int = 0


class WeightTable:
    def __init__(self, tiers, rules, overrides=b""):
        self.digest = hashlib.sha256(
            rules + b"\0" + tiers + b"\0" + overrides + b"\0" + FLASK_TABLE
        ).hexdigest()
        data = json.loads(tiers)
        self.families = defaultdict(list)
        for family in data["families"]:
            key = (family["category"], family["template"])
            self.families[key].append(family["tiers"])
        table = csv.reader(io.StringIO(rules.decode("utf-8-sig")))
        require(next(table, None) == ["代碼", "詞綴", *COLUMNS, "說明"])
        self.scores = {}
        for row in table:
            require(
                len(row) == len(COLUMNS) + 3
                and row[0] not in self.scores
                and row[1]
                and row[-1]
            )
            values = list(map(int, row[2:-1]))
            require(all(0 <= n <= 100 for n in values))
            self.scores[row[0]] = dict(zip(COLUMNS, values))
        require(self.scores.keys() == CODES)
        require(
            all(not any(self.scores[k].values()) for k in ("unknown", "incidental"))
        )

        self.overrides = {}
        if overrides:
            rows = csv.reader(io.StringIO(overrides.decode("utf-8-sig")))
            require(next(rows, None) == ["詞池", "詞綴模板", "權重", "說明"])
            for pool, pattern, value, reason in rows:
                key = (pool, pattern)
                require(reason and key in self.families and key not in self.overrides)
                require(0 <= int(value) <= 100)
                self.overrides[key] = int(value)

    @classmethod
    def load(cls, root, settings, vocab):
        body = (root / "affix_tiers.json").read_bytes()
        require(
            len(body) <= 4_000_000
            and hashlib.sha256(body).hexdigest() == settings["affixTiersSha256"]
        )
        data = json.loads(body)
        require(
            data["format"] == FORMAT
            and data["source"] == SOURCE
            and data["appraisal"] == vocab.digest
        )
        require(data["pages"].keys() == _PAGES.keys() and data["families"])
        for family in data["families"]:
            name = family["template"]
            require(
                name in vocab.index and family["tiers"] and family["side"] in (1, 2)
            )
            require(family["pages"] and set(family["pages"]) <= data["pages"].keys())
            for level, bounds, spawn in family["tiers"]:
                require(
                    type(level) is int
                    and 1 <= level <= 100
                    and type(spawn) is int
                    and spawn > 0
                )
                require(
                    len(bounds) == name.count("#")
                    and all(0 <= lo <= hi <= 50000 for lo, hi in bounds)
                )
        return cls(body, TABLE.read_bytes(), OVERRIDES.read_bytes())

    def in_pool(self, item, roll):
        """Is the numeric tuple possible in this slot? Never assign a tier here."""
        if roll.source or roll.key in PANEL or RANGE.search(roll.line):
            return False
        values = [float(m[1]) for m in NUMBER.finditer(roll.line)]
        return any(
            (not item.ilvl or item.ilvl >= level)
            and len(values) == len(bounds)
            and all(lo <= n <= hi for n, (lo, hi) in zip(values, bounds))
            for ladder in self.families.get((item.pool, roll.template), ())
            for level, bounds, _ in ladder
        )

    def tier(self, item, roll):
        # Ordinary tiers are not unique ranges. An explicit value without its
        # brackets can match only a fixed-value tier in an advanced copy.
        if (
            item.unique
            or not item.advanced
            or roll.key in PANEL
            or roll.source not in (None, "fractured")
        ):
            return 0, 0
        ladders = self.families.get((item.pool, roll.template), ())
        if not ladders:
            return 0, 0
        values = []
        for token in NUMBER.finditer(roll.line):
            n, lo, hi = token.groups()
            values.append([float(lo or n), float(hi or n)])
        matches = set()
        for ladder in ladders:
            for tier, (level, bounds, _) in enumerate(ladder, 1):
                if values == bounds and (not item.ilvl or item.ilvl >= level):
                    matches.add((tier, len(ladder)))
        if len(matches) != 1:
            return 0, 0
        tier, count = matches.pop()
        # A one-tier jewel mod cannot get a free top-tier bonus.
        bonus = (12, 7, 3)[tier - 1] if tier <= 3 and count >= 3 else 0
        return tier, bonus

    def rank(self, item, roll):
        if item.group == "flask":
            spec = FLASK_AFFIXES[roll.template]
            require(spec.key == roll.key)
            return Rank("flask", spec.priority, spec.priority)
        role = kind(roll)
        if (
            roll.source
            and column(item) == "攻擊武器"
            and (
                roll.flat or role == "attack_speed" or roll.template == "增加#%物理傷害"
            )
            and any(r.key in ("pdps", "edps", "dps") for r in item.rolls)
        ):
            role = "component"
        base = self.scores[role][column(item)]
        if (
            not item.unique
            and roll.source in (None, "fractured")
            and role not in ("unknown", "incidental", "component")
        ):
            base = self.overrides.get((item.pool, roll.template), base)
        if item.unique and not roll.source and not RANGE.search(roll.line):
            return Rank(role, base, 0)
        tier, bonus = self.tier(item, roll)
        return Rank(role, base, base + bonus if base else 0, tier)

    def receipt(self, item):
        return [
            dict(key=r.key, kind=x.role, base=x.base, score=x.score, tier=x.tier)
            for r in item.search_rolls
            for x in (self.rank(item, r),)
        ]
