"""Deterministic comparison plans from local item data and a slot-specific weight table."""

from dataclasses import replace
from itertools import combinations
import math

from appraisal import (
    MAX_SOURCES,
    SOURCE_DETAIL_LIMIT,
    Roll,
    WEAPON_METRICS,
    protected,
    require,
)
from weights import RANGE


_RESISTS = {"#%火焰抗性", "#%冰冷抗性", "#%閃電抗性"}
_DEFENCE = {"ar", "es", "ev"}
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
        for t in _RESISTS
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
        elemental = [r for r in rolls if not r.source and r.template in _RESISTS]
        if len(elemental) >= 2:
            # Count only independently verified, distinct explicit rolls.
            # A rune or a resistance from a comparison panel cannot inflate it.
            rolls[:] = [r for r in rolls if r.source or r.template not in _RESISTS]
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


def candidates(item, table):
    """Constrain eligible groups first, then maximize weight within a single use."""
    by_id = dict(enumerate(item.rolls, 1))
    ranks = {i: table.rank(item, r) for i, r in by_id.items()}

    def role(i):
        return ranks[i].role

    def score(i):
        return ranks[i].score

    mandatory = protected(item)
    if item.unique:
        mandatory = {i for i in mandatory if RANGE.search(by_id[i].line)}
    else:
        if any(role(i) in ("dps", "pdps") for i in ranks):
            mandatory.update(i for i in ranks if role(i) in ("dps", "pdps", "crit"))
        if item.group == "armour":
            mandatory.update(
                i
                for i in ranks
                if role(i) == "life" and by_id[i].template == "#最大生命"
            )
    if len(mandatory) > 4 or any(not score(i) for i in mandatory):
        return (), None, None
    order = sorted(
        (i for i in ranks if i in mandatory or score(i) >= 50),
        key=lambda i: (-score(i), by_id[i].key),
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
            key=lambda g: sum(map(score, g)),
            default=(),
        )

    # A fourth constraint refines a saturated search only. It cannot change
    # the core of the first search or introduce another buyer profile.
    full = ()
    for width in range(
        min(max(3, len(fixed)), len(fixed) + len(rest)), max(len(fixed), 1) - 1, -1
    ):
        full = choose(width, rest)
        if full:
            break
    if not full:
        return (), None, None
    more = next(
        (
            full + (i,)
            for i in rest
            if len(full) < 4 and i not in full and score(i) >= 70 and valid(full + (i,))
        ),
        None,
    )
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
        middle[key] = round(n, 3) if key in WEAPON_METRICS else math.floor(n + 0.5)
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
    if r.key in _DAMAGE | _DEFENCE:
        factor = (1, 0.90, 0.85)[stage]
    else:
        factor = (1, 0.95, 0.90)[stage]
    if r.key in WEAPON_METRICS:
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


def _source_groups(item, table, full):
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
    core, _, _ = candidates(base, table)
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
    return strict, broad


def _source_plan(item, table, full, step):
    strict, broad = _source_groups(item, table, full)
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
            candidate = step(broad, 1, change)
        else:
            candidate = step(strict, stage, "微調" if stage == 1 else "放寬數值")
        if (
            candidate["filters"] != steps[-1]["filters"]
            and len(candidate["detail"]) <= SOURCE_DETAIL_LIMIT
        ):
            steps.append(candidate)
    return steps


def buyer_plan(item, table):
    full, more, subset = candidates(item, table)

    def step(group, stage, label):
        rolls = [(item.rolls[i - 1], _minimum(item.rolls[i - 1], stage)) for i in group]
        return dict(
            detail=_conditions(rolls),
            change=label,
            filters=[dict(key=r.key, min=n) for r, n in rolls],
        )

    if any(r.source and table.rank(item, r).role != "incidental" for r in item.rolls):
        if item.unique and not any(
            not r.source and RANGE.search(r.line) and table.rank(item, r).score
            for r in item.rolls
        ):
            return []
        return _source_plan(item, table, full, step)

    if not full:
        return []
    first = step(full, 0, "原值")
    if not item.unique and len(full) == 1:
        # A single stat can be useful for comparison, not stash valuation.
        return [dict(first, role="reference", change="單詞參考")]
    if more:
        first["narrow"] = dict(step(more, 0, "加條件"), role="narrow")
    steps = [first]
    for stage in (1, 2):
        if stage == 2 and subset:
            lost = [item.rolls[i - 1].label for i in full if i not in subset]
            candidate = step(subset, 1, "不限" + "、".join(lost)[:20])
        else:
            candidate = step(full, stage, "微調" if stage == 1 else "放寬數值")
        if steps[-1]["filters"] != candidate["filters"]:
            steps.append(candidate)
    return steps
