"""Bounded Act 1 planning rules. No instructions or code from guide pages."""

GUIDE = "https://mobalytics.gg/poe-2/builds/ice-shot-deadeye-leveling-guide"
ARROW, ROD = "Lightning Arrow", "Lightning Rod"
ARMAMENT = "Elemental Armament I"
ORDER = (
    (ARROW, "Innervate"),
    (ARROW, ARMAMENT),
    (ROD, "Concentrated Area"),
    (ROD, ARMAMENT),
)


def gem_evidence(state, kind):
    target = {"kind": kind, "level": 1}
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


def link(skills, main, support):
    hits = [x for x in skills if x["typeLine"] == main]
    if len(hits) != 1:
        return "skill-not-listed" if not hits else "ambiguous-skill"
    children = hits[0]["socketedItems"]
    if children is None:
        return "links-unknown"
    if any(c["typeLine"] == support and c.get("support") is True for c in children):
        return "linked"
    if any(c.get("support") is not True for c in children):
        return "links-unknown"
    sockets = hits[0].get("sockets")
    if not sockets or any(s.get("type") != "gem" for s in sockets):
        return "socket-evidence-needed"
    indices = {c.get("socket") for c in children}
    if len(indices) != len(children) or not indices <= set(range(len(sockets))):
        return "socket-evidence-needed"
    return "not-linked" if len(children) < len(sockets) else "slots-filled"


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


def gear_check(state):
    if state["equipment"]["coverage"] != "returned":
        return {"status": "unknown"}
    gear = state["equipment"]["items"]
    checks = []
    for slot in ("Weapon", "Offhand"):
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


def compare(state):
    plan = {
        "id": "ice-shot-act1",
        "source": GUIDE,
        "stage": "Act 1, levels 1–13",
        "next": None,
    }
    character = state["character"]
    if character["class"] != "Ranger" or not 1 <= character["level"] < 14:
        return dict(plan, status="outside-stage")
    plan["equipment"] = gear_check(state)
    if state["skills"]["coverage"] != "returned":
        return dict(plan, status="skills-unknown")
    skills = state["skills"]["items"]
    stats = {
        k: x[k]
        for x in state["screens"]
        if x["freshness"] == "recent"
        for k in ("strengthCapacity", "intelligence")
        if k in x
    }
    progress = [
        {"skill": main, "support": support, "status": link(skills, main, support)}
        for main, support in ORDER
    ]
    plan.update(status="compared", supports=progress)
    candidates = []
    missing = next((x for x in progress if x["status"] != "linked"), None)
    if missing:
        step = {**missing, "material": gem_evidence(state, "support"), "checks": []}
        if missing["status"] != "not-linked":
            step["checks"].append(missing["status"])
        if missing["support"] == ARMAMENT:
            strength = stats.get("strengthCapacity")
            if not strength:
                step["checks"].append("verify-strength-capacity")
            elif strength["used"] >= strength["limit"]:
                step["checks"].append("strength-capacity-full")
                if (
                    missing["skill"] == ROD
                    and progress[1]["status"] == "linked"
                    and missing["status"] == "not-linked"
                ):
                    plan["bossOption"] = {
                        "support": ARMAMENT,
                        "from": ARROW,
                        "to": ROD,
                        "operation": "temporarily-swap-existing",
                    }
        else:
            step["checks"].append("verify-support-capacity")
        candidates.append(step)
    # Only a level-one gem and the stated level-one requirements are assessed.
    # Higher gems are left unallocated, even if the first visible row has one.
    if not any(x["typeLine"] == "Frost Bomb" for x in skills) and all(
        any(s["typeLine"] == name for s in skills) for name in (ARROW, ROD)
    ):
        checks = []
        if "intelligence" not in stats:
            checks.append("verify-intelligence")
        elif stats["intelligence"] < 4:
            checks.append("insufficient-intelligence")
        candidates.append(
            {
                "skill": "Frost Bomb",
                "status": "not-equipped",
                "material": gem_evidence(state, "skill"),
                "checks": checks,
            }
        )
    for candidate in candidates:
        if not candidate["material"]["evidence"]:
            candidate["checks"].append("confirm-material")
    plan["candidates"] = candidates
    plan["next"] = next((x for x in candidates if not x["checks"]), None)
    return plan
