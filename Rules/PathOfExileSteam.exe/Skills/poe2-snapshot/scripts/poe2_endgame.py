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
        # Restrict tier evidence to the header and explicit item properties.
        tiers = {int(n) for n in re.findall(
            r"(?:換界石|Waystone)\s*[（(](?:階級|Tier)\s*([0-9]+)[）)]", result["base"]
        )}
        tiers.update(int(m[1]) for line in sections[1]
                     if (m := re.fullmatch(r"(?:換界石階級|Waystone Tier): *([0-9]+)", line)))
        require(item["itemClass"] in ("換界石", "Waystones", "Waystone")
                and tiers == {item["group"]}, "ENDGAME_TIER_CONFLICT")
        result.update(tier=item["group"], properties=sections[1])
    else:
        require(item["itemClass"] == "碑牌", "ENDGAME_CLASS_CONFLICT")
        uses = [int(m[1]) for line in lines if (m := re.fullmatch(r"剩餘(\d+)次使用", line))]
        result["remainingUses"] = uses[0] if len(uses) == 1 else None
    return result


def tier_scope(tiers, budget):
    require(isinstance(tiers, list) and 1 <= len(tiers) <= 16
            and all(number(i, 1, 16) for i in tiers) and len(set(tiers)) == len(tiers)
            and number(budget, 1, 128), "SNAPSHOT_TIERS")


def waystones(data, tiers, budget, ref):
    """Reconcile distinct physical slots. Equal copies at other slots still count."""
    groups, counts = data["groups"], data["counts"]
    require(len(counts) == 16 and [g["group"] for g in groups] == tiers,
            "ENDGAME_SCOPE", ref)
    pages = {g["group"]: g["pages"] for g in groups}
    seen = set()
    for item in data["items"] + data["unresolved"]:
        key = tuple(item[k] for k in ("group", "page", "row", "column"))
        require(key not in seen, "ENDGAME_DUPLICATE", ref)
        require(item["section"] == 1 and key[0] in pages and key[1] in pages[key[0]]
                and number(key[2], 1, 8) and number(key[3], 1, 12), "ENDGAME_POSITION", ref)
        seen.add(key)
    for item in data["items"]:
        require(item["name"] and item["rarity"] and re.fullmatch("[0-9a-f]{64}", item["fingerprint"]),
                "ENDGAME_IDENTITY", ref)
        item.update(details(item, "WAYSTONES"))
    used = 0
    for g in groups:
        tier = g["group"]
        count = counts[tier-1]
        identified = sum(i["group"] == tier for i in data["items"])
        gaps = [i for i in data["unresolved"] if i["group"] == tier]
        attempts = identified + sum(i["reason"] != "UNKNOWN" for i in gaps)
        status = g["status"]
        require(count == g["count"] and identified == g["identified"]
                and all(number(page, 1, 6) for page in g["pages"])
                and len(set(g["pages"])) == len(g["pages"])
                and (count is None or number(count, 0, 576) and attempts <= count)
                and used + attempts <= budget, "ENDGAME_COVERAGE", ref)
        if status in ("UNREADABLE", "BUDGET"):
            require(not g["pages"] and not identified and not gaps
                    and ((count is None) if status == "UNREADABLE" else (count is not None and count > 0)),
                    "ENDGAME_SKIPPED", ref)
        else:
            require(count is not None and status == (
                "COMPLETE" if count == identified and not gaps else "PARTIAL"
            ), "ENDGAME_COVERAGE", ref)
        used += attempts
        g.update(tier=tier, empty=status == "COMPLETE" and count == 0,
                 missing=None if count is None else count - identified)
    result = "COMPLETE" if all(g["status"] == "COMPLETE" for g in groups) else "PARTIAL"
    require("result" not in data or data["result"] == result, "ENDGAME_RESULT", ref)
    return dict(tab=data["tab"], result=result, tiers=groups, probes=used,
                expected=None if any(g["count"] is None for g in groups) else sum(g["count"] for g in groups),
                identified=len(data["items"]))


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
    from poe2_snapshot import ACTION, copy_modifier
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
    if spec["layout"] == "WAYSTONES" and groups:
        report["waystoneCoverage"] = [waystones(data, groups, spec["maxProbes"], report["invocationId"])]
    return archive(report)


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (agent.ClientError, HTTPException, OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(f"Endgame scan failed: {error}")
