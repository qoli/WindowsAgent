"""Versioned stdin/stdout interface to the official PoB 2 Lua engine on macOS."""

import base64
import json
import math
from pathlib import Path
import re
import subprocess
import sys
from xml.etree import ElementTree
import zlib

from poe2_evidence import StateError, fields, number, read_input, require
from poe2_item import equipment_data
from poe2_offline import private_dir, read_json, user_profile
from poe2_player_state import compose
import pob_runtime

BRIDGE = Path(__file__).with_name("pob_cli.lua")
LIMIT = 2**21
SLOTS = {
    "Weapon",
    "Offhand",
    "Weapon2",
    "Offhand2",
    "Weapon3",
    "Offhand3",
    "Ring",
    "Ring2",
    "Ring3",
    "Amulet",
    "Belt",
    "Helm",
    "Boots",
    "Gloves",
    "BodyArmour",
}
FRAME = {"Normal": 0, "Magic": 1, "Rare": 2, "Unique": 3, "Relic": 9}
FORBIDDEN = {
    "travelref",
    "whisper",
    "account",
    "seller",
    "listing",
    "price",
    "poesessid",
    "access_token",
    "refresh_token",
    "cookie",
    "authorization",
    "token",
    "stash",
    "password",
}


def encoded(obj):
    return json.dumps(
        obj, allow_nan=False, sort_keys=True, ensure_ascii=False, separators=(",", ":")
    ).encode()


def text(value, length=128):
    return isinstance(value, str) and 0 < len(value) <= length and value.isprintable()


def check_data(value):
    if isinstance(value, dict):
        require(not any(k.lower() in FORBIDDEN for k in value), "POB_PRIVATE_INPUT")
        for v in value.values():
            check_data(v)
    elif isinstance(value, list):
        for v in value:
            check_data(v)
    elif isinstance(value, float):
        require(math.isfinite(value), "POB_INVALID_NUMBER")


def xml_source(src):
    if "code" in src:
        fields(src, ["code"])
        code = src["code"]
        require(
            isinstance(code, str) and re.fullmatch(r"[A-Za-z0-9_+/-]+={0,2}", code),
            "POB_INVALID_CODE",
        )
        try:
            stream = zlib.decompressobj()
            raw = stream.decompress(
                base64.b64decode(
                    code + "=" * (-len(code) % 4), altchars=b"-_", validate=True
                ),
                LIMIT + 1,
            )
            require(
                len(raw) <= LIMIT and stream.eof and not stream.unused_data,
                "POB_INVALID_CODE",
            )
            xml = raw.decode("utf-8")
        except (ValueError, zlib.error) as exc:
            raise StateError("POB_INVALID_CODE") from exc
    else:
        fields(src, ["xml"])
        xml = src["xml"]
    require(
        isinstance(xml, str) and "<!" not in xml and "\x00" not in xml,
        "POB_INVALID_XML",
    )
    try:
        root = ElementTree.fromstring(xml)
    except (LookupError, ElementTree.ParseError) as exc:
        raise StateError("POB_INVALID_XML") from exc
    require(
        root.tag == "PathOfBuilding2"
        and len(root.findall("Build")) == 1
        and len(root.findall("Skills")) == 1
        and len(root.findall("Tree")) == 1
        and root.find("Tree/Spec") is not None,
        "POB_INVALID_XML",
    )
    require(
        root.find("Build").get("targetVersion") == "0_1", "POB_UNKNOWN_TARGET_VERSION"
    )
    for spec in root.findall("Tree/Spec"):
        require(
            spec.get("treeVersion") in {"1_0", "0_5", "0_4", "0_3", "0_2", "0_1"},
            "POB_UNKNOWN_TREE_VERSION",
        )
    return xml


