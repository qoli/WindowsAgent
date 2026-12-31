"""Verify copied equipment and its resolved trade stats before local ranking."""

from collections import Counter
import csv
from pathlib import Path
from dataclasses import dataclass
import hashlib
import json
import re
import time
import unicodedata

STRATEGY = "affix-weights-v5"
BASE_IMPLICITS = "base_implicits.json"
INDEX_REVISION = "7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d"
PREFIX = {
    "explicit": "x",
    "crafted": "c",
    "fractured": "f",
    "rune": "r",
    "desecrated": "d",
    "enchant": "e",
}
DOMAIN = {p: d for d, p in PREFIX.items()}
SOURCE_LABELS = {
    "crafted": "工藝",
    "fractured": "破裂",
    "rune": "符文",
    "desecrated": "褻瀆",
    "enchant": "汙染附魔",
}
STAT = re.compile(
    r"(explicit|crafted|fractured|rune|desecrated|enchant)\.stat_([0-9]{1,10}|448592698\|[1-9][0-9]{0,2})"
)
MODIFIER_KEY = re.compile(r"[xcfrde][0-9]{1,10}|x448592698\|[1-9][0-9]{0,2}")
MAX_SOURCES = 8
SOURCE_DETAIL_LIMIT = 136


def domain_of(key):
    return DOMAIN[key[0]] if MODIFIER_KEY.fullmatch(key) else None


