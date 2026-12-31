"""Deterministic comparison plans from local item data and a slot-specific weight table."""

from dataclasses import replace
from itertools import combinations
import math

from appraisal import (
    CHARGE_RATES,
    FLASK_AFFIXES,
    MAX_SOURCES,
    SOURCE_DETAIL_LIMIT,
    Roll,
    WEAPON_METRICS,
    protected,
    require,
)
from weights import RANGE


ELEMENTAL_RESISTS = frozenset(("#%火焰抗性", "#%冰冷抗性", "#%閃電抗性"))
_DEFENCE = {"ar", "es", "ev"}
# Positive, higher-is-better effects for one bounded comparison. A zero
# weight (including an unknown or reversed effect) is not itself eligibility.
_SECONDARY = {
    "#命中值",
    "使用弓類武器時增加#%命中值",
    "#每秒生命回復",
    "每個被擊殺的敵人,獲得#生命",
    "每個被擊殺的敵人,獲得#魔力",
    "擊殺時恢復#%生命",
    "以#%物理攻擊傷害偷取生命",
    "以#%物理攻擊傷害偷取魔力",
    "增加#%魔力偷取量",
    "#至#點物理荊棘傷害",
    "增加等同於你#%最大能量護盾的異常狀態門檻",
    "若你近期未遭暈眩,增加#%暈眩門檻",
    "#最大元素灌注數量",
    "增加#%對完全破甲敵人造成的傷害",
}
_DAMAGE = {"dps", "pdps", "edps"}
_PANEL = {
    "dps": "總DPS",
    "pdps": "物理DPS",
    "edps": "元素DPS",
    "crit": "武器暴擊率",
    "aps": "每秒攻擊次數",
    "res": "元素總抗",
}


def explicit_resistances(index):
    return {
        "x" + index[t]["stat"].split("_")[-1]
        for t in ELEMENTAL_RESISTS
        if index.get(t, {}).get("stat")
    }


def _panel(key, n):
    label = _PANEL[key]
    unit = "%" if key in ("crit", "res") else ""
    return Roll(key, label, n, unit, label + "#" + unit, f"{label}{n}{unit}")


def panel_rolls(rolls, group, category, metrics):
    """Use measured damage, never infer character damage or hypothetical quality."""
    if group == "weapon" and category not in ("Wand", "Staff", "Sceptre"):
        total = metrics.get("dps", 0)
        phys, ele = metrics.get("pdps", 0), metrics.get("edps", 0)
        require(phys + ele <= total + 0.001 and total <= 50000)
        if total:
            rolls[:] = [r for r in rolls if r.key != "dps"]
            rolls.append(_panel("dps", total))
            for key, n in (("pdps", phys), ("edps", ele)):
                # Preserve the dominant damage type. A physically pure weapon
                # needs a physical minimum, not two identical DPS minima.
                if n and n >= 0.67 * total:
                    if n == total:
                        rolls.pop()
                    rolls.append(_panel(key, n))
            for key in ("crit", "aps"):
                if key in metrics:
                    require(metrics[key] <= 100)
                    rolls.append(_panel(key, metrics[key]))
    if group in ("accessory", "armour"):
        elemental = [
            r for r in rolls if not r.source and r.template in ELEMENTAL_RESISTS
        ]
        if len(elemental) >= 2:
            # Count only independently verified, distinct explicit rolls.
            # A rune or a resistance from a comparison panel cannot inflate it.
            rolls[:] = [
                r for r in rolls if r.source or r.template not in ELEMENTAL_RESISTS
            ]
            rolls.append(_panel("res", sum(r.value for r in elemental)))


_ATTACK = {
    "arrow",
    "surpassing",
    "flat",
    "attack_speed",
    "attack",
    "aps",
    "dps",
    "pdps",
    "projectile",
}
_SPELL = {"cast", "spell", "spell_crit"}
_OFFENSE = (
    _ATTACK
    | _SPELL
    | {"level", "damage", "critical", "crit", "extra", "penetration", "mechanic"}
)
_DEFENSIVE = {
    "guard",
    "defence",
    "conversion",
    "life",
    "res",
    "chaos",
    "resist",
    "all_res",
}
_SUPPORT = {"ally", "minion", "presence"}
_SCHOOL = ("火焰", "冰冷", "閃電", "混沌", "物理")
_SPECIAL = (
    "圖騰",
    "陷阱",
    "戰吼",
    "幽影",
    "召喚",
    "植物",
    "碎片",
    "捷光環",
    "盛怒",
    "招架",
    "危險",
)


