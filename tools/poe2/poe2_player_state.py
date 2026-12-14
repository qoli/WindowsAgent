"""Read-only Harness composition over the pinned profile, Rule results and UI evidence."""

import json
import re
import unicodedata
from datetime import datetime, timezone

CAPABILITY = "poe2.player-state"
PROFILE = "poe2.profile"
PROFILE_VERSION = "1.0.0"
PROFILE_SELECTOR = f"{PROFILE}@{PROFILE_VERSION}"
# A planning window, never permission to consume an item.
MAX_AGE = 600
LAYOUTS = {
    "inventory": {"KEYBOARD": ([12] * 5, 6), "CONTROLLER": ([12] * 5, 6)},
    "stash": {
        "NORMAL": ([12] * 12, 13),
        "QUAD": ([24] * 24, 26),
        "CURRENCY": ([9, 7, 5, 3, 3, 2, 3, 1, 4, 7, 7], 13),
        "GEMS_FIRST_ROW": ([12], 2),
    },
}


class StateError(Exception):
    def __init__(self, code, invocation=None):
        self.detail = {"code": code}
        if invocation:
            self.detail["invocationId"] = invocation
        super().__init__(code)


def require(condition, code="INVALID_STATE_INPUT", invocation=None):
    if not condition:
        raise StateError(code, invocation)


def fields(data, required, optional=()):
    require(
        isinstance(data, dict)
        and set(required) <= data.keys() <= set(required) | set(optional)
    )


def number(x, minimum=1, maximum=2**32 - 1):
    return type(x) is int and minimum <= x <= maximum


def read_input(stream):
    def unique(pairs):
        data = dict(pairs)
        require(len(data) == len(pairs), "DUPLICATE_FIELD")
        return data

    raw = stream.read(2**21 + 1)
    require(len(raw) <= 2**21, "STATE_INPUT_TOO_LARGE")
    try:
        return json.loads(raw, object_pairs_hook=unique)
    except (ValueError, RecursionError) as exc:
        raise StateError("INVALID_STATE_INPUT") from exc


def utc(value):
    require(
        isinstance(value, str)
        and re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z", value),
        "INVALID_TIMESTAMP",
    )
    # Python 3.10 accepts exactly three or six fractional digits.
    try:
        return datetime.fromisoformat(
            value[:19] + "." + (value[20:-1] + "000000")[:6]
        ).replace(tzinfo=timezone.utc)
    except ValueError as exc:
        raise StateError("INVALID_TIMESTAMP") from exc


def age(start, end, now):
    require(
        start <= end and (now - end).total_seconds() >= -2, "EVIDENCE_TIME_MISMATCH"
    )
    return "recent" if (now - start).total_seconds() <= MAX_AGE else "stale"


def gem(item):
    name = unicodedata.normalize("NFKC", item["name"]).strip()
    for kind, zh, en in (("skill", "技能", "Skill"), ("support", "輔助", "Support")):
        title = f"未切割的{zh}寶石"
        english = f"Uncut {en} Gem"
        if item["itemClass"] not in (title, english, english + "s"):
            continue
        match = re.fullmatch(
            rf"(?:{title}|{english})\s*\((?:等級|Level)\s*([1-9][0-9]?)\)", name
        )
        if match:
            return {"kind": kind, "level": int(match[1])}
    return None