def trade_stat(key):
    return DOMAIN[key[0]] + ".stat_" + key[1:]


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
# Explicit, positive charge rates in the pinned vocabulary. These are not
# percentages. Never turn a fractional rate into a zero or promote unrelated
# decimal text (e.g. increased cast time) to a searchable minimum.
CHARGE_RATES = {
    "x731781020",  # flask
    "x1102738251",  # life flask
    "x2200293569",  # mana flask
    "x185580205",  # charm
    "x1873752457",  # charges per second
}
_GROUPS = {"weapon", "armour", "accessory", "jewel", "flask"}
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
# This roll benefits enemies. A minimum would select a worse item.
_REVERSE = {"在你存在範圍內的敵人獲得等同於#%傷害的額外混沌傷害"}
_LABELS = {
    "#點力量": "力量",
    "#點敏捷": "敏捷",
    "#點智慧": "智慧",
    "#至#點物理荊棘傷害": "物理荊棘",
    "每個被擊殺的敵人,獲得#生命": "擊殺回復生命",
    "每個被擊殺的敵人,獲得#魔力": "擊殺回復魔力",
    "以#%物理攻擊傷害偷取生命": "物攻偷取生命",
    "以#%物理攻擊傷害偷取魔力": "物攻偷取魔力",
    "增加#%盟友的攻擊速度": "盟友攻速",
    "擊中時有#%機率造成癱瘓": "擊中癱瘓",
    "投射物有#%機率從地形額外連鎖一次": "地形額外連鎖",
    "加快#%你造成的點燃造成傷害的速度": "點燃加速",
    "#全部攻擊技能等級": "攻擊技能",
    "增加#%攻擊元素傷害": "攻擊元素傷",
    "可以有#個額外工藝詞綴": "工藝位",
    "弓的攻擊額外發射#支箭矢": "額外箭",
    "弓攻擊擁有#%滿溢機率發射一個額外投射物": "滿溢",
    "增加#%護甲值,閃避和能量護盾": "三防",
    "#最大生命": "生命",
    "#最大魔力": "魔力",
    "藥劑每秒獲得#充能": "藥劑每秒充能",
    "生命藥劑每秒獲得#充能": "生命藥劑每秒充能",
    "魔力藥劑每秒獲得#充能": "魔力藥劑每秒充能",
    "護符每秒獲得#充能": "護符每秒充能",
    "增加#%移動速度": "跑速",
    "增加#%暴擊傷害加成": "暴傷",
    "增加#%施法速度": "施速",
    "增加#%施放速度": "施速",
    "增加#%攻擊速度": "攻速",
    "增加#%你的印記技能效果": "印記效果",
    "增加#%魔力回復率": "回魔率",
    "增加#%法術暴擊率": "法暴率",
    "增加#%找到的物品稀有度": "物品稀有度",
    "增加#%你以暴擊施加之傷害型異常狀態的幅度": "暴擊傷害型異常幅度",
    "增加等同於你#%最大能量護盾的異常狀態門檻": "能盾轉異常門檻",
    "當你獲得一顆狂怒球時,有#%機率獲得一顆額外的狂怒球": "獲得額外狂怒球機率",
    "處於你存在範圍中的友方每秒回復#生命": "友方每秒回復生命",
    "每當你使用號令技能時,有#%滿溢機率獲得一層傀儡大師": "號令獲傀儡大師滿溢",
    "在你存在範圍內的友方獲得等同於#%傷害的額外混沌傷害": "友方額外混沌傷害",
    "獲得等同於最大生命#%的額外最大能量護盾": "生命轉額外能盾",
    "對被點燃敵人偷取#%物理攻擊傷害為生命": "點燃敵人物攻偷取生命",
    "處於你存在範圍中的友方增加#%暴擊傷害加成": "友方暴傷",
    "攻擊獲得等同於物理傷害#%的額外混沌傷害": "攻擊物理額外混沌",
    "增加#%處於你存在範圍中的友方所造成的傷害": "友方傷害",
    "當你擊殺一名敵人時,有#%機率開始能量護盾充能": "擊殺啟動能盾充能",
    "#你可以在目標身上施加的最大穿刺數量": "目標最大穿刺數",
    **{
        "處於你存在範圍中的友方造成#至#額外攻擊" + e + "傷害": "友方攻擊" + e + "傷害"
        for e in ["物理", "冰冷", "火焰", "閃電"]
    },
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

    @property
    def source(self):
        domain = domain_of(self.key)
        return domain if domain in SOURCE_LABELS else None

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
    omitted_base_lines: int = 0
    visible_reference: bool = False
    overlap: tuple[Roll, ...] = ()
    effects: tuple[tuple[str, str], ...] = ()
    possible_runes: frozenset[str] = frozenset()

    @property
    def search_rolls(self):
        # A paired bound must never enter ordinary scoring, combination
        # selection or totals. Only the lower endpoint may reach a search.
        return self.rolls or self.overlap[:1]


# Exact numeric collisions observed in rune-tagged item copies and market
# listings. These values can only withhold an estimate. They never identify
# a rune, authorize a query, add a stat ID, or substitute for actual rolls.
_RUNE_COLLISIONS = {
    "armour": {
        "#最大生命": {(75,)},
        "#%火焰抗性": {(18,)},
        "#%冰冷抗性": {(18,)},
        "#%閃電抗性": {(18,)},
        "#點力量": {(12,)},
        "#點敏捷": {(12,)},
        "增加#%魔力回復率": {(18,)},
        "每秒回復#%生命": {(0.45,)},
    },
    "weapon": {
        "增加#%物理傷害": {(18,), (20,), (36,), (54,)},
        "附加#至#閃電傷害": {(1, 30)},
        "弓的攻擊額外發射#支箭矢": {(1,)},
        "弓攻擊擁有#%滿溢機率發射一個額外投射物": {(50,)},
    },
}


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


def _roll(index, text, group, category, domain="explicit", *, parsed=None):
    if domain != "explicit":
        text = text.replace("、", ",")
    if parsed is None:
        parsed = _parse_line(text)
    if not parsed:
        return None
    template, values, tokens = parsed
    spec = index.get(template)
    if not spec or template in _REVERSE:
        return None
    stat = _stat(spec, template, group, category)
    if not stat:
        return None
    level = "to Level of" in spec["ref"]
    flat = len(values) == 2
    key = PREFIX[domain] + stat.split("_")[-1]
    if key in CHARGE_RATES and not flat and not values[0].is_integer():
        value = values[0]
    else:
        value = int(sum(values) / len(values))
    if not value:
        return None
    label = _LABELS.get(template) or template.replace("增加", "").replace(
        "#%", ""
    ).replace("#", "").replace("全部", "")
    if flat:
        label = label.replace("附加至", "").replace("傷害", "") + "均傷"
    # The vocabulary already bounds templates. The planner checks the
    # complete displayed step after ranking, independently of stat identity.
    if not label:
        return None
    if domain != "explicit":
        label = SOURCE_LABELS[domain] + label
    line = template
    for number in tokens:
        line = line.replace("#", number, 1)
    return Roll(
        key,
        label,
        value,
        "%" if "#%" in template else "",
        template,
        line,
        level,
        flat,
    )


# The pinned trade category combines flasks and charms. Some local stats
# have different names, signs or IDs in the general equipment dictionary.
# These reviewed templates are limited to ordinary flask/charm affixes.
FLASK_TABLE = Path(__file__).with_name("flask_affixes.csv").read_bytes()
REDUCED_CHARGES = "x388617051"


@dataclass(frozen=True)
class FlaskAffix:
    scope: str
    side: str
    template: str
    key: str
    label: str
    priority: int
    minimum: float
    maximum: float


def _flask_index():
    rows = csv.DictReader(FLASK_TABLE.decode("utf8").splitlines())
    out = {}
    keys = set()
    for row in rows:
        f = FlaskAffix(
            row["scope"],
            row["side"],
            row["template"],
            "x" + row["stat"],
            row["label"],
            int(row["priority"]),
            float(row["minimum"]),
            float(row["maximum"]),
        )
        require(
            f.scope in ("All", "Life", "Mana", "Charm", "Flask")
            and f.side in ("prefix", "suffix")
            and f.template.count("#") == 1
            and re.fullmatch(r"[㐀-鿿#%]{2,48}", f.template)
            and re.fullmatch(r"x[0-9]{1,10}", f.key)
            and f.label
            and 70 <= f.priority <= 100
            and 0 < f.minimum <= f.maximum <= 50000
            and f.key not in keys
            and f.template not in out
        )
        out[f.template] = f
        keys.add(f.key)
    require(REDUCED_CHARGES in keys)
    return out


FLASK_AFFIXES = _flask_index()


def _flask_roll(text, base, category):
    # The advanced copy displays reduced consumption as 26(26-24)%.
    # Only reverse endpoints for this exact signed local stat.
    clean = "".join(unicodedata.normalize("NFKC", text).split())
    reduced = re.fullmatch(r"每次使用減少(\d+)\((\d+)-(\d+)\)%充能", clean)
    if reduced and int(reduced[2]) > int(reduced[3]):
        clean = f"每次使用減少{reduced[1]}({reduced[3]}-{reduced[2]})%充能"
    parsed = _parse_line(clean)
    if not parsed:
        return None
    template, values, _ = parsed
    spec = FLASK_AFFIXES.get(template)
    if not spec or category not in ("Flask", "Charm"):
        return None
    if spec.scope not in ("All", category):
        if category != "Flask" or not base.endswith(" " + spec.scope + " Flask"):
            return None
    value = values[0]
    if not spec.minimum <= value <= spec.maximum:
        return None
    if value.is_integer():
        value = int(value)
    elif spec.key not in CHARGE_RATES or value not in (0.15, 0.2, 0.25):
        return None
    return Roll(
        spec.key, spec.label, value, "%" if "#%" in template else "", template, text
    )


class Vocabulary:
    """Only this pinned vocabulary and the local catalog can supply query identities."""

    def __init__(self, vocab, bases, variants, digest):
        require(vocab["revision"] == INDEX_REVISION)
        self.digest = digest
        self.base_implicits = {}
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
        self.sources = vocab["sources"]
        require(self.sources.keys() == SOURCE_LABELS.keys())
        self.level_keys = set()
        for domain, entries in {"explicit": self.index, **self.sources}.items():
            require(entries)
            for k, spec in entries.items():
                require(k.count("#") in (1, 2) and len(k) <= 48)
                for stat in (spec["stat"], spec["local"] or spec["stat"]):
                    m = STAT.fullmatch(stat)
                    require(m and m[1] == domain)
                    require(domain_of(PREFIX[domain] + m[2]) == domain)
                    if "to Level of" in spec["ref"]:
                        self.level_keys.add(PREFIX[domain] + m[2])

    @classmethod
    def load(cls, root, settings, bases, variants):
        body = (root / "appraisal.json").read_bytes()
        digest = hashlib.sha256(body).hexdigest()
        require(digest == settings["appraisalSha256"])
        vocab = cls(json.loads(body), bases, variants, digest)
        if "baseImplicitsSha256" in settings:
            data = (root / BASE_IMPLICITS).read_bytes()
            require(
                len(data) <= 2 << 20
                and hashlib.sha256(data).hexdigest() == settings["baseImplicitsSha256"]
            )
            vocab.set_base_implicits(json.loads(data))
        return vocab

    def set_base_implicits(self, doc):
        """Only suppress ambiguous plain lines. This index cannot grant stat IDs."""
        require(doc["format"] == 1 and doc["appraisal"] == self.digest)
        bases = doc["bases"]
        require(isinstance(bases, dict) and 0 < len(bases) <= len(self.bases))
        for name, entries in bases.items():
            require(
                name in self.bases
                and isinstance(entries, dict)
                and 0 < len(entries) <= 16
            )
            for template, bounds in entries.items():
                require(template in self.index and isinstance(bounds, (list, tuple)))
                require(len(bounds) == template.count("#"))
                for pair in bounds:
                    require(isinstance(pair, (list, tuple)) and len(pair) == 2)
                    require(all(type(x) in (int, float) for x in pair))
                    require(0 <= pair[0] <= pair[1] <= 50000)
        self.base_implicits = bases

    def equivalent_sources(self, template, group, category, corrupted):
        """Same wording and the same slot-resolved official effect, across domains."""
        spec = self.index.get(template)
        if not spec:
            return ""
        stat = _stat(spec, template, group, category)
        if not stat or "|" in stat:
            return ""
        prefixes = []
        for domain, entries in self.sources.items():
            if domain == "enchant" and not corrupted:
                continue
            other = entries.get(template)
            if not other or other["ref"] != spec["ref"]:
                continue
            if _stat(other, template, group, category) == domain + stat.removeprefix(
                "explicit"
            ):
                prefixes.append(PREFIX[domain])
        return "".join(sorted(prefixes))

    def read(self, req):
        version = req.get("strategy")
        require(version == STRATEGY)
        require(type(req.get("impact", False)) is bool)
        require(
            set(req) - {"name", "strategy", "impact"}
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
            and req["source"] in ("clipboard", "ocr", "memory")
        )
        require(type(req["advanced"]) is bool and type(req["corrupted"]) is bool)
        require(req["source"] == "clipboard" or not req["advanced"])
        base = req["base"]
        require(isinstance(base, str) and base in self.bases)
        group, tw = self.bases[base]
        category = self.categories.get(base, group)
        if group == "flask":
            require(rarity in ("magic", "rare") and category in ("Flask", "Charm"))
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
        if "ilvl" in metrics:
            require(type(metrics["ilvl"]) is int and 1 <= metrics["ilvl"] <= 100)
        implicit = (
            self.base_implicits.get(base, {})
            if not req["advanced"] and rarity != "unique"
            else {}
        )
        visible = (
            bool(self.base_implicits)
            and req["source"] in ("memory", "ocr")
            and rarity != "unique"
            and group != "flask"
        )
        omitted = 0
        overlaps = []
        secondary = []
        parsed = []
        for row in lines:
            require(isinstance(row, dict) and set(row) == {"kind", "text"})
            kind, text = row["kind"], row["text"]
            require(
                (kind in ("plain", "explicit", "implicit") or kind in SOURCE_LABELS)
                and isinstance(text, str)
                and 0 < len(text) <= 180
                and text.isprintable()
            )
            if group == "flask":
                require(kind not in SOURCE_LABELS)
                require((kind == "plain") != req["advanced"])
                if kind != "implicit":
                    roll = _flask_roll(text, base, category)
                    if roll:
                        parsed.append(roll)
                continue
            if kind in SOURCE_LABELS:
                # Only a tagged game copy can claim a special market domain.
                # Never fall back to the explicit interpretation of a failed match.
                require(req["source"] == "clipboard")
                if kind == "enchant":
                    require(req["corrupted"])
                roll = _roll(self.sources[kind], text, group, category, kind)
                require(roll is not None)
                parsed.append(roll)
            else:
                require((kind == "plain") != req["advanced"])
                if kind == "implicit":
                    continue
                parts = _parse_line(text)
                if not parts:
                    continue
                # A tooltip can show both a base property and a higher affix
                # with the same template. Compare each endpoint before any
                # duplicate, mean-damage or panel calculation.
                bounds = implicit.get(parts[0])
                if bounds and all(
                    lo <= n <= hi for (lo, hi), n in zip(bounds, parts[1], strict=True)
                ):
                    omitted += 1
                    if (
                        visible
                        and req["source"] == "memory"
                        and len(lines) == 2
                        and len(bounds) == 1
                    ):
                        candidate = _roll(
                            self.index, text, group, category, parsed=parts
                        )
                        if candidate:
                            overlaps.append(candidate)
                    continue
                roll = _roll(self.index, text, group, category, parsed=parts)
                if roll:
                    if roll.template not in _INCIDENTAL:
                        parsed.append(roll)
                    elif visible:
                        secondary.append(roll)
        counts = Counter(r.key for r in parsed)
        # Resist accidentally adding two hybrid affixes or selecting only one.
        require(all(counts[r.key] == 1 for r in parsed if r.source))
        rolls = [r for r in parsed if counts[r.key] == 1]
        possible_runes = set()
        if group == "flask":
            # A magic card can have at most one of each. Conflicting
            # readings cannot be combined as evidence for a better item.
            sides = {FLASK_AFFIXES[r.template].side for r in parsed}
            if len(sides) != len(parsed):
                rolls = []
        elif rarity != "unique":
            self._derived(rolls, group, category, metrics)
            from buyers import ELEMENTAL_RESISTS, panel_rolls

            # Check the actual tuple before total resistance hides individual
            # values. A relaxed minimum or an average can coincide by chance.
            if visible:
                signatures = _RUNE_COLLISIONS.get(group, {})
                for r in rolls:
                    if (
                        r.template not in signatures
                        or "r"
                        not in self.equivalent_sources(
                            r.template, group, category, req["corrupted"]
                        )
                    ):
                        continue
                    values = tuple(float(m[1]) for m in NUMBER.finditer(r.line))
                    if values in signatures[r.template]:
                        possible_runes.add(r.key)
                        if r.template in ELEMENTAL_RESISTS:
                            possible_runes.add("res")
            panel_rolls(rolls, group, category, metrics)
        if not rolls and not parsed and len(secondary) == 1:
            rolls = secondary
        # Two different values of one base template on a single controller
        # card only establish an effect floor. OCR can repeat a misread row.
        overlap = ()
        if (
            not rolls
            and len(overlaps) == 2
            and overlaps[0].key == overlaps[1].key
            and overlaps[0].value != overlaps[1].value
        ):
            overlap = tuple(sorted(overlaps, key=lambda r: r.value))
        rolls.sort(key=lambda r: r.key)
        require(len(rolls) <= 32)
        effects = []
        if visible:
            for r in rolls or overlap[:1]:
                if r.key == "res":
                    effects.append(("res", "total"))
                elif domain_of(r.key) == "explicit":
                    prefixes = self.equivalent_sources(
                        r.template, group, category, req["corrupted"]
                    )
                    if prefixes:
                        effects.append((r.key, prefixes))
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
            omitted_base_lines=omitted,
            visible_reference=visible,
            overlap=overlap,
            effects=tuple(effects),
            possible_runes=frozenset(possible_runes),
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
                rolls[:] = [r for r in rolls if r.source or not replaced(r)]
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


def plan(item, table, deadline, cancelled, impact=None):
    from buyers import buyer_plan

    if cancelled.is_set() or time.monotonic() > deadline:
        raise TimeoutError("expired plan")
    steps = buyer_plan(item, table, impact)
    for step in steps:
        attach_effects(item, step)
        if step.get("narrow"):
            attach_effects(item, step["narrow"])
    if cancelled.is_set() or time.monotonic() > deadline:
        raise TimeoutError("late plan")
    return steps


def attach_effects(item, step):
    if not item.effects:
        return
    keys = {f["key"] for f in step["filters"]}
    effects = {k: p for k, p in item.effects if k in keys}
    if effects:
        step["effects"] = effects
        if item.possible_runes.intersection(effects):
            step["possibleRune"] = True
