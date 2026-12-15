"""Capture a character PNG, a stash index and a fixed-slot currency PNG in one run."""

import hashlib
import io
import json
import os
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from http.client import HTTPException
from pathlib import Path
from urllib.parse import urlsplit

from PIL import Image

import windowsagent_client as agent
import poe2_stream as stream
from poe2_currency import capture_bytes, fixed_slots
from poe2_rule import generation
from poe2_evidence import StateError, age, fields, number, read_input, require, utc

ACTION = "poe2/snapshot"
RULE, RUNTIME = stream.RULE, stream.RUNTIME


def capture_native(folder):
    args = ["--profile", "native-png", "--no-cursor", "--output-dir", str(folder)]
    helper = os.environ.get("WINDOWS_AGENT_CAPTURE_HELPER")
    if helper:
        cmd = [sys.executable, helper, "--json", "--no-auto-restart", *args]
    else:
        cmd = [str(Path(agent.__file__).with_name("capture.sh")), *args]
    result = subprocess.run(cmd, capture_output=True, timeout=30)
    if result.returncode:
        raise agent.ClientError(
            (result.stderr or result.stdout).decode(errors="replace")
        )
    return json.loads(result.stdout)


def character_callback(on_character):
    def receive(event, ref):
        if event["type"] == "action.poe2.character-frame":
            on_character(event["payload"], ref)

    return receive


def watch(lines, ref, after, on_character):
    return stream.watch(ACTION, lines, ref, after, character_callback(on_character))


def copy_modifier():
    """The copy binding belongs to the configured PC, across characters."""
    host = urlsplit(
        agent.normalize_base_url(os.environ["WINDOWS_AGENT_HTTP_ORIGIN"])
    ).hostname
    root = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    path = root / "windowsagent" / "poe2" / "controls.json"
    try:
        with path.open("rb") as config:
            bindings = read_input(config)
    except FileNotFoundError:
        return "CTRL"
    require(isinstance(bindings, dict), "SNAPSHOT_BINDING")
    modifier = bindings.get(host, "CTRL")
    require(modifier in ("CTRL", "WIN_AS_CTRL"), "SNAPSHOT_BINDING")
    return modifier


def invoke(capture, on_character):
    # Only forward the PID and copy binding. No capture, path or PC identity
    # belongs in the public Action inputs.
    require(isinstance(capture, dict) and "foreground" in capture and "rule" in capture)
    capture_bytes(capture, "SNAPSHOT")
    pid, rule = capture["foreground"]["process_id"], capture["rule"]
    require(number(pid) and rule.get("schemaVersion") == 7, "SNAPSHOT_FOREGROUND")
    observed = utc(capture["created_at"])
    require(
        age(observed, observed, datetime.now(timezone.utc), 60) == "recent",
        "SNAPSHOT_STALE_CAPTURE",
    )
    return stream.invoke(
        ACTION,
        {"expectedProcessId": pid, "modifier": copy_modifier()},
        reviewed_rule=rule,
        on_event=character_callback(on_character),
    )


def character_image(meta, frame, ref):
    raw = capture_bytes(meta, "CHARACTER")
    require(
        frame["processId"] == meta["foreground"]["process_id"]
        and frame["source"] == "resident-wgc"
        and frame["crop"] == {"left": 0, "top": 0, "width": 888, "height": 1148}
        and utc(frame["openedAt"]) <= utc(meta["created_at"]),
        "SNAPSHOT_CHARACTER_SOURCE",
        ref,
    )
    with Image.open(io.BytesIO(raw), formats=["PNG"]) as source:
        require(source.size == (2560, 1440), "SNAPSHOT_DIMENSIONS", ref)
        panel = source.crop((0, 0, 888, 1148)).convert("RGB")

    # Reject an unrelated frame even if POE2 kept focus throughout the hold.
    def dark(x, y):
        return sum(panel.getpixel((i, y))[0] < 90 for i in range(x, x + 21))

    require(
        dark(418, 90) >= 17
        and dark(418, 102) >= 17
        and dark(449, 105) < 7
        and sum(
            r >= 190 and r - b >= 24
            for r, _, b in panel.crop((396, 76, 492, 78)).getdata()
        )
        >= 150,
        "SNAPSHOT_CHARACTER_TITLE",
        ref,
    )
    return panel