def compatible(slot, rarity, roles, lines):
    """Require a shared use. Multiple unrelated high rolls cannot raise one another."""
    tags = set(roles)
    if not roles or tags & {"unknown", "incidental"}:
        return False
    if rarity == "unique":
        # The exact named base and version already establish the use case.
        return True
    if len(roles) < 2:
        return False
    if tags & _SUPPORT:
        return not tags - (
            _SUPPORT
            | {"spirit", "level", "life", "res", "resist", "all_res", "chaos", "mana"}
        )
    if slot == "權杖":
        return {"level", "spirit"} <= tags
    if tags & _ATTACK and tags & _SPELL:
        return False
    if slot in ("長杖", "法杖") and not (
        tags & (_SPELL | {"level", "damage", "critical", "extra", "penetration"})
        or {"mana", "regen"} <= tags
    ):
        return False
    if "ailment" in tags:
        sources = [line for line, role in zip(lines, roles) if role in _OFFENSE]
        if not sources:
            return False
        for effect, element in (
            ("感電", "閃電"),
            ("冰緩", "冰冷"),
            ("冰凍", "冰冷"),
            ("點燃", "火焰"),
            ("流血", "物理"),
        ):
            if any(effect in s for s in lines) and not any(
                element in s for s in sources
            ):
                return False
    if tags & {"flask"} and roles.count("flask") < 2:
        return False
    if "regen" in tags and not tags & (_SPELL | {"level", "mana"}):
        return False
    if "mana" in tags and not tags & (
        _SPELL
        | {"level", "regen", "life", "guard", "defence", "res", "all_res", "spirit"}
    ):
        return False
    if tags <= {"defence", "guard", "rarity", "attributes", "sustain"}:
        return False
    if tags <= {"attributes", "resist", "mana", "sustain"}:
        return False
    if slot == "珠寶":
        mechanics = {token for line in lines for token in _SPECIAL if token in line}
        if (
            len(mechanics) > 1
            or mechanics
            and tags & (_ATTACK | _SPELL)
            and not any(
                all(m in line for m in mechanics)
                for line, role in zip(lines, roles)
                if role in _ATTACK | _SPELL
            )
        ):
            return False
        if tags & _OFFENSE and tags & (_DEFENSIVE | {"flask", "regen", "mana"}):
            return False
        if tags & {"mark", "ailment"} and not tags & _OFFENSE:
            return False
        if "mark" in tags and len(tags & _OFFENSE) < 2:
            return False
        elements = {e for t in lines for e in _SCHOOL if e in t}
        if len(elements) > 1:
            return False

    return True


def _required(item, ranks):
    """Keep the same protected rolls even on a comparison-only search."""
    mandatory = protected(item)
    if item.unique:
        return {i for i in mandatory if RANGE.search(item.rolls[i - 1].line)}
    if any(rank.role in ("dps", "pdps") for rank in ranks.values()):
        mandatory.update(
            i for i, rank in ranks.items() if rank.role in ("dps", "pdps", "crit")
        )
    if item.group == "armour":
        mandatory.update(
            i
            for i, r in enumerate(item.rolls, 1)
            if ranks[i].role == "life" and r.template == "#最大生命"
        )
    return mandatory