def item_data(source, uid, slot=None, *, jewel=False):
    """Rebuild GGG property pairs on projected trade rows. Metrics are never input."""
    require(
        isinstance(source, dict) and text(source.get("typeLine"), 512),
        "POB_INVALID_ITEM",
    )
    item = equipment_data(source, "POB_INVALID_ITEM")
    if "inventoryId" in source and not jewel:
        item["inventoryId"] = source["inventoryId"]
    if slot is None and not jewel and "x" in source:
        require(number(source["x"], 0), "POB_INVALID_ITEM")
        item["x"] = source["x"]
    if slot is not None:
        require(
            slot in SLOTS and item.get("inventoryId", slot) == slot, "POB_SLOT_INVALID"
        )
        item["inventoryId"] = slot
    require(jewel or text(item.get("inventoryId")), "POB_SLOT_INVALID")
    item["id"] = uid  # scrubbed IDs must remain distinct for ImportItem's deduplication
    item.setdefault("name", "")
    item.setdefault("frameType", FRAME.get(item.get("rarity")))
    require(
        isinstance(item["name"], str)
        and number(item.get("ilvl"), 0, 200)
        and number(item["frameType"], 0, 14),
        "POB_INVALID_ITEM",
    )
    # ImportSocketedItems appends runes in order, ignoring physical indices.
    # Keep holes before occupied slots, excluding jewel slots from rune order.
    children = []
    rune_index = 0
    for child in item.get("socketedItems", []):
        index = child["socket"]
        if item["sockets"][index]["type"] == "jewel":
            nested = item_data(child, f"{uid}-jewel-{index}", jewel=True)
            nested["socket"] = index
            children.append(nested)
        else:
            position = sum(s["type"] != "jewel" for s in item["sockets"][:index])
            children.extend({"baseType": "None"} for _ in range(position - rune_index))
            children.append(child)
            rune_index = position + 1
    if "socketedItems" in item:
        item["socketedItems"] = children
    for field in list(item):
        if not field.endswith("Mods") or not item[field]:
            continue
        if field in ("enchantMods", "runeMods"):
            item[field] = [m["description"] for m in item[field]]
        elif field in (
            "desecratedMods",
            "fracturedMods",
            "craftedMods",
            "corruptedMods",
            "mutatedMods",
        ):
            for entry in item.pop(field):
                entry.setdefault("flags", {})[field[:-4]] = True
                item.setdefault("explicitMods", []).append(entry)
        elif field not in ("explicitMods", "implicitMods", "utilityMods"):
            raise StateError("POB_UNSUPPORTED_MOD_SECTION")
    for entry in item.get("explicitMods", []):
        if entry.get("domain") in (
            "crafted",
            "fractured",
            "desecrated",
            "mutated",
        ):
            entry.setdefault("flags", {})[entry["domain"]] = True
    return item


def validate_gem(gem):
    require(
        isinstance(gem, dict)
        and text(gem.get("typeLine"), 512)
        and isinstance(gem.get("properties"), list),
        "POB_INCOMPLETE_SKILLS",
    )
    if gem.get("support") is True:
        return
    # ImportTab otherwise silently assigns level 20 to an active gem.
    levels = [
        p.get("values")
        for p in gem["properties"]
        if isinstance(p, dict) and p.get("name") == "Level"
    ]
    require(
        len(levels) == 1
        and isinstance(levels[0], list)
        and levels[0]
        and isinstance(levels[0][0], list)
        and levels[0][0]
        and isinstance(levels[0][0][0], str)
        and re.search(r"[0-9]+", levels[0][0][0]),
        "POB_GEM_LEVEL_REQUIRED",
    )


def prepare_source(source):
    require(isinstance(source, dict), "POB_SOURCE_REQUIRED")
    if "xml" in source or "code" in source:
        xml = xml_source(source)
        return (
            {"xml": xml},
            {"source": "pob.xml", "sha256": pob_runtime.sha(xml.encode())},
            None,
        )
    if set(source) == {"character"}:
        fields(source["character"], ["name"])
        name = source["character"]["name"]
        directory = private_dir(user_profile(name) / "data", create=False)
        source = read_json(directory / "poe_profile.json")
        require(source["profile"]["character"]["name"] == name, "SUBJECT_MISMATCH")
    fields(source, ["selector", "roster", "profile"])
    state = compose(source)
    for section in ("equipment", "skills"):
        require(
            state[section]["coverage"] == "returned"
            and isinstance(state[section]["items"], list),
            "POB_INCOMPLETE_PROFILE",
        )
    require(
        isinstance(state.get("passives"), dict)
        and isinstance(state.get("jewels"), list),
        "POB_INCOMPLETE_PROFILE",
    )
    passive = state["passives"]
    sets = passive.get("specialisations")
    # GGG can serialize an empty mapping as an empty list.
    if sets == []:
        sets = {}
    require(
        isinstance(passive.get("hashes"), list)
        and all(number(k, 0) for k in passive["hashes"])
        and isinstance(sets, dict)
        and sets.keys() <= {"set1", "set2", "set3"}
        and all(
            isinstance(nodes, list) and all(number(k, 0) for k in nodes)
            for nodes in sets.values()
        )
        and all(
            isinstance(passive.get(k), (list, dict))
            for k in ("skill_overrides", "jewel_data")
        )
        and isinstance(passive.get("quest_stats"), list),
        "POB_INCOMPLETE_PASSIVES",
    )
    character = state["character"]
    require(number(character.get("level"), 1, 100), "POB_INVALID_LEVEL")
    raw = {
        "name": "Simulation",
        "league": "PoE2",
        "class": character["class"],
        "level": character["level"],
        "skills": state["skills"]["items"],
        "passives": passive,
    }
    raw["equipment"] = [
        item_data(o, f"equip-{i}") for i, o in enumerate(state["equipment"]["items"])
    ]
    raw["jewels"] = [item_data(o, f"jewel-{i}") for i, o in enumerate(state["jewels"])]
    check_data(raw)
    slots = [o["inventoryId"] for o in raw["equipment"] if o["inventoryId"] in SLOTS]
    require(len(set(slots)) == len(slots), "POB_DUPLICATE_SLOT")
    for skill in raw["skills"]:
        validate_gem(skill)
        require(isinstance(skill.get("socketedItems"), list), "POB_INCOMPLETE_SKILLS")
        for other in skill["socketedItems"]:
            validate_gem(other)
    meta = {
        "source": "ggg.character",
        "fetchedAt": state["profile"]["fetchedAt"],
        "sha256": pob_runtime.sha(encoded(raw)),
    }
    return {"ggg": raw}, meta, state["subject"]