def save_image(folder, filename, picture, info):
    path = folder / filename
    picture.save(path, format="PNG")
    return {
        **info,
        "image_path": str(path),
        "sha256": hashlib.sha256(path.read_bytes()).hexdigest(),
    }


def snapshot(inputs, *, run=invoke, capture=capture_native):
    frame = None
    picture = None
    evidence = None

    def on_character(opened, ref):
        nonlocal frame, picture, evidence
        require(frame is None, "SNAPSHOT_DUPLICATE_FRAME", ref)
        with tempfile.TemporaryDirectory(prefix="poe2-frame-") as folder:
            meta = capture(folder)
            picture = character_image(meta, opened, ref)
        frame = opened
        evidence = {
            "generation": generation(meta["rule"]),
            "captureId": meta["id"],
            "capturedAt": meta["created_at"],
            "invocationId": ref,
        }

    report = run(inputs, on_character)
    ref = report["invocationId"]
    data = report["output"]
    fields(data, ["characterImage", "stash"])
    char, stash = data["characterImage"], data["stash"]
    require(
        frame is not None
        and evidence["invocationId"] == ref
        and evidence["generation"] == generation(report["ruleVersion"])
        and char == {**frame, "verifiedAt": char["verifiedAt"]}
        and utc(evidence["capturedAt"]) <= utc(char["verifiedAt"]),
        "SNAPSHOT_CHARACTER_WINDOW",
        ref,
    )
    tabs = stash["tabs"]
    require(
        stash["schemaVersion"] == 1
        and stash["source"] == "resident-wgc"
        and char["processId"] == stash["processId"]
        and utc(char["verifiedAt"]) < utc(stash["verifiedAt"])
        and 1 <= len(tabs) == stash["tabCount"] <= 24
        and all(row["index"] == i for i, row in enumerate(tabs, 1)),
        "SNAPSHOT_COVERAGE",
        ref,
    )
    desc, index = stash["currencyImage"], stash["currencyTab"]
    currency_tabs = [row["index"] for row in tabs if row["layout"] == "CURRENCY"]
    complete = desc is not None and all(
        row["result"] == ("IMAGE" if row["layout"] == "CURRENCY" else "COMPLETE")
        for row in tabs
    )
    require(
        stash["result"] == ("COMPLETE" if complete else "PARTIAL"),
        "SNAPSHOT_TAB_RESULTS",
        ref,
    )
    if desc is None:
        require(index is None and not currency_tabs, "SNAPSHOT_NO_IMAGE", ref)
    else:
        require(
            desc["processId"] == stash["processId"]
            and desc["hud"] == "KEYBOARD"
            and currency_tabs == [index]
            and tabs[index - 1]["result"] == "IMAGE",
            "SNAPSHOT_IMAGE_SOURCE",
            ref,
        )
        with tempfile.TemporaryDirectory(prefix="poe2-frame-") as folder:
            meta = capture(folder)
            raw = capture_bytes(meta)
            require(
                generation(meta["rule"]) == evidence["generation"]
                and utc(stash["verifiedAt"]) <= utc(meta["created_at"]),
                "SNAPSHOT_FRAME_ORDER",
                ref,
            )
            image, info = fixed_slots(meta, raw, desc, ref, ACTION, capture_after=True)
    # A private directory per invocation. Only the two verified crops survive.
    folder = Path(tempfile.mkdtemp(prefix="poe2-snapshot-"))
    character = save_image(folder, "character.png", picture, evidence)
    stash = {**stash, "invocationId": ref, "ruleVersion": report["ruleVersion"]}
    if desc is not None:
        stash["currencyImage"] = save_image(folder, "currency.png", image, info)
    path = folder / "stash.json"
    path.write_text(
        json.dumps(stash, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    return {"characterImage": character, "stash": {**stash, "json_path": str(path)}}


if __name__ == "__main__":
    try:
        print(json.dumps(snapshot(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (
        agent.ClientError,
        HTTPException,
        OSError,
        subprocess.TimeoutExpired,
        ValueError,
        KeyError,
        TypeError,
    ) as error:
        sys.exit(f"Snapshot handoff failed: {error}")
