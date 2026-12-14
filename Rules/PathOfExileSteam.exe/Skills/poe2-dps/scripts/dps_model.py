"""One selected bow skill part, under explicitly supplied combat conditions."""

from decimal import Decimal as D
import re

from dps_items import Modifiers, clean, modifiers, props
from dps_rules import ARMAMENT, ELEMENTS, PARTS, RAPID, SUPPORTS, TEMPORARY, TYPES
from poe2_evidence import fields, number, require


def scalar(value, lo, hi):
    require(type(value) in (int, float), "DPS_INVALID_SCENARIO")
    amount = D(str(value))
    require(amount.is_finite() and lo <= amount <= hi, "DPS_INVALID_SCENARIO")
    return amount


def validate(selection, scenario):
    fields(selection, ["name", "part", "weaponSet"], ["index"])
    key = (selection["name"], selection["part"])
    require(key in PARTS, "DPS_UNSUPPORTED_SKILL_PART")
    require(
        selection["weaponSet"] in ("set1", "set2", "set3"), "DPS_INVALID_WEAPON_SET"
    )
    if "index" in selection:
        require(number(selection["index"], 0, 255), "DPS_INVALID_SKILL_INDEX")
    fields(
        scenario,
        [
            "metric",
            "distanceMetres",
            "hitChance",
            "activeBuffs",
            "temporaryBuffs",
            "enemyAilments",
            "enemyMitigation",
        ],
        ["eventsPerSecond", "killRate"],
    )
    require(scenario["metric"] == "direct-hit-dps", "DPS_INVALID_SCENARIO")
    scalar(scenario["distanceMetres"], 0, 1000)
    scalar(scenario["hitChance"], 0, 1)
    for k, allowed in (
        ("activeBuffs", {"Herald of Ice"}),
        ("temporaryBuffs", set(TEMPORARY)),
        ("enemyAilments", {"Chill", "Freeze", "Shock", "Ignite", "Electrocute"}),
    ):
        values = scenario[k]
        require(
            isinstance(values, list)
            and len(values) == len(set(values))
            and set(values) <= allowed,
            "DPS_INVALID_SCENARIO",
        )
    require(
        len(set(scenario["temporaryBuffs"]) & {"Ice Bite I", "Ice Bite II"}) <= 1,
        "DPS_INVALID_SCENARIO",
    )
    if "eventsPerSecond" in scenario:
        require(PARTS[key][3] is None, "DPS_RATE_ALREADY_DERIVED")
        scalar(scenario["eventsPerSecond"], 0, 1000)
    if "killRate" in scenario:
        scalar(scenario["killRate"], 0, 1000)
    if key[0] == "Herald of Ice":
        require(
            key[0] in scenario["activeBuffs"] and scenario["hitChance"] == 1,
            "DPS_HERALD_SCENARIO",
        )
        if "killRate" in scenario and "eventsPerSecond" in scenario:
            require(
                scenario["eventsPerSecond"] <= scenario["killRate"],
                "DPS_HERALD_SCENARIO",
            )
    enemy = scenario["enemyMitigation"]
    if enemy != "excluded":
        fields(enemy, ["physicalReductionPercent", "resistancePercent"])
        scalar(enemy["physicalReductionPercent"], 0, 100)
        fields(enemy["resistancePercent"], [*ELEMENTS, "Chaos"])
        for value in enemy["resistancePercent"].values():
            scalar(value, -200, 100)