def candidates(item, table, impact=None):
    """Constrain eligible groups first, then maximize weight within a single use."""
    by_id = dict(enumerate(item.rolls, 1))
    ranks = {i: table.rank(item, r) for i, r in by_id.items()}

    def role(i):
        return ranks[i].role

    def score(i):
        return ranks[i].score

    def priority(i):
        return score(i) + (impact.bonus(by_id[i].key) if impact else 0)

    def synergy(group):
        return impact.synergy({by_id[i].key for i in group}) if impact else 0

    def weight(group):
        return sum(map(priority, group)) + synergy(group)

    mandatory = _required(item, ranks)
    if len(mandatory) > 4 or any(not score(i) for i in mandatory):
        return (), None, None
    order = sorted(
        (i for i in ranks if i in mandatory or score(i) >= 50),
        key=lambda i: (-priority(i), by_id[i].key),
    )
    fixed = tuple(i for i in order if i in mandatory)
    rest = tuple(i for i in order if i not in mandatory)[:10]

    def valid(group):
        if not group:
            return False
        if len("  ".join(by_id[i].condition(by_id[i].value) for i in group)) > 80:
            return False
        if item.unique:
            return True
        if len(group) == 1:
            i = group[0]
            if item.jewel_reference:
                return score(i) >= 60
            return role(i) in ("speed", "spirit", "level", "res", "arrow", "surpassing")
        if max(score(i) for i in group) < 70:
            return False
        if any(score(i) < 55 for i in group):
            return False
        return compatible(
            item.slot,
            item.rarity,
            [role(i) for i in group],
            [by_id[i].template for i in group],
        )

    def choose(n, pool):
        viable = (fixed + more for more in combinations(pool, n - len(fixed)))
        return max(
            (g for g in viable if valid(g)),
            key=weight,
            default=(),
        )

    # Start with the original compatibility and mandatory-stat limits.
    full = ()
    for width in range(
        min(max(3, len(fixed)), len(fixed) + len(rest)), max(len(fixed), 1) - 1, -1
    ):
        full = choose(width, rest)
        if full:
            break
    if not full:
        return (), None, None
    extensions = [
        full + (i,)
        for i in rest
        if len(full) < 4 and i not in full and valid(full + (i,))
    ]
    # A protected fourth stat must take part in the initial search. Treating
    # it as an optional refinement lets a larger sample without it win.
    if impact and len(full) == 3:
        # When a complete combo displaces a strong independent stat, keep
        # both if the four conditions still describe the same buyer.
        combo = synergy(full)
        critical = [
            g
            for g in extensions
            if impact.floor(by_id[g[-1]].key)
            or synergy(g) > combo
            or (
                combo
                and priority(g[-1]) >= 70
                and priority(g[-1]) > min(map(priority, full))
            )
        ]
        if critical:
            full = max(critical, key=weight)
            extensions = []
    more = next((g for g in extensions if score(g[-1]) >= 70), None)
    subset = None
    if len(full) > max(2, len(fixed)):
        subset = choose(len(full) - 1, tuple(i for i in full if i not in fixed)) or None
    return full, more, subset


def tighten(item, strict, relaxed):
    """Bisect a large jump in hits without dropping or inventing a modifier."""
    original = {f["key"]: f["min"] for f in strict["filters"]}
    mins = {f["key"]: f["min"] for f in relaxed["filters"]}
    if original.keys() != mins.keys():
        return None
    by_key = {r.key: r for r in item.rolls}
    middle = {}
    for key, lo in mins.items():
        hi = original[key]
        require(0 < lo <= hi <= by_key[key].value)
        n = (lo + hi) / 2
        middle[key] = (
            round(n, 3)
            if key in WEAPON_METRICS or key in CHARGE_RATES
            else math.floor(n + 0.5)
        )
    if middle == original or middle == mins:
        return None
    detail = _conditions([(by_key[k], n) for k, n in middle.items()])
    if len(detail) > (
        SOURCE_DETAIL_LIMIT if any(by_key[k].source for k in middle) else 80
    ):
        return None
    return dict(
        change="收緊數值",
        role="tighten",
        detail=detail,
        filters=[dict(key=k, min=n) for k, n in middle.items()],
    )


def _minimum(r, stage):
    if (
        not stage
        or r.level
        or r.source == "rune"
        or r.key in ("crit", "aps")
        or r.template == "增加#%移動速度"
    ):
        return r.value
    if stage == 3:
        # Final comparison only, after the full combination failed.
        # Leave room for a neighbouring life/defence tier on the same base.
        factor = 0.80 if r.template == "#最大生命" or r.key in _DEFENCE else 0.85
    elif r.key in _DAMAGE | _DEFENCE:
        factor = (1, 0.90, 0.85)[stage]
    else:
        factor = (1, 0.95, 0.90)[stage]
    if r.key in WEAPON_METRICS or r.key in CHARGE_RATES:
        return max(0.001, round(r.value * factor, 3))
    if r.value < 7:
        return r.value
    return max(1, min(r.value - 1, math.floor(r.value * factor + 0.5)))


