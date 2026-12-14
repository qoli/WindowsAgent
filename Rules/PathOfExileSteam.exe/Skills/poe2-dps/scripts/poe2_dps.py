"""Offline PoE2 DPS calculations over matched exports and projected market items."""

from decimal import Decimal, localcontext
import hashlib
import json
import sys

import dps_model
import dps_rules
import dps_tree
from dps_items import clean, weapon
from poe2_evidence import StateError, fields, read_input, require
from poe2_offline import private_dir, read_json, user_profile
from poe2_player_state import compose

COMMON = {"Helm", "BodyArmour", "Gloves", "Boots", "Ring", "Ring2", "Amulet", "Belt"}
HANDS = {"Weapon", "Offhand"}
SLOT_TYPES = {
    "Quiver": "Offhand",
    "Gloves": "Gloves",
    "Helmet": "Helm",
    "Body Armour": "BodyArmour",
    "Amulet": "Amulet",
    "Ring": "Ring",
    "Boots": "Boots",
    "Belt": "Belt",
    "Bow": "Weapon",
}


def load_state(source):
    if set(source) == {"character"}:
        fields(source["character"], ["name"])
        name = source["character"]["name"]
        directory = private_dir(user_profile(name) / "data", create=False)
        state = compose(read_json(directory / "poe_profile.json"))
        require(state["character"]["name"] == name, "SUBJECT_MISMATCH")
        return state
    fields(source, ["selector", "roster", "profile"])
    return compose(source)


def inventory_slot(slot, weapon_set):
    return slot + weapon_set[-1] if slot in HANDS and weapon_set != "set1" else slot


def check_item(slot, item, weapon_set):
    require(
        isinstance(item, dict) and ("properties" in item or "typeLine" in item),
        "DPS_INVALID_REPLACEMENT_ITEM",
    )
    if "inventoryId" in item:
        require(
            item["inventoryId"] == inventory_slot(slot, weapon_set),
            "DPS_INVALID_REPLACEMENT_ITEM",
        )
    # Market rows have no inventoryId. Respect their class header when supplied.
    for prop in item.get("properties", []):
        if not prop["values"]:
            actual = SLOT_TYPES.get(clean(prop["name"]))
            if actual:
                require(
                    actual == ("Ring" if slot == "Ring2" else slot),
                    "DPS_INVALID_REPLACEMENT_ITEM",
                )


def read_loadout(source, weapon_set):
    require(isinstance(source, dict), "DPS_INVALID_BASELINE")
    if set(source) == {"weapon"}:
        return None, {"Weapon": source["weapon"]}
    state = load_state(source)
    require(state["equipment"]["coverage"] == "returned", "DPS_EQUIPMENT_UNKNOWN")
    active = {inventory_slot(k, weapon_set): k for k in COMMON | HANDS}
    gear = {}
    for item in state["equipment"]["items"]:
        slot = item["inventoryId"]
        if slot in active:
            require(active[slot] not in gear, "DPS_DUPLICATE_SLOT")
            gear[active[slot]] = item
        else:
            require(
                slot
                in {
                    "Flask",
                    "Charm",
                    "Weapon",
                    "Offhand",
                    "Weapon2",
                    "Offhand2",
                    "Weapon3",
                    "Offhand3",
                },
                "DPS_UNSUPPORTED_SLOT",
            )
    require("Weapon" in gear, "DPS_WEAPON_REQUIRED")
    return state, gear


def compute(state, gear, request, tree, replacement=None):
    result = {"weapon": weapon(gear["Weapon"])}
    evidence = {"gear": gear, "replacement": replacement}
    if state:
        result.update(
            source=state["profile"]["source"],
            fetchedAt=state["profile"]["fetchedAt"],
            level=state["character"]["level"],
        )
    if "skill" in request:
        evidence.update(
            {key: state.get(key) for key in ("skills", "passives", "jewels")}
        )
        evidence.update({key: state["character"][key] for key in ("class", "level")})
        result["skill"] = dps_model.evaluate(
            state,
            gear,
            result["weapon"],
            request["skill"],
            request["scenario"],
            tree,
            request.get("allowPartialEstimate", False),
            replacement,
        )
    canonical = json.dumps(
        evidence, allow_nan=False, sort_keys=True, separators=(",", ":")
    )
    result["evidenceSha256"] = hashlib.sha256(canonical.encode()).hexdigest()
    return result


def delta(before, after):
    if before is None or after is None:
        return None
    return {
        "difference": after - before,
        "percent": (after - before) * 100 / before if before else None,
    }