def scan(report, pid, now):
    require(isinstance(report, dict), "INVALID_SCAN")
    ref = report.get("invocationId")
    require(
        isinstance(ref, str) and re.fullmatch("act_[0-9a-f]{32}", ref),
        "INVALID_INVOCATION",
    )
    sources = {"poe2/inventory-scan": "inventory", "poe2/stash-scan": "stash"}
    kind = sources.get(report["actionId"])
    require(
        kind
        and report["ruleId"] == "PathOfExileSteam.exe"
        and report["runtime"] == "windows-streaming-action-v1",
        "SCAN_SOURCE_MISMATCH",
        ref,
    )
    require(
        report.get("state") == "COMPLETED"
        and not report.get("errorCode")
        and not report.get("error"),
        "SCAN_NOT_COMPLETED",
        ref,
    )
    out = report["output"]
    layout = out["layout"]
    require(
        out["processId"] == pid and number(out["processId"]),
        "SCAN_PROCESS_MISMATCH",
        ref,
    )
    require(
        number(out["schemaVersion"], 1, 2 if kind == "stash" else 1)
        and out["source"] == "resident-wgc"
        and layout in LAYOUTS[kind]
        and out["mode"] in ("COPY", "GRID"),
        "INVALID_SCAN",
        ref,
    )
    widths, n = LAYOUTS[kind][layout]
    # Version 1 recorded one timestamp per strip. Version 2 records one
    # per frame, in top/bottom order for a quad.
    if out["schemaVersion"] == 2:
        n = 2 if layout == "QUAD" else 1
    first, last = out["times"], out["verifiedTimes"]
    require(
        isinstance(first, list)
        and isinstance(last, list)
        and len(first) == n == len(last),
        "INVALID_SWEEP",
        ref,
    )
    a, b = [utc(x) for x in first], [utc(x) for x in last]
    if out["schemaVersion"] == 2 and n == 2:
        require(a[0] < a[1] and b[0] < b[1], "INVALID_SWEEP", ref)
    require(max(a) < min(b), "INVALID_SWEEP", ref)
    freshness = age(min(a), max(b), now)
    positions = [
        (row, col) for row, width in enumerate(widths, 1) for col in range(1, width + 1)
    ]
    require(
        isinstance(out["cells"], list) and len(out["cells"]) == len(positions),
        "INVALID_GRID",
        ref,
    )
    readings = []
    counts = {"occupied": 0, "empty": 0, "unknown": 0, "copied": 0}
    uncertain = False
    for cell, (row, col) in zip(out["cells"], positions):
        state = cell["state"]
        require(
            state in ("OCCUPIED", "EMPTY", "UNKNOWN")
            and number(cell["row"])
            and number(cell["column"])
            and (cell["row"], cell["column"]) == (row, col),
            "INVALID_CELL",
            ref,
        )
        counts[state.lower()] += 1
        copying = state == "OCCUPIED" and out["mode"] == "COPY"
        if not copying or cell.get("copy") == "NO_UPDATE":
            fields(cell, ["row", "column", "state"] + (["copy"] if copying else []))
            uncertain |= copying or state == "UNKNOWN"
            continue
        require(cell.get("copy") == "FRESH", "INVALID_COPY", ref)
        fields(
            cell,
            ["row", "column", "state", "copy", "itemClass", "rarity", "name"],
            ["stackSize", "stackLimit"] if kind == "stash" else [],
        )
        require(
            all(
                isinstance(cell[k], str) and 1 <= len(cell[k]) <= 80
                for k in ("name", "itemClass", "rarity")
            ),
            "INVALID_ITEM",
            ref,
        )
        entry = {k: cell[k] for k in ("row", "column", "name", "itemClass", "rarity")}
        if "stackSize" in cell or "stackLimit" in cell:
            require(
                number(cell.get("stackLimit"), 1, 9999999)
                and number(cell.get("stackSize"), 1, cell["stackLimit"]),
                "INVALID_STACK",
                ref,
            )
            entry.update(stackSize=cell["stackSize"], stackLimit=cell["stackLimit"])
        elif kind == "stash" and cell["itemClass"] in (
            "可堆疊通貨",
            "Stackable Currency",
        ):
            uncertain = True
        if material := gem(entry):
            entry["gem"] = material
        readings.append(entry)
        counts["copied"] += 1
    require(
        all(number(out[k], 0) and out[k] == v for k, v in counts.items())
        and out["result"] == ("PARTIAL" if uncertain else "COMPLETE"),
        "SCAN_COUNTS_MISMATCH",
        ref,
    )
    return kind, {
        "invocationId": ref,
        "source": report["actionId"],
        "layout": layout,
        "mode": out["mode"],
        "coverage": out["result"],
        "startedAt": min(first, key=utc),
        "verifiedAt": max(last, key=utc),
        "freshness": freshness,
        "counts": counts,
        "observations": readings,
    }


def screen_evidence(evidence, pid, now):
    fields(
        evidence,
        ["captureId", "capturedAt", "processId"],
        ["intelligence", "strengthCapacity", "uncut"],
    )
    require(
        number(evidence["processId"]) and evidence["processId"] == pid,
        "SCREEN_PROCESS_MISMATCH",
    )
    require(
        isinstance(evidence["captureId"], str)
        and re.fullmatch(r"cap_[A-Za-z0-9_.-]{1,96}", evidence["captureId"]),
        "INVALID_CAPTURE",
    )
    at = utc(evidence["capturedAt"])
    if "intelligence" in evidence:
        require(number(evidence["intelligence"], 0, 9999))
    if "strengthCapacity" in evidence:
        c = evidence["strengthCapacity"]
        fields(c, ["used", "limit"])
        require(number(c["limit"], 0, 999) and number(c["used"], 0, c["limit"]))
    if "uncut" in evidence:
        g = evidence["uncut"]
        fields(g, ["kind", "level", "location"])
        require(
            g["kind"] in ("skill", "support")
            and number(g["level"], 1, 20)
            and g["location"] in ("inventory", "stash")
        )
    return {
        **evidence,
        "source": "harness-screen-reading",
        "freshness": age(at, at, now),
    }


def compose(client, request):
    try:
        return _compose(client, request)
    except (KeyError, TypeError, IndexError, AttributeError) as exc:
        raise StateError("MALFORMED_EVIDENCE") from exc


