"""Read a pinned endgame overview or the selected groups' fresh item details."""

import json
import re
import sys
import tempfile
from http.client import HTTPException

import windowsagent_client as agent
import poe2_stream as stream
from poe2_currency import capture_bytes
from poe2_evidence import StateError, fields, number, read_input, require, utc
from poe2_paths import state_root
from poe2_snapshot import ACTION, copy_modifier
from poe2_ui import check_catalog


def details(item, layout):
    """Keep original sections authoritative, including untranslated lines."""
    sections = item["sections"]
    lines = [line for section in sections for line in section]
    result = {
        "base": sections[0][0] if sections[0] else item["name"],
        "corruptedMarker": any(line in ("已汙染", "已污染", "已腐化", "Corrupted") for line in lines),
        "modifiers": [part for part in sections[1:] if part and part[0].startswith("{")],
    }
    if layout == "WAYSTONES":
        tier = re.search(r"換界石（階級 ([0-9]+)）", result["base"])
        require(item["itemClass"] == "換界石" and tier and int(tier[1]) == item["group"],
                "ENDGAME_TIER_CONFLICT")
        result.update(tier=item["group"], properties=sections[1])
    else:
        require(item["itemClass"] == "碑牌", "ENDGAME_CLASS_CONFLICT")
        uses = [int(m[1]) for line in lines if (m := re.fullmatch(r"剩餘(\d+)次使用", line))]
        result["remainingUses"] = uses[0] if len(uses) == 1 else None
    return result


def archive(report):
    """One private file per invocation, never overwrite a character snapshot."""
    data = report["output"]["endgame"]
    positions = set()
    records = []
    for item in data["items"]:
        key = tuple(item[k] for k in ("group", "page", "row", "column"))
        require(key not in positions, "ENDGAME_DUPLICATE", report["invocationId"])
        positions.add(key)
        records.append(details(item, data["layout"]))
    for group in data["groups"]:
        index = group["group"]
        count = data["counts"][index - 1]
        identified = sum(key[0] == index for key in positions)
        require(
            count == group["count"] and group["identified"] == identified
            and (group["status"] != "COMPLETE" or count == identified),
            "ENDGAME_COVERAGE", report["invocationId"],
        )
    root = state_root() / "endgame_scans"
    require(not root.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(
        mode="w", encoding="utf-8", prefix=data["layout"].lower() + "-",
        suffix=".json", dir=root, delete=False,
    ) as out:
        result = dict(report, itemDetails=records, json_path=out.name)
        json.dump(result, out, ensure_ascii=False)
    return result


def run(request):
    fields(request, ["capture", "endgame"])
    capture, spec = request["capture"], request["endgame"]
    fields(spec, ["layout", "tab", "tabCount", "groups", "maxProbes"])
    size = {"WAYSTONES": 16, "FRAGMENTS": 9}.get(spec["layout"])
    groups = spec["groups"]
    require(
        size and isinstance(groups, list)
        and all(type(i) is int and 1 <= i <= size for i in groups)
        and len(set(groups)) == len(groups)
        and type(spec["tab"]) is int and type(spec["tabCount"]) is int
        and 1 <= spec["tab"] <= spec["tabCount"] <= 24
        and type(spec["maxProbes"]) is int and 1 <= spec["maxProbes"] <= 128,
        "ENDGAME_SCOPE",
    )
    capture_bytes(capture, "ENDGAME")
    pid, rule = capture["foreground"]["process_id"], capture["rule"]
    require(number(pid) and rule.get("schemaVersion") == 7, "ENDGAME_FOREGROUND")
    check_catalog(ACTION, rule, utc(capture["created_at"]))
    report = stream.invoke(
        ACTION, dict(expectedProcessId=pid, modifier=copy_modifier(), endgame=spec),
        reviewed_rule=rule,
        on_accepted=lambda ref, cursor, _: print(ref, cursor, file=sys.stderr),
    )
    output = report["output"]
    data = output["endgame"]
    require(
        output["processId"] == pid and output["source"] == "resident-wgc"
        and data["layout"] == spec["layout"] and data["tab"] == spec["tab"]
        and len(data["counts"]) == size
        and [g["group"] for g in data["groups"]] == groups
        and len(data["items"]) <= spec["maxProbes"]
        and all(i["group"] in groups for i in data["items"] + data["unresolved"]),
        "ENDGAME_RESULT", report["invocationId"],
    )
    return archive(report)


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (agent.ClientError, HTTPException, OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(f"Endgame scan failed: {error}")