def passives(state, weapon_set, tree, mods, issues):
    data = state.get("passives")
    if not isinstance(data, dict) or not all(
        k in data for k in ("hashes", "specialisations", "skill_overrides")
    ):
        issues.append("PASSIVE_EVIDENCE_REQUIRED")
        return None
    sets, overrides = data["specialisations"], data["skill_overrides"]
    require(
        isinstance(sets, dict)
        and set(sets) <= {"set1", "set2", "set3"}
        and isinstance(overrides, dict),
        "DPS_INVALID_PASSIVES",
    )
    for group in [data["hashes"], *sets.values()]:
        require(
            isinstance(group, list)
            and len(group) <= 512
            and all(number(i, 0) for i in group)
            and len(group) == len(set(group)),
            "DPS_INVALID_PASSIVES",
        )
    ids = sorted(set(data["hashes"]) | set(sets.get(weapon_set, [])))
    if "jewels" not in state or state["jewels"] is None:
        issues.append("JEWEL_EVIDENCE_REQUIRED")
    elif state["jewels"] != [] or data.get("jewel_data"):
        issues.append("UNSUPPORTED_JEWEL_EFFECTS")
    for i, stat in enumerate(data.get("quest_stats", [])):
        text = clean(stat)
        if not re.fullmatch(r"\d+ Broken Boss Faces", text):
            mods.apply(text, f"quest_stats[{i}]")
    if ids and tree is None:
        issues.append("PASSIVE_TREE_REQUIRED")
        return {"selectedIds": len(ids), "matched": None, "unresolved": None}
    missing, applied = [], []
    for n in ids:
        key = str(n)
        base = tree.get(key)
        node = overrides.get(key, base)
        if not base or not node or not isinstance(node.get("stats"), list):
            missing.append(n)
            continue
        if key in overrides:
            applied.append(n)
        elif base.get("isMultipleChoiceVariant"):
            missing.append(n)
            continue
        for i, stat in enumerate(node["stats"]):
            mods.apply(clean(stat), f"passives.{n}.stats[{i}]")
    if missing:
        issues.append("UNRESOLVED_PASSIVE_IDS")
    return {
        "selectedIds": len(ids),
        "matched": len(ids) - len(missing),
        "overrides": applied,
        "unresolved": missing,
    }


def select_gem(skills, selection, issues):
    if skills.get("coverage") != "returned":
        issues.append("SKILLS_UNKNOWN")
        return
    candidates = [
        g
        for i, g in enumerate(skills["items"])
        if g["typeLine"] == selection["name"] and selection.get("index", i) == i
    ]
    if len(candidates) != 1:
        issues.append("SKILL_AMBIGUOUS" if candidates else "SKILL_NOT_FOUND")
        return
    gem = candidates[0]
    if gem.get("support") is not False or not any(
        p.get("skillName") == selection["part"]
        for tab in gem.get("gemTabs", [])
        for p in tab.get("pages", [])
    ):
        issues.append("SKILL_PART_NOT_VERIFIED")
        return
    return gem


def support_links(gem, replacement, issues):
    children, sockets = gem.get("socketedItems"), gem.get("sockets")
    if not isinstance(children, list) or not isinstance(sockets, list) or not sockets:
        require(replacement is None, "DPS_REPLACEMENT_LINKS_UNKNOWN")
        issues.append("SUPPORT_EVIDENCE_REQUIRED")
        return {}
    require(
        len(sockets) <= 16 and all(s.get("type") == "gem" for s in sockets),
        "DPS_INVALID_SOCKETS",
    )
    links = {}
    for child in children:
        index = child.get("socket")
        if child.get("support") is not True or not isinstance(
            child.get("typeLine"), str
        ):
            require(replacement is None, "DPS_REPLACEMENT_LINKS_UNKNOWN")
            issues.append("SUPPORT_EVIDENCE_REQUIRED")
            return {}
        require(
            number(index, 0, len(sockets) - 1) and index not in links,
            "DPS_INVALID_SOCKETS",
        )
        links[index] = child["typeLine"]
    if replacement is not None:
        fields(replacement, ["socket", "name"])
        index, name = replacement["socket"], replacement["name"]
        require(number(index, 0, len(sockets) - 1), "DPS_NO_SUCH_SOCKET")
        require(name in SUPPORTS, "DPS_UNSUPPORTED_REPLACEMENT")
        links[index] = name
    families = [re.sub(r" I{1,3}$", "", s) for s in links.values()]
    require(len(families) == len(set(families)), "DPS_DUPLICATE_SUPPORT")
    if set(links.values()) - SUPPORTS:
        issues.append("UNSUPPORTED_SUPPORT")
    return dict(sorted(links.items()))