def _compose(client, request):
    fields(request, ["selector"], ["build", "observation"])
    selector = request["selector"]
    require(
        isinstance(selector, dict)
        and selector
        and selector.keys() <= {"class", "characterRef", "name", "league"}
        and all(isinstance(x, str) and x.strip() for x in selector.values()),
        "INVALID_SELECTOR",
    )
    require(request.get("build") in (None, "ice-shot-act1"), "UNSUPPORTED_BUILD")
    _, skill = client.load(PROFILE_SELECTOR)
    require(
        skill["id"] == PROFILE and skill["version"] == PROFILE_VERSION,
        "UNSUPPORTED_PROFILE",
    )
    roster = client.invoke("list-characters", {}, PROFILE_SELECTOR)
    data = roster["result"]
    require(
        data["realm"] == "poe2" and data["source"] == "ggg.characters",
        "ROSTER_SOURCE_MISMATCH",
    )
    matches = [
        c for c in data["characters"] if all(c[k] == val for k, val in selector.items())
    ]
    require(
        len(matches) == 1, "AMBIGUOUS_CHARACTER" if matches else "CHARACTER_NOT_FOUND"
    )
    chosen = matches[0]
    subject = {
        "accountBinding": data["accountBinding"],
        "realm": "poe2",
        "league": chosen["league"],
        "characterRef": chosen["characterRef"],
    }
    observation = request.get("observation")
    if observation is not None:
        fields(
            observation,
            ["subject", "processId", "identity"],
            ["scans", "screens"],
        )
        require(
            observation["subject"] == subject and number(observation["processId"]),
            "SUBJECT_MISMATCH",
        )
        identity = observation["identity"]
        fields(
            identity,
            ["captureId", "capturedAt", "processId", "name", "league", "level"],
        )
        require(
            identity["name"] == chosen["name"]
            and identity["league"] == chosen["league"]
            and number(identity["level"]),
            "SCREEN_CHARACTER_MISMATCH",
        )
        screen_evidence(
            {k: identity[k] for k in ("captureId", "capturedAt", "processId")},
            observation["processId"],
            utc(identity["capturedAt"]),
        )
    profile = client.invoke(
        "get-profile",
        {"characterRef": chosen["characterRef"], "sections": ["equipment", "skills"]},
        PROFILE_SELECTOR,
    )
    result = profile["result"]
    require(
        result["source"] == "ggg.character"
        and all(data[k] == result[k] for k in ("accountBinding", "realm"))
        and all(
            chosen[k] == result["character"][k]
            for k in ("name", "league", "characterRef", "class")
        ),
        "SUBJECT_MISMATCH",
    )
    now = utc(result["fetchedAt"])
    state = {
        "id": CAPABILITY,
        "version": "1.0.0",
        "subject": subject,
        "character": result["character"],
        "profile": {
            "source": result["source"],
            "skill": PROFILE,
            "version": skill["version"],
            "fetchedAt": result["fetchedAt"],
            "rosterRequestId": roster["requestId"],
            "profileRequestId": profile["requestId"],
        },
        "equipment": result["sections"]["equipment"],
        "skills": result["sections"]["skills"],
        "inventory": None,
        "stash": [],
        "screens": [],
        "maxObservationAgeSeconds": MAX_AGE,
    }
    if observation is not None:
        scans, screens = observation.get("scans", []), observation.get("screens", [])
        require(
            isinstance(scans, list)
            and len(scans) <= 5
            and isinstance(screens, list)
            and len(screens) <= 8,
            "INVALID_OBSERVATION",
        )
        pid = observation["processId"]
        at = utc(identity["capturedAt"])
        require(
            identity["level"] == state["character"]["level"],
            "SCREEN_CHARACTER_MISMATCH",
        )
        state["identity"] = {
            "source": "harness-confirmed",
            "captureId": identity["captureId"],
            "capturedAt": identity["capturedAt"],
            "processId": pid,
            "freshness": age(at, at, now),
        }
        seen = set()
        for report in scans:
            kind, block = scan(report, pid, now)
            key = (kind, block["layout"] if kind == "stash" else None)
            require(key not in seen, "DUPLICATE_SCAN_SCOPE")
            require(block["invocationId"] not in seen, "DUPLICATE_INVOCATION")
            seen.add(block["invocationId"])
            seen.add(key)
            if kind == "inventory":
                state[kind] = block
            else:
                state[kind].append(block)
        for evidence in screens:
            block = screen_evidence(evidence, pid, now)
            for key in ("captureId", "intelligence", "strengthCapacity"):
                slot = block["captureId"] if key == "captureId" else key
                if key in block:
                    require(slot not in seen, "DUPLICATE_SCREEN_EVIDENCE")
                    seen.add(slot)
            state["screens"].append(block)
        if state["identity"]["freshness"] == "stale":
            for block in [state["inventory"], *state["stash"], *state["screens"]]:
                if block:
                    block["freshness"] = "stale"
    if request.get("build"):
        from poe2_ice_shot import compare

        state["build"] = compare(state)
    return state


if __name__ == "__main__":
    import http.client
    import os
    import sys

    from companion_client import Client, state_directory

    try:
        client = Client(os.environ["WINDOWS_AGENT_HTTP_ORIGIN"], state_directory())
        result = compose(client, read_input(sys.stdin.buffer))
        print(json.dumps(result, ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
    except (
        OSError,
        ValueError,
        KeyError,
        TypeError,
        http.client.HTTPException,
    ) as error:
        raise SystemExit(
            f"Companion configuration or transport failure ({type(error).__name__})"
        ) from None