def prepare(req):
    fields(
        req,
        ["baseline"],
        ["skill", "config", "variants", "compare", "exportBuild", "allStats"],
    )
    check_data(req)
    source, meta, subject = prepare_source(req["baseline"])
    payload = {"source": source, "changes": [], "config": req.get("config", {})}
    if "skill" in req:
        sel = req["skill"]
        fields(sel, ["name"], ["part", "group", "weaponSet"])
        require(
            text(sel["name"])
            and ("part" not in sel or text(sel["part"]))
            and number(sel.get("group", 1), 1, 200)
            and number(sel.get("weaponSet", 1), 1, 3),
            "POB_INVALID_SKILL",
        )
        payload["skill"] = sel
    else:
        require("xml" in source, "POB_SKILL_REQUIRED")
    for key in ("allStats", "exportBuild"):
        require(type(req.get(key, False)) is bool, "POB_INVALID_OPTION")
        payload[key] = req.get(key, False)
    cfg = payload["config"]
    require(
        isinstance(cfg, dict)
        and len(cfg) <= 128
        and all(
            text(k, 180)
            and (
                isinstance(v, bool)
                or text(v, 120)
                or (type(v) in (int, float) and abs(v) <= 1000000)
            )
            for k, v in cfg.items()
        ),
        "POB_INVALID_CONFIG",
    )
    require(
        number(cfg.get("enemyLevel", 1), 1, 85)
        and number(cfg.get("enemyDistance", 1), 1, 1000),
        "POB_INVALID_CONFIG",
    )
    require("compare" not in req or "variants" not in req, "POB_AMBIGUOUS_COMPARISON")
    variants = req.get("variants", [req["compare"]] if "compare" in req else [])
    require(
        isinstance(variants, list)
        and len(variants) <= (4 if payload["exportBuild"] else 32),
        "POB_INVALID_BATCH",
    )
    labels = []
    for i, change in enumerate(variants, 1):
        fields(change, [], ["label", "items", "support", "snapshot"])
        label = change.get("label", str(i))
        require(text(label, 80) and label not in labels, "POB_INVALID_LABEL")
        labels.append(label)
        entry = {}
        if "snapshot" in change:
            fields(change, ["snapshot"], ["label"])
            entry["source"], entry["evidence"], other = prepare_source(
                change["snapshot"]
            )
            require(subject is not None and other == subject, "SUBJECT_MISMATCH")
        if "items" in change:
            items = change["items"]
            require(
                isinstance(items, dict) and items and items.keys() <= SLOTS,
                "POB_SLOT_INVALID",
            )
            entry["items"] = [
                item_data(v, "swap-" + k, k) for k, v in sorted(items.items())
            ]
        if "support" in change:
            spec = change["support"]
            fields(spec, ["socket", "name"])
            require(
                number(spec["socket"], 0, 5) and text(spec["name"]),
                "POB_INVALID_SUPPORT",
            )
            entry["support"] = spec
        require(entry, "POB_EMPTY_COMPARISON")
        payload["changes"].append(entry)
    return payload, meta, labels