def verify_gem(gem, name, part, mods, issues):
    """Check the unmodified gem against the pinned level curve before applying gear."""
    values = props(gem)
    base = values.get("Level", "")
    if not re.fullmatch(r"\d{1,2}", base) or not 1 <= int(base) <= 40:
        issues.append("SKILL_LEVEL_REQUIRED")
        return None, None
    base_level = int(base)
    tags = ["Attack", "all"]
    tags += ["Herald"] if name == "Herald of Ice" else ["Projectile", "Bow"]
    if name != "Bow Shot":
        tags.append("Cold")
    level = base_level + sum(mods.inc["level:" + tag] for tag in tags)
    if level > 40:
        issues.append("UNSUPPORTED_SKILL_LEVEL")
    primary = {"Herald of Ice": "Explosion", "Bow Shot": "Bow Shot"}.get(name, "Arrow")
    base_curve = PARTS[name, primary][0]
    expected_speed = {"Ice Shot": "90% of base", "Snipe": "45% of base"}.get(name)
    if values.get("Attack Damage") != f"{base_curve[base_level - 1]}%" or (
        expected_speed and values.get("Attack Speed") != expected_speed
    ):
        issues.append("SKILL_RULE_MISMATCH")
    if name == "Snipe" and part != "Arrow":
        page = next(
            p for tab in gem["gemTabs"] for p in tab["pages"] if p["skillName"] == part
        )
        if (
            props(page).get("Attack Damage")
            != f"{PARTS[name, part][0][base_level - 1]}%"
        ):
            issues.append("SKILL_RULE_MISMATCH")
    return base_level, level


def mitigation(scenario, penetration):
    factors = dict.fromkeys(TYPES, D(1))
    enemy = scenario["enemyMitigation"]
    if enemy != "excluded":
        factors["Physical"] -= D(str(enemy["physicalReductionPercent"])) / 100
        for t, value in enemy["resistancePercent"].items():
            resist = D(str(value))
            if t in ELEMENTS and resist > 0:
                resist = max(0, resist - penetration)
            factors[t] -= D(resist) / 100
    return factors


def hit_model(bow, name, part, level, supports, mods):
    scenario, inc = mods.scenario, mods.inc
    levels, convert, area, rate = PARTS[name, part]
    projectile = name != "Herald of Ice"
    raw = {t: bow["meanDamage"][t] + mods.added[t] for t in TYPES}
    hit = raw.copy()
    converted = raw["Physical"] * convert / 100
    hit["Cold"] += converted
    hit["Physical"] -= converted
    for buff in scenario["temporaryBuffs"]:
        t, gain = TEMPORARY[buff]
        hit[t] += sum(raw.values()) * gain / 100

    common = D(levels[level - 1]) / 100
    if projectile and inc["pointBlank"]:
        distance = D(str(scenario["distanceMetres"]))
        ramp = min(1, max(0, (7 - distance) / D("3.5")))
        common *= 1 + D(inc["pointBlank"]) / 100 * ramp
    if area and "Concentrated Area" in supports:
        common *= D("1.30")
    ele_more = D("1.25") if "Elemental Focus" in supports else D(1)
    ele_more *= 1 + D(sum(ARMAMENT.get(s, 0) for s in supports)) / 100
    increased = inc["damage"] + projectile * inc["projectile"] + area * inc["area"]
    resist = mitigation(scenario, inc["penetration"])
    normal = {}
    for t, value in hit.items():
        pct = increased + inc[t] + (inc["elemental"] if t in ELEMENTS else 0)
        more = common * (ele_more if t in ELEMENTS else 1)
        normal[t] = value * (100 + pct) / 100 * more * resist[t]
    crit = min(D(100), bow["criticalChancePercent"] * (100 + inc["crit"]) / 100)
    crit_effect = 1 + crit / 100 * (100 + inc["critBonus"]) / 100
    expected = sum(normal.values()) * crit_effect
    if rate is not None:
        speed = inc["speed"] + sum(RAPID.get(s, 0) for s in supports)
        frequency = bow["attacksPerSecond"] * rate * (100 + speed) / 10000
    elif "eventsPerSecond" in scenario:
        frequency = D(str(scenario["eventsPerSecond"]))
    else:
        frequency = None
    return {
        "rawMean": raw,
        "afterConversionAndGains": hit,
        "nonCriticalHit": normal,
        "damageEffectivenessPercent": levels[level - 1],
        "physicalToColdPercent": convert,
        "criticalChancePercent": crit,
        "criticalExpectationFactor": crit_effect,
        "averageHit": expected,
        "eventsPerSecond": frequency,
        "dps": None
        if frequency is None
        else expected * frequency * D(str(scenario["hitChance"])),
    }


