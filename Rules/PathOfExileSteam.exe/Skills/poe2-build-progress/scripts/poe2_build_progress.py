"""Compare a named working profile with the current, independently matched evidence."""

from poe2_evidence import number, require
from poe2_skill_links import link


def gem_evidence(state, kind, level):
    target = {"kind": kind, "level": level}
    matches = []
    for block in [state["inventory"], *state["stash"]]:
        if block and block["freshness"] == "recent":
            for cell in block["observations"]:
                if cell.get("gem") == target:
                    matches.append(
                        {
                            "source": block["source"],
                            "invocationId": block["invocationId"],
                            "row": cell["row"],
                            "column": cell["column"],
                        }
                    )
    for screen in state["screens"]:
        if screen["freshness"] == "recent" and all(
            screen.get("uncut", {}).get(k) == v for k, v in target.items()
        ):
            matches.append(
                {
                    "source": screen["source"],
                    "captureId": screen["captureId"],
                    "location": screen["uncut"]["location"],
                }
            )
    return {
        "required": target,
        "evidence": matches,
        "availability": "observed" if matches else "unconfirmed",
    }


def currency(state, names):
    matches = []
    for block in [state["inventory"], *state["stash"]]:
        if not block or block["freshness"] != "recent":
            continue
        for cell in block["observations"]:
            if (
                cell["itemClass"] in ("Stackable Currency", "可堆疊通貨")
                and cell["name"] in names
            ):
                matches.append(
                    {
                        "invocationId": block["invocationId"],
                        "row": cell["row"],
                        "column": cell["column"],
                        "stackSize": cell.get("stackSize"),
                    }
                )
    return {
        "name": names[0],
        "evidence": matches,
        "availability": "observed" if matches else "unconfirmed",
    }


def gear_check(state, slots):
    if state["equipment"]["coverage"] != "returned":
        return {"status": "unknown"}
    gear = state["equipment"]["items"]
    checks = []
    for slot in slots:
        items = [x for x in gear if x.get("inventoryId") == slot]
        result = {"slot": slot, "status": "inspect"}
        if len(items) == 1:
            x = items[0]
            result.update(base=x.get("baseType"), rarity=x.get("rarity"))
            if x.get("rarity") == "Rare" or x.get("rarity") == "Unique":
                result["status"] = "skip-basic-currency"
            elif x.get("rarity") == "Magic":
                result["material"] = currency(state, ("Orb of Augmentation", "增幅石"))
                result["status"] = "verify-affixes-before-augmentation"
            elif x.get("rarity") == "Normal":
                result["material"] = currency(state, ("Orb of Transmutation", "蛻變石"))
                result["status"] = "inspect-base-before-transmutation"
        checks.append(result)
    return {"status": "observed", "checks": checks}


def status(skills, step):
    if "socketedActive" in step:
        parents = [s for s in skills if s["typeLine"] == step["skill"]]
        if len(parents) != 1:
            return "ambiguous-skill" if parents else "skill-not-listed"
        for child in parents[0].get("socketedItems") or []:
            if child.get("support") is False and child.get("typeLine") == step["socketedActive"]:
                return "linked"
        return "links-unknown"
    if "support" in step:
        return link(skills, step["skill"], step["support"])
    hits = sum(s["typeLine"] == step["skill"] for s in skills)
    if hits > 1:
        return "ambiguous-skill"
    return "equipped" if hits else "not-equipped"


def candidate(state, step, current, stats):
    skills = state["skills"]["items"]
    kind = "support" if "support" in step else step.get("kind", "skill")
    material = gem_evidence(state, kind, step.get("gemLevel"))
    checks = []
    if current not in ("not-linked", "not-equipped"):
        checks.append(current)
    for required in step.get("requiresSkills", []):
        if sum(s["typeLine"] == required for s in skills) != 1:
            checks.append("verify-required-skill")
            break
    for attr, minimum in step.get("minAttributes", {}).items():
        if attr not in stats:
            checks.append(f"verify-{attr}")
        elif stats[attr] < minimum:
            checks.append(f"insufficient-{attr}")
    if kind == "support":
        attr = step.get("capacity")
        capacity = stats.get(f"{attr}Capacity")
        if not attr:
            checks.append("verify-support-capacity")
        elif not capacity:
            checks.append(f"verify-{attr}-capacity")
        elif capacity["used"] >= capacity["limit"]:
            checks.append(f"{attr}-capacity-full")
    if not material["evidence"]:
        checks.append("confirm-material" if "gemLevel" in step else "verify-gem-level")
    return dict(step, status=current, material=material, checks=checks)