def compare(a, b):
    out = {"weaponDps": delta(a["weapon"]["totalDps"], b["weapon"]["totalDps"])}
    if "skill" not in a:
        return out
    left, right = a["skill"], b["skill"]
    out["skillDps"] = delta(left["dps"], right["dps"])
    out["averageHit"] = delta(left["averageHit"], right["averageHit"])
    out["eventsPerSecond"] = delta(
        left.get("eventsPerSecond"), right.get("eventsPerSecond")
    )
    if "estimate" in left and "estimate" in right:
        out["estimate"] = None
        if left["passives"]["unresolved"] == right["passives"]["unresolved"]:
            out["estimate"] = {
                k: delta(left["estimate"][k], right["estimate"][k])
                for k in ("dps", "averageHit", "eventsPerSecond")
            }
        else:
            out["issues"] = ["UNRESOLVED_PASSIVES_DIFFER"]
    return out


def calculate(request):
    fields(
        request, ["baseline"], ["compare", "skill", "scenario", "allowPartialEstimate"]
    )
    skill = request.get("skill")
    weapon_set = "set1"
    report = {"id": "poe2.dps", "version": dps_rules.VERSION}
    if "skill" in request:
        require("scenario" in request, "DPS_SCENARIO_REQUIRED")
        require(type(request.get("allowPartialEstimate", False)) is bool)
        dps_model.validate(skill, request["scenario"])
        weapon_set = skill["weaponSet"]
    else:
        require(
            "scenario" not in request and "allowPartialEstimate" not in request,
            "DPS_SKILL_REQUIRED",
        )
    state, gear = read_loadout(request["baseline"], weapon_set)
    change = request.get("compare", {})
    fields(change, [], ["snapshot", "items", "support"])
    require("compare" not in request or len(change) == 1, "DPS_ONE_COMPARISON_REQUIRED")
    other, changed = state, gear.copy()
    if "snapshot" in change:
        other, changed = read_loadout(change["snapshot"], weapon_set)
        require(
            state
            and other
            and state["subject"] == other["subject"]
            and state["character"]["name"] == other["character"]["name"],
            "SUBJECT_MISMATCH",
        )
        report["changedEvidence"] = [
            k for k in ("skills", "passives", "jewels") if state.get(k) != other.get(k)
        ]
        for key in ("level", "class"):
            if state["character"][key] != other["character"][key]:
                report["changedEvidence"].append(key)
    elif "items" in change:
        replacements = change["items"]
        allowed = COMMON | HANDS if state else {"Weapon"}
        require(
            isinstance(replacements, dict)
            and replacements
            and replacements.keys() <= allowed,
            "DPS_INVALID_REPLACEMENTS",
        )
        for slot, item in replacements.items():
            check_item(slot, item, weapon_set)
            if state and "league" in item:
                require(
                    item["league"] == state["subject"]["league"], "DPS_LEAGUE_MISMATCH"
                )
            changed[slot] = item
    elif "support" in change:
        require(skill and isinstance(change["support"], dict), "DPS_SKILL_REQUIRED")

    tree = None
    if skill:
        require(state, "DPS_PROFILE_REQUIRED")
        for snapshot in (state, other):
            passive = snapshot.get("passives") or {}
            if passive.get("hashes") or passive.get("specialisations", {}).get(
                weapon_set
            ):
                tree = dps_tree.load()
                break
        report.update(
            skill=skill,
            scenario=request["scenario"],
            rules={
                "passiveTreeVersion": dps_tree.VERSION,
                "passiveTreeSha256": dps_tree.SHA256 if tree is not None else None,
                "pobRevision": dps_rules.POB_REVISION,
            },
        )
    report["baseline"] = compute(state, gear, request, tree)
    if not change:
        return report

    report["comparison"] = next(iter(change))
    report["changedSlots"] = sorted(
        k for k in gear.keys() | changed.keys() if gear.get(k) != changed.get(k)
    )
    report["candidate"] = compute(other, changed, request, tree, change.get("support"))
    report["delta"] = compare(report["baseline"], report["candidate"])
    return report


def display(value):
    if isinstance(value, Decimal):
        return float(round(value, 6))
    raise TypeError


def main():
    try:
        with localcontext() as ctx:
            ctx.prec = 40
            result = calculate(read_input(sys.stdin.buffer))
            output = json.dumps(
                result, default=display, allow_nan=False, sort_keys=True
            )
    except StateError as exc:
        error = exc.detail
    except dps_tree.TreeError as exc:
        error = {"code": str(exc)}
    except OSError:
        error = {"code": "DPS_INPUT_IO"}
    except (
        KeyError,
        IndexError,
        AttributeError,
        TypeError,
        ValueError,
        ArithmeticError,
        RecursionError,
    ):
        error = {"code": "DPS_MALFORMED_EVIDENCE"}
    else:
        print(output)
        return 0
    print(json.dumps({"error": error}), file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