def evaluate(
    state, gear, bow, selection, scenario, tree, allow_estimate, replacement=None
):
    issues = []
    mods = Modifiers(scenario)
    name, part = selection["name"], selection["part"]
    gem = select_gem(state["skills"], selection, issues)
    require(gem or replacement is None, "DPS_REPLACEMENT_SKILL_REQUIRED")
    links = support_links(gem, replacement, issues) if gem else {}
    supports = set(links.values())
    if name in ("Ice Shot", "Bow Shot") and "Concentrated Area" in supports:
        issues.append("SUPPORT_NOT_APPLICABLE")
    if name == "Herald of Ice" and supports & (set(RAPID) | {"Chain I"}):
        issues.append("SUPPORT_NOT_APPLICABLE")
    if "Frozen Spite" in supports:
        mods.excluded.append("Frozen Spite: Ice Fragments")
    if "Chain I" in supports:
        mods.excluded.append("chained hits")
    if name == "Ice Shot":
        mods.excluded.append("other arrows and shards")
    if name != "Herald of Ice" and "Herald of Ice" in scenario["activeBuffs"]:
        mods.excluded.append("Herald of Ice explosions")
    if bow["criticalChancePercent"] is None:
        issues.append("WEAPON_CRITICAL_CHANCE_REQUIRED")
    if not any(clean(r["name"]) == "Bow" for r in gear["Weapon"]["properties"]):
        issues.append("BOW_REQUIRED")
    for slot, item in sorted(gear.items()):
        if item.get("identified", True) is not True:
            issues.append("UNIDENTIFIED_EQUIPMENT")
        for ref, text in modifiers(item):
            mods.apply(
                text,
                f"{slot}.{ref}",
                weapon_local=slot == "Weapon",
                rune=ref.startswith("runeMods"),
            )
    coverage = passives(state, selection["weaponSet"], tree, mods, issues)
    if mods.unsupported:
        issues.append("UNSUPPORTED_MODIFIERS")

    groups = state["skills"].get("items") or []
    if "Herald of Ice" in scenario["activeBuffs"]:
        heralds = [x for x in groups if x.get("typeLine") == "Herald of Ice"]
        if len(heralds) == 1:
            quality = props(heralds[0]).get("Quality", "0%")
            require(re.fullmatch(r"\+?\d{1,2}%", quality), "DPS_INVALID_QUALITY")
            mods.inc["Cold"] += int(quality[:-1])
        else:
            issues.append("HERALD_EVIDENCE_REQUIRED")
    for buff in scenario["temporaryBuffs"]:
        if buff not in supports and not any(
            b.get("typeLine") == buff and b.get("support") is True
            for g in groups
            if g is not gem
            for b in (g.get("socketedItems") or [])
        ):
            issues.append("TEMPORARY_BUFF_NOT_LINKED")

    base_level = level = None
    if gem:
        base_level, level = verify_gem(gem, name, part, mods, issues)
    result = {
        "baseLevel": base_level,
        "effectiveLevel": level,
        "supports": [{"socket": i, "name": s} for i, s in links.items()],
        "passives": coverage,
        "unsupported": sorted(mods.unsupported),
        "excluded": sorted(set(mods.excluded)),
        "issues": sorted(set(issues)),
        "dps": None,
        "averageHit": None,
        "status": "unavailable",
    }
    if issues and not (allow_estimate and set(issues) == {"UNRESOLVED_PASSIVE_IDS"}):
        return result
    model = hit_model(bow, name, part, level, supports, mods)
    if model["eventsPerSecond"] is None:
        result["issues"].append("EVENT_RATE_REQUIRED")
    if issues:
        result.update(status="partial-estimate", estimate=model)
    else:
        result.update(
            model, status="calculated" if model["dps"] is not None else "per-hit"
        )
    return result