def swap_option(skills, step):
    if "swapFrom" not in step or step["status"] != "not-linked":
        return None
    # A temporary swap requires a verified donor, a free socket and no
    # outstanding prerequisite other than capacity or a new uncut gem.
    full = step["capacity"] + "-capacity-full"
    if set(step["checks"]) - {"confirm-material"} != {full}:
        return None
    if link(skills, step["swapFrom"], step["support"]) != "linked":
        return None
    return {
        "support": step["support"],
        "from": step["swapFrom"],
        "to": step["skill"],
        "operation": "temporarily-swap-existing",
    }


def comparison_targets(guide):
    """Keep the source report intact when comparing the active skill links."""
    if guide.get("report_type") == "mobalytics_guide":
        return {**guide["notes"], "skills": guide["skill_targets"]}
    return guide


def validate_build(build):
    """Keep guide sections intact. Validate the fields used in comparisons."""

    def text(value):
        return isinstance(value, str) and bool(value.strip())

    def names(values):
        return isinstance(values, list) and all(text(v) for v in values)

    require(isinstance(build, dict), "STRUCTURED_BUILD_REQUIRED")
    imported = build.get("report_type") == "mobalytics_guide"
    if imported:
        tree = build["passive_tree"]["active_spec"]
        groups = tree["node_groups"]
        nodes = [
            n
            for key in ("main", "weapon_set_1", "weapon_set_2", "ascendancy", "weapon_set_3")
            if key != "weapon_set_3" or key in groups
            for n in groups[key]
        ]
        require(
            build["schema_version"] == "poe2.guide_report.v1"
            and tree["id"] == build["metadata"]["activeId"]
            and tree["title"] == build["variant"]
            and nodes
            and tree["allocated_node_ids"] == list(dict.fromkeys(nodes))
            and tree["allocated_node_count"] == len(set(nodes)),
            "INCOMPLETE_PASSIVE_TREE",
        )
        build = comparison_targets(build)
    else:
        require(
            "mobalytics.gg/" not in build.get("url", "").casefold(),
            "GUIDE_SOURCE_REQUIRED",
        )
    sections = [build.get(k, []) for k in ("skills", "equipment")]
    require(
        (imported or any(sections)) and all(isinstance(s, list) for s in sections),
        "STRUCTURED_BUILD_REQUIRED",
    )
    require(
        all(isinstance(x, dict) and x for s in sections for x in s),
        "INVALID_BUILD",
    )
    require(names(build.get("gearSlots", [])), "INVALID_BUILD")
    for key in ("minLevel", "maxLevel"):
        if key in build:
            require(number(build[key], 1, 100), "INVALID_BUILD")
    if "minLevel" in build and "maxLevel" in build:
        require(build["minLevel"] <= build["maxLevel"], "INVALID_BUILD")

    attributes = ("strength", "dexterity", "intelligence")
    for step in build.get("skills", []):
        require(isinstance(step, dict) and text(step.get("skill")), "INVALID_BUILD")
        if "gemLevel" in step:
            require(number(step["gemLevel"], 1, 20), "INVALID_BUILD")
        if "support" in step:
            require(text(step["support"]), "INVALID_BUILD")
        if "capacity" in step:
            require(
                "support" in step and step["capacity"] in attributes, "INVALID_BUILD"
            )
        if "swapFrom" in step:
            require(
                "capacity" in step
                and text(step["swapFrom"])
                and step["swapFrom"] != step["skill"],
                "INVALID_BUILD",
            )
        values = step.get("minAttributes", {})
        require(
            isinstance(values, dict)
            and values.keys() <= set(attributes)
            and all(number(v, 0) for v in values.values())
            and names(step.get("requiresSkills", [])),
            "INVALID_BUILD",
        )


def compare(state, build):
    result = {"guide": build, "next": None}
    if build is None:
        return dict(result, status="unbound")
    if "skills" not in state:
        # The Harness reads the panel and stash directly. No guessed equipment or links.
        return dict(result, status="snapshot")
    build = comparison_targets(build)
    level = state["character"]["level"]
    if ("minLevel" in build and level < build["minLevel"]) or (
        "maxLevel" in build and level > build["maxLevel"]
    ):
        return dict(result, status="outside-stage")
    result["equipment"] = gear_check(state, build.get("gearSlots", []))
    if state["skills"]["coverage"] != "returned":
        return dict(result, status="skills-unknown")
    skills = state["skills"]["items"]
    stats = {
        k: v
        for x in state["screens"]
        if x["freshness"] == "recent"
        for k, v in x.items()
    }
    progress, candidates = [], []
    for step in build.get("skills", []):
        current = status(skills, step)
        progress.append(dict(step, status=current))
        if current not in ("equipped", "linked"):
            item = candidate(state, step, current, stats)
            candidates.append(item)
            if "bossOption" not in result and (swap := swap_option(skills, item)):
                result["bossOption"] = swap
    result.update(
        status="compared",
        steps=progress,
        candidates=candidates,
        supports=[p for p in progress if "support" in p],
    )
    result["next"] = next((x for x in candidates if not x["checks"]), None)
    return result