def run_engine(payload):
    root = pob_runtime.verify(pob_runtime.location())
    try:
        p = subprocess.run(
            [str(root / "luajit"), str(BRIDGE)],
            cwd=root / "pob",
            env={"LC_ALL": "C", "PATH": "/usr/bin:/bin"},
            capture_output=True,
            input=encoded(payload),
            timeout=30 + 5 * len(payload["changes"]),
        )
    except subprocess.TimeoutExpired as exc:
        raise StateError("POB_TIMEOUT") from exc
    except OSError as exc:
        raise StateError("POB_LAUNCH_FAILED") from exc
    try:
        result = json.loads(p.stdout)
    except (ValueError, UnicodeError) as exc:
        raise StateError(
            "POB_PROCESS_FAILED" if p.returncode else "POB_PROTOCOL_ERROR"
        ) from exc
    require(isinstance(result, dict), "POB_PROTOCOL_ERROR")
    if p.returncode:
        detail = result.get("error")
        require(
            isinstance(detail, dict)
            and re.fullmatch("POB_[A-Z_]+", detail.get("code", "")),
            "POB_PROCESS_FAILED",
        )
        err = StateError(detail["code"])
        err.detail = detail
        raise err
    require(
        isinstance(result.get("baseline"), dict)
        and isinstance(result.get("variants"), list)
        and len(result["variants"]) == len(payload["changes"]),
        "POB_PROTOCOL_ERROR",
    )
    return result


def finish(case, source, export):
    stats = case["stats"]
    require(
        isinstance(stats, dict)
        and all(type(v) in (int, float) and math.isfinite(v) for v in stats.values())
        and all(k in stats for k in ("Str", "Int", "Dex", "Life")),
        "POB_PROTOCOL_ERROR",
    )
    coverage = case["coverage"]
    warnings = []
    if case["skill"]["disabled"]:
        warnings.append("skillDisabled")
    for key in (
        "missingIds",
        "unallocatedIds",
        "unparsedNodeIds",
        "unparsedItemLines",
        "skippedSlots",
    ):
        if coverage[key]:
            warnings.append(key)
    if "ggg" in source:
        warnings.append("verifyQuestRewardsAndPenalty")
        if any(x.get("utilityMods") for x in source["ggg"]["equipment"]):
            warnings.append("utilityModsNotImported")
    shortfalls = {}
    required = max(
        (
            max(item.get("requiredLevel", 0), item.get("gggRequiredLevel", 0))
            for item in case["equipment"].values()
            if item["active"]
        ),
        default=0,
    )
    required = max(required, case["requiredGemLevel"])
    if required > case["level"]:
        shortfalls["Level"] = required - case["level"]
    for stat in ("Str", "Dex", "Int"):
        if "Req" + stat in stats and stats["Req" + stat] > stats[stat]:
            shortfalls[stat] = stats["Req" + stat] - stats[stat]
    for stat in ("Spirit", "Mana", "Life"):
        free = stats.get(stat + "Unreserved")
        if free is not None and free < 0:
            shortfalls[stat] = -free
    case["shortfalls"] = shortfalls
    case["warnings"] = warnings
    if export:
        xml = case["xml"].encode()
        case["code"] = base64.urlsafe_b64encode(zlib.compress(xml, 9)).decode()


def delta(start, end):
    result = {}
    for k in sorted(start.keys() & end.keys()):
        a, b = start[k], end[k]
        if a != b:
            result[k] = {
                "difference": b - a,
                "percent": (b - a) * 100 / a if a > 0 else None,
            }
    return result


def simulate(req):
    payload, source, labels = prepare(req)
    result = run_engine(payload)
    base = result["baseline"]
    finish(base, payload["source"], payload["exportBuild"])
    for label, case, change in zip(labels, result["variants"], payload["changes"]):
        finish(case, change.get("source", payload["source"]), payload["exportBuild"])
        case["label"] = label
        case["delta"] = delta(base["stats"], case["stats"])
        if case["enemyLevel"] != base["enemyLevel"] or any(
            case["config"].get(key) != base["config"].get(key)
            for key in ("enemyIsBoss", "enemyDistance")
        ):
            case["warnings"].append("differentEncounter")
        if "evidence" in change:
            case["source"] = change["evidence"]
        else:
            case["changedSlots"] = [v["inventoryId"] for v in change.get("items", [])]
        if "support" in change:
            case["support"] = change["support"]
        case["changeSha256"] = pob_runtime.sha(encoded(change))
    return {
        "id": "poe2.simulator",
        "version": "1.0.0",
        "engine": pob_runtime.identity(),
        "source": source,
        "requestSha256": pob_runtime.sha(encoded(payload)),
        **result,
    }


def main():
    try:
        response = simulate(read_input(sys.stdin.buffer))
        print(encoded(response).decode())
        return 0
    except StateError as err:
        detail = err.detail
    except (
        ValueError,
        TypeError,
        AttributeError,
        KeyError,
        IndexError,
        RecursionError,
        OverflowError,
    ):
        detail = {"code": "POB_INVALID_INPUT"}
    except OSError:
        detail = {"code": "POB_IO_ERROR"}
    print(json.dumps({"error": detail}), file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