# Source-qualified stats are independent constraints. A fractured damage
# prefix and a crafted level must not consume the weapon panel's own budget.
_SHORT = {
    "dps": "總DPS",
    "pdps": "物DPS",
    "edps": "元DPS",
    "crit": "暴擊",
    "aps": "攻速",
}


def _conditions(rolls):
    if not any(r.source for r, _ in rolls):
        return "  ".join(r.condition(n) for r, n in rolls)
    return "  ".join(
        f"{_SHORT[r.key]}≥{n}{r.unit}" if r.key in _SHORT else r.condition(n)
        for r, n in rolls
    )


def _source_groups(item, table, full, impact=None):
    by_id = dict(enumerate(item.rolls, 1))
    ranks = {i: table.rank(item, r) for i, r in by_id.items() if r.source}
    if any(not rank.score and rank.role != "incidental" for rank in ranks.values()):
        return (), ()
    required = [i for i, rank in ranks.items() if rank.score]
    if not required or len(required) > MAX_SOURCES:
        return (), ()
    # Keep the same ordinary comparison on the same measured panel. A rune
    # with the same role as a prefix must not spend a second ordinary slot.
    indexes = [i for i in by_id if i not in ranks]
    base = replace(item, rolls=tuple(by_id[i] for i in indexes))
    core, _, subset = candidates(base, table, impact)
    if not core and not full:
        return (), ()
    ordinary = [indexes[i - 1] for i in core] or [i for i in full if i not in ranks]
    # A tagged roll can create a protected pair with an ordinary roll.
    # Never lose that partner when using the independent ordinary group.
    mandatory = protected(item)
    ordinary.extend(
        i
        for i in indexes
        if i in mandatory and i not in ordinary and table.rank(item, by_id[i]).score
    )
    if len(ordinary) > 4:
        return (), ()
    if len(ordinary) < 4 and any(by_id[i].key in _DAMAGE for i in ordinary):
        ordinary.extend(
            i for i, r in by_id.items() if r.key == "aps" and i not in ordinary
        )
    required.sort(key=lambda i: (-ranks[i].score, by_id[i].key))
    strict = tuple(ordinary + required)
    # The original buyer group, protected pairs and high-impact mechanics
    # survive even the comparison-only stage. Never relax to a bare panel.
    keep = set(full) | mandatory
    keep.update(i for i in required if ranks[i].base >= 95)
    if not keep.intersection(required):
        keep.add(required[0])
    broad = tuple(ordinary + [i for i in required if i in keep])
    if strict == broad and subset and not item.unique:
        # All special effects are required. Use the already checked ordinary
        # subset, retaining any partner protected by a source-qualified roll.
        retained = {indexes[i - 1] for i in subset} | mandatory
        broad = tuple(i for i in strict if i in retained or i in required)
    return strict, broad


def _source_plan(item, table, full, step, impact=None):
    strict, broad = _source_groups(item, table, full, impact)
    if not strict:
        return []
    first = step(strict, 0, "原值")
    if len(first["detail"]) > SOURCE_DETAIL_LIMIT:
        return []
    if len(strict) == 1 and not item.unique:
        return [dict(first, role="reference", change="單詞參考")]
    steps = [first]
    for stage in (1, 2):
        if stage == 2 and strict != broad:
            lost = [item.rolls[i - 1].label for i in strict if i not in broad]
            change = "不限" + "、".join(lost)
            if len(change) > 24:
                change = f"放寬 {len(lost)} 項，僅供比較"
            drops_ordinary = any(
                not item.rolls[i - 1].source for i in strict if i not in broad
            )
            candidate = step(broad, 3 if drops_ordinary else 1, change)
            if drops_ordinary:
                candidate["role"] = "reference"
        else:
            candidate = step(strict, stage, "微調" if stage == 1 else "放寬數值")
        if (
            candidate["filters"] != steps[-1]["filters"]
            and len(candidate["detail"]) <= SOURCE_DETAIL_LIMIT
        ):
            steps.append(candidate)
    return steps


