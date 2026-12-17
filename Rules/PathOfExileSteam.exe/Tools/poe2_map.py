"""Persistent, chapter-scoped planning evidence. Only refresh() can move the pointer."""

import hashlib
import json
import os
from pathlib import Path
import re
import sys
import tempfile
from datetime import datetime, timezone

from poe2_paths import state_root
from poe2_evidence import StateError, fields, number, read_input, require, utc

ACTION = "poe2/map-waypoints"
RULE = "PathOfExileSteam.exe"
RUNTIME = "windows-streaming-action-v1"
COUNTS = {1: 21, 2: 23, 3: 16, 4: 11}
STATES = ("AVAILABLE", "WALK_FROM_NEIGHBOR", "UNSUPPORTED", "UNKNOWN")


def cache_file(chapter):
    require(number(chapter, 1, 4), "MAP_CHAPTER")
    profile = os.environ.get("POE2_MAP_PROFILE", "default")
    require(re.fullmatch(r"[A-Za-z0-9_-]{1,64}", profile), "MAP_PROFILE")
    root = state_root() / "map-waypoints/v1"
    return root / profile / f"chapter-{chapter}.json"


def validate(report, chapter):
    """Check completion and coverage before publishing or consuming a chapter."""
    require(
        isinstance(report, dict)
        and report.get("state") == "COMPLETED"
        and report.get("actionId") == ACTION
        and report.get("ruleId") == RULE
        and report.get("runtime") == RUNTIME
        and not report.get("error")
        and not report.get("errorCode")
        and re.fullmatch(r"act_[a-zA-Z0-9_-]{1,80}", report["invocationId"])
        and re.fullmatch(r"[a-f0-9]{64}", report["ruleVersion"]["generation"]),
        "MAP_REPORT",
    )
    data = report["output"]
    fields(
        data,
        [
            "chapter",
            "processId",
            "resolution",
            "provider",
            "capturedAt",
            "waypoints",
            "availableSlots",
            "walkSlots",
            "summary",
        ],
    )
    points = data["waypoints"]
    require(
        number(data["chapter"], 1, 4)
        and data["chapter"] == chapter
        and data["resolution"] == [2560, 1440]
        and data["provider"] == "DirectML"
        and number(data["processId"])
        and isinstance(points, list)
        and len(points) == COUNTS[chapter],
        "MAP_COVERAGE",
    )
    groups = {state: [] for state in STATES}
    positions = set()
    for slot, point in enumerate(points, 1):
        state = point["availability"]
        require(
            number(point["slot"])
            and point["slot"] == slot
            and point["icon"]
            in ("round", "cave", "empty", "town", "question", "shield")
            and state in groups
            and number(point["x"], 0, 2559)
            and number(point["y"], 0, 1439)
            and type(point["blueCore"]) is bool
            and type(point["blueRing"]) is bool
            and isinstance(point["name"], str)
            and len(point["name"]) <= 128
            and (point["icon"] == "shield") == (state == "UNSUPPORTED"),
            "MAP_POINT",
        )
        positions.add((point["x"], point["y"]))
        groups[state].append(slot)
        if state == "WALK_FROM_NEIGHBOR":
            require(not point["blueCore"] and not point["footer"], "MAP_WALK_EVIDENCE")
        if state == "AVAILABLE":
            require(
                point["name"]
                and point["footer"] == "點擊以移動至" + point["name"]
                and (
                    point["blueCore"] or point["icon"] == "town" and point["blueRing"]
                ),
                "MAP_TRAVEL_EVIDENCE",
            )
    require(
        len(positions) == len(points)
        and data["availableSlots"] == groups["AVAILABLE"]
        and data["walkSlots"] == groups["WALK_FROM_NEIGHBOR"]
        and data["summary"] == {k: len(v) for k, v in groups.items()},
        "MAP_SUMMARY",
    )
    return utc(data["capturedAt"])