def _single_comparison(roll, basis, label):
    return [
        dict(
            role="reference",
            basis=basis,
            change=label,
            detail=roll.condition(roll.value),
            filters=[dict(key=roll.key, min=roll.value)],
        )
    ]


def _reference_plan(item, table, full, step, impact):
    """Related asks when the strict buyer rules cannot support an estimate."""
    if item.unique:
        return []
    rolls = dict(enumerate(item.rolls, 1))
    ranks = {i: table.rank(item, r) for i, r in rolls.items()}
    required = _required(item, ranks)
    sources = {i for i, r in rolls.items() if r.source}
    if any(not ranks[i].score for i in sources | required):
        return []
    if len(sources) > MAX_SOURCES or len(required - sources) > 4:
        return []
    # Never discard a known domain to produce a simpler comparison.
    required.update(sources)
    advanced = item.advanced and 1 <= item.ilvl <= 100

    def priority(i):
        return ranks[i].score + (impact.bonus(rolls[i].key) if impact else 0)

    order = sorted(ranks, key=lambda i: (-priority(i), rolls[i].key))
    main = [i for i in order if i in required or i in full]
    if sources and set(main) <= sources:
        ordinary = [i for i in order if i not in sources and ranks[i].score >= 50]
        if not ordinary:
            return []
        main.insert(0, ordinary[0])
    if not main:
        # A plain single stat must either meet the existing high bar, or
        # match a roll in the pinned pool after excluding base properties.
        # A pair of measured defence totals is also independently useful.
        paired = sum(r.key in _DEFENCE for r in rolls.values()) >= 2
        for i in order:
            if ranks[i].score < 50:
                continue
            if (
                advanced
                or item.group != "jewel"
                and ranks[i].score >= 70
                or item.visible_reference
                and (
                    paired and rolls[i].key in _DEFENCE or table.in_pool(item, rolls[i])
                )
            ):
                main = [i]
                break
    if not main and item.visible_reference and not sources and not required:
        # Only after exhausting the existing comparisons. A measured total
        # is a property, while each actual affix needs its own slot and range.
        for i in order:
            r, rank = rolls[i], ranks[i]
            if r.key in _DEFENCE and rank.score >= 50:
                return _single_comparison(r, "panel", "面板參考")
            if rank.score > 0 and table.in_pool(item, r):
                return _single_comparison(r, "pool", "單詞參考")
        for i in order:
            r = rolls[i]
            if (
                ranks[i].role == "incidental"
                and r.template in _SECONDARY
                and table.in_pool(item, r)
            ):
                return _single_comparison(r, "secondary", "次要詞參考")
        if (
            not rolls
            and item.overlap
            and all(table.in_pool(item, r) for r in item.overlap)
        ):
            floor = item.overlap[0]
            if table.rank(item, floor).score > 0:
                return _single_comparison(floor, "overlap", "同型詞參考")
    if not main:
        # No positive, approved modifier. Only a verified advanced copy
        # can supply an item-level floor. Never ask for a bare base.
        if not advanced:
            return []
        return [
            dict(
                role="reference",
                change="物等參考",
                detail=f"物等≥{item.ilvl}",
                filters=[dict(key="ilvl", min=item.ilvl)],
            )
        ]

    core = list(main)
    if len(main) == 1:
        key = main[0]
        anchor = ranks[key].role
        for i in order:
            if i in main or not ranks[i].score:
                continue
            role = ranks[i].role
            # Compare like panels together. An auxiliary attribute can
            # refine a sceptre, but never qualify it for a numeric estimate.
            if anchor == role == "defence":
                main.append(i)
                core.append(i)
            elif advanced and (
                item.slot == "權杖"
                and anchor == "spirit"
                and role in ("mana", "attributes", "regen")
                or item.slot == "腰帶"
                and {anchor, role} <= {"flask", "resist", "mana", "all_res"}
                or item.group != "jewel"
                and anchor == "mana"
                and role in ("attributes", "resist", "regen")
                or anchor == "defence"
                and role == "attributes"
                and ranks[i].tier in (1, 2)
            ):
                main.append(i)
                break
    if len(set(main) - sources) > 4:
        return []
    panel = all(rolls[i].key in _DEFENCE for i in main)
    label = "面板參考" if panel else ("單詞參考" if len(main) == 1 else "條件參考")
    steps = []
    for group, stage, change in (
        (main, 0, label),
        (main, 1, "微調數值"),
        (core, 2, "保留主詞" if core != main else "放寬數值"),
    ):
        candidate = dict(step(group, stage, change), role="reference")
        if len(candidate["detail"]) > (SOURCE_DETAIL_LIMIT if sources else 80):
            return []
        if not steps or steps[-1]["filters"] != candidate["filters"]:
            steps.append(candidate)
    return steps


def _steps(item, table, impact):
    full, more, subset = candidates(item, table, impact)

    def step(group, stage, label):
        rolls = []
        for i in group:
            r = item.rolls[i - 1]
            value = _minimum(r, stage)
            if item.group == "flask":
                # Charge regeneration is discrete. A nominal 5% relaxation
                # between adjacent rolls just repeats the first search.
                if r.key in CHARGE_RATES:
                    value = round(r.value - 0.05, 2) if stage else r.value
                value = max(value, FLASK_AFFIXES[r.template].minimum)
                if isinstance(value, float) and value.is_integer():
                    value = int(value)
            rolls.append((r, value))
        return dict(
            detail=_conditions(rolls),
            change=label,
            filters=[dict(key=r.key, min=n) for r, n in rolls],
        )

    if item.group == "flask" and not item.rolls:
        # Even an advanced copy with an ilvl is not a flask roll.
        return []

    if any(r.source and table.rank(item, r).role != "incidental" for r in item.rolls):
        if item.unique and not any(
            not r.source and RANGE.search(r.line) and table.rank(item, r).score
            for r in item.rolls
        ):
            return []
        steps = _source_plan(item, table, full, step, impact)
        if steps or full:
            return steps
        return _reference_plan(item, table, full, step, impact)

    if not full or (not item.unique and len(full) == 1):
        return _reference_plan(item, table, full, step, impact)
    first = step(full, 0, "原值")
    if more:
        first["narrow"] = dict(step(more, 0, "加條件"), role="narrow")
    steps = [first]
    # With two conditions, keep the previous widest numeric match in
    # round two and reserve the final slot for the stronger condition.
    # The service authorizes that last slot only after no usable asks.
    if len(full) == 2 and not item.unique:
        required = _required(
            item, {i: table.rank(item, r) for i, r in enumerate(item.rolls, 1)}
        )
        if required <= {full[0]}:
            relaxed = step(full, 2, "放寬數值")
            if first["filters"] != relaxed["filters"]:
                steps.append(relaxed)
            steps.append(dict(step(full[:1], 2, "保留主詞"), role="reference"))
            return steps
    for stage in (1, 2):
        if stage == 2 and subset:
            lost = [item.rolls[i - 1].label for i in full if i not in subset]
            candidate = step(subset, 1, "不限" + "、".join(lost)[:20])
        else:
            candidate = step(full, stage, "微調" if stage == 1 else "放寬數值")
        if steps[-1]["filters"] != candidate["filters"]:
            steps.append(candidate)
    return steps


def buyer_plan(item, table, impact=None):
    steps = _steps(item, table, impact)
    if not impact or len(steps) < 2:
        return steps
    # Keep first-round anchors inside their verified tier. Do not spend a
    # request on an identical search when all values are already at its floor.
    rolls = {r.key: r for r in item.rolls}
    out = [steps[0]]
    for step in steps[1:]:
        pairs = [
            (rolls[f["key"]], max(f["min"], impact.floor(f["key"])))
            for f in step["filters"]
        ]
        filters = [dict(key=r.key, min=n) for r, n in pairs]
        if filters == out[-1]["filters"]:
            continue
        if filters != step["filters"]:
            step = dict(step, filters=filters, detail=_conditions(pairs))
            if len(filters) == len(steps[0]["filters"]):
                step["change"] = "保留關鍵階級"
        out.append(step)
    # If the tier lock would block an otherwise useful numeric fallback,
    # allow it only as a last comparison after no accepted offers.
    last = steps[-1]
    if (
        len(out) < 3
        and last["filters"] != out[-1]["filters"]
        and len(last["filters"]) == len(steps[0]["filters"])
    ):
        out.append(dict(last, role="reference", change="跨階參考"))
    return out