def publish(report, chapter):
    """Atomic replacement of one complete observation. Failures leave the old file."""
    import fcntl

    stamp = validate(report, chapter)
    path = cache_file(chapter)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with (path.parent / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if path.exists():
            try:
                old = load(chapter)
            except StateError as exc:
                if str(exc) != "MAP_CACHE_INVALID":
                    raise
            else:
                require(stamp >= utc(old["output"]["capturedAt"]), "MAP_OLDER_RESULT")
        with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as tmp:
            name = Path(tmp.name)
            try:
                tmp.write(
                    json.dumps(report, ensure_ascii=False, allow_nan=False).encode()
                )
                tmp.flush()
                os.fsync(tmp.fileno())
                os.replace(name, path)
            finally:
                name.unlink(missing_ok=True)


def load(chapter):
    path = cache_file(chapter)
    try:
        with path.open("rb") as f:
            report = read_input(f)
        validate(report, chapter)
        return report
    except FileNotFoundError:
        return None
    except (KeyError, TypeError, ValueError, StateError) as exc:
        raise StateError("MAP_CACHE_INVALID") from exc


def snapshot(report, source):
    # Never turn the captured PID or old cursor into authority for a new operation.
    data = dict(report["output"])
    data.pop("processId")
    return dict(
        source=source,
        invocationId=report["invocationId"],
        generation=report["ruleVersion"]["generation"],
        **data,
    )


def discover(chapter=None):
    """Local only. Neither a miss nor an old timestamp authorizes a live scan."""
    if chapter is None:
        return [discover(i) for i in COUNTS]
    report = load(chapter)
    if report is None:
        return dict(chapter=chapter, source="CACHE_MISS")
    return snapshot(report, "CACHE")


def visible_chapter(image):
    """Recognize the native travel header and active tab on the supplied frame."""
    if image.size != (2560, 1440):
        return None

    def mean(x, y, w, h):
        from PIL import ImageStat

        return ImageStat.Stat(image.crop((x, y, x + w, y + h))).mean[:3]

    for x, w in [(1136, 76), (1352, 64)]:
        r, g, b = mean(x, 32, w, 16)
        if (r + g + b) / 3 < 165 or r - b < 48:
            return None
    active = []
    for i, x in enumerate([1076, 1188, 1296, 1404], 1):
        r, _, b = mean(x, 80, 80, 28)
        if r - b >= 25:
            active.append(i)
    return active[0] if len(active) == 1 else None


def refresh(chapter, capture, *, check=None):
    """Explicit live request. Require fresh reviewed metadata and a matching catalog."""
    from PIL import Image
    import io
    import poe2_stream as stream
    import windowsagent_client as agent
    from poe2_rule import generation

    cache_file(chapter)
    rule, fg = capture["rule"], capture["foreground"]
    gen = generation(rule)
    route = f"/v3/rules/{RULE}/actions"
    pid = fg["process_id"]
    require(
        rule["id"] == fg["executable_name"] == RULE
        and number(pid)
        and rule["status"] == "matched"
        and rule["schemaVersion"] == 7
        and rule["actions"]["url"] == route
        and capture["profile"] in ("native-jpeg", "native-png")
        and (capture["width"], capture["height"]) == (2560, 1440),
        "MAP_CAPTURE",
    )
    raw = Path(capture.get("png_path") or capture["image_path"]).read_bytes()
    require(hashlib.sha256(raw).hexdigest() == capture["sha256"], "MAP_CAPTURE_DIGEST")
    with Image.open(io.BytesIO(raw)) as image:
        require(visible_chapter(image.convert("RGB")) == chapter, "MAP_WRONG_CHAPTER")
    client, origin = stream.connection()
    with agent.request(client, "GET", origin + route, 5, "map catalog") as response:
        catalog = agent.read_json(response, "map catalog")
    require(
        catalog["ruleId"] == RULE
        and catalog["generation"] == gen
        and any(
            entry["id"] == ACTION
            and entry["ruleId"] == RULE
            and entry["runtime"] == RUNTIME
            and entry["execution"]["completion"] == "stream"
            and entry["invocation"]["actionApi"] is True
            for entry in catalog["actions"]
        ),
        "MAP_CATALOG",
    )
    created = utc(capture["created_at"])
    require(
        -2 <= (datetime.now(timezone.utc) - created).total_seconds() <= 5,
        "MAP_STALE_CAPTURE",
    )

    def progress(event, ref):
        if check:
            check()
        if event["type"] == "action.poe2.map-waypoints":
            require(event["payload"]["chapter"] == chapter, "MAP_CHAPTER_CHANGED", ref)

    if check:
        check()
    report = stream.invoke(
        ACTION,
        {"expectedProcessId": pid},
        reviewed_rule=rule,
        on_event=progress,
        map_refresh=True,
    )
    if check:
        check()
    require(
        validate(report, chapter) >= created
        and report["output"]["processId"] == pid
        and report["ruleVersion"]["generation"] == gen,
        "MAP_IDENTITY",
    )
    publish(report, chapter)
    return snapshot(report, "REFRESH")


def main():
    request = read_input(sys.stdin.buffer)
    if sys.argv[1:] == ["map-refresh"]:
        fields(request, ["chapter", "capture"])
        import windowsagent_client as agent

        try:
            return refresh(request["chapter"], request["capture"])
        except agent.ClientError as exc:
            print(str(exc), file=sys.stderr)
            raise StateError("MAP_REFRESH_FAILED") from exc
    require(sys.argv[1:] == ["map"], "MAP_MODE")
    fields(request, [], ["chapter"])
    require("chapter" not in request or number(request["chapter"], 1, 4), "MAP_CHAPTER")
    return discover(**request)


if __name__ == "__main__":
    try:
        print(json.dumps(main(), ensure_ascii=False))
    except (StateError, KeyError, TypeError, ValueError, OSError) as exc:
        print(
            json.dumps(getattr(exc, "detail", {"code": "MAP_REQUEST_FAILED"})),
            file=sys.stderr,
        )
        sys.exit(1)
