"""Capture a character PNG and visible stash in one stream. Copy mode is explicit."""

import argparse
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
import poe2_checkpoint as checkpoints
import poe2_endgame as endgame
from poe2_currency import capture_bytes, fixed_slots
from poe2_rule import generation
from poe2_ui import check_catalog
from poe2_paths import config_dir, state_root
from poe2_evidence import StateError, age, fields, item_coverage, number, read_input, require, utc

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
    path = config_dir() / "controls.json"
    try:
        with path.open("rb") as config:
            bindings = read_input(config)
    except FileNotFoundError:
        return "CTRL"
    require(isinstance(bindings, dict), "SNAPSHOT_BINDING")
    modifier = bindings.get(host, "CTRL")
    require(modifier in ("CTRL", "WIN_AS_CTRL"), "SNAPSHOT_BINDING")
    return modifier


def invoke_clipboard(capture, on_character, *, guild=False, tiers=None, max_probes=128, checkpoint=None):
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
    inputs = {"expectedProcessId": pid, "modifier": copy_modifier()}
    if tiers is not None:
        require(not guild, "SNAPSHOT_TIERS")
        check_catalog(ACTION, rule, observed)
        inputs.update(tiers=tiers, maxProbes=max_probes)
    if guild:
        check_catalog(ACTION, rule, observed)
        inputs["stashKind"] = "GUILD"
    if not guild:
        inputs["clipboard"] = True
    hooks = {}
    if checkpoint:
        if tiers is None:
            check_catalog(ACTION, rule, observed)
        inputs["checkpoint"] = checkpoint.prepare(pid, rule, tiers, max_probes)
        hooks["on_accepted"] = checkpoint.accept

    def receive(event, ref):
        if event["type"] == "action.poe2.character-frame":
            on_character(event["payload"], ref)
        if checkpoint:
            checkpoint.event(event, ref)

    return stream.invoke(
        ACTION,
        inputs,
        reviewed_rule=rule,
        on_event=receive,
        **hooks,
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


def character_watcher(capture, checkpoint):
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

        if checkpoint:
            checkpoint.character(picture, evidence)
        return picture, evidence

    def finish(char, report):
        ref = report["invocationId"]
        require(
            frame is not None
            and evidence["invocationId"] == ref
            and evidence["generation"] == generation(report["ruleVersion"])
            and char == {**frame, "verifiedAt": char["verifiedAt"]}
            and utc(evidence["capturedAt"]) <= utc(char["verifiedAt"]),
            "SNAPSHOT_CHARACTER_WINDOW",
            ref,
        )
        return picture, evidence

    return on_character, finish


def snapshot(capture):
    from poe2_visible import observe, save, seal_stash
    capture_bytes(capture, "SNAPSHOT")
    at = utc(capture["created_at"])
    require(age(at, at, datetime.now(timezone.utc), 60) == "recent", "SNAPSHOT_STALE_CAPTURE")
    receive, finish = character_watcher(capture_native, None)

    def watch_sheet(opened, ref):
        picture, evidence = receive(opened, ref)
        require(generation(capture["rule"]) == evidence["generation"]
                and opened["processId"] == capture["foreground"]["process_id"],
                "SNAPSHOT_VISIBLE_BINDING", ref)

        def persist(folder):
            panel = save_image(folder, "character.png", picture, evidence)
            path = folder/"character.json"
            save(path, dict(panel, **opened, status="TITLE_VERIFIED"))
            print(f"Character observation: {path}", file=sys.stderr)
        return persist

    report, result, folder = observe("stash", capture, stream=stream, on_character=watch_sheet)
    ref = report["invocationId"]
    char = result.pop("characterImage")
    picture, evidence = finish(char, report)
    require(result["source"] == "VISIBLE_CONTENT" and char["processId"] == result["processId"]
            and generation(capture["rule"]) == evidence["generation"]
            and all(utc(char["verifiedAt"]) < utc(t["verifiedAt"]) for t in result["tabs"]),
            "SNAPSHOT_VISIBLE_BINDING", ref)
    stash = dict(result, verifiedAt=max((t["verifiedAt"] for t in result["tabs"]), key=utc),
                 currencyImage=None, invocationId=ref, ruleVersion=report["ruleVersion"])
    seal_stash(folder, stash)
    # Keep the same private, digest-checked handoff expected by player-state.
    handoff = Path(tempfile.mkdtemp(prefix="poe2-snapshot-"))
    save(handoff/"stash.json", stash)
    panel = save_image(handoff, "character.png", picture, evidence)
    return dict(characterImage=panel, stash=dict(stash, json_path=str(folder/"stash.json")))


def clipboard_snapshot(inputs, *, run=invoke_clipboard, capture=capture_native, checkpoint=None):
    on_character, finish = character_watcher(capture, checkpoint)
    options = {"checkpoint": checkpoint} if checkpoint else {}
    tiers = None
    # Also accept native capture metadata extended in place with the tier options.
    if isinstance(inputs, dict) and "foreground" in inputs and "tiers" in inputs:
        frame_inputs = dict(inputs)
        inputs = {k: frame_inputs.pop(k) for k in ("tiers", "maxProbes", "tab", "tabCount") if k in frame_inputs}
        inputs["capture"] = frame_inputs
    if isinstance(inputs, dict) and ("capture" in inputs or "tiers" in inputs or "maxProbes" in inputs):
        fields(inputs, ["capture", "tiers"], ["maxProbes", "tab", "tabCount"])
        tiers, budget = inputs["tiers"], inputs.get("maxProbes", 128)
        endgame.tier_scope(tiers, budget)
        if "tab" in inputs or "tabCount" in inputs:
            require("tab" in inputs and "tabCount" in inputs, "ENDGAME_SCOPE")
            spec = dict(layout="WAYSTONES", tab=inputs["tab"], tabCount=inputs["tabCount"],
                        groups=tiers, maxProbes=budget)
            return endgame.run(dict(capture=inputs["capture"], endgame=spec))
        report = run(inputs["capture"], on_character, tiers=tiers, max_probes=budget, **options)
    else:
        report = run(inputs, on_character, **options)
    if checkpoint:
        report = checkpoint.merge(report)
        if report is None:
            return {}
    ref = report["invocationId"]
    data = report["output"]
    fields(data, ["characterImage", "stash"])
    char, stash = data["characterImage"], data["stash"]
    picture, evidence = finish(char, report)
    tabs = stash["tabs"]
    require(
        stash.get("stashKind", "PERSONAL") == "PERSONAL"
        and stash["schemaVersion"] == 1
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
    if tiers is not None:
        coverage = []
        for tab in tabs:
            if tab["layout"] != "WAYSTONES":
                continue
            require("tierGroups" in tab, "SNAPSHOT_TIERS_MISSING", ref)
            counts = tab["sections"][0]["counts"]
            counters = [(g["row"] - 1) * 8 + g["column"] for g in tab["unresolved"] if g["reason"] == "COUNTER"]
            require(counters == [i for i, n in enumerate(counts, 1) if i not in tiers and n != 0],
                    "SNAPSHOT_TIER_COUNTERS", ref)
            scope = dict(tab=tab["index"], groups=tab["tierGroups"], counts=counts, items=tab["items"],
                         unresolved=[g for g in tab["unresolved"] if g["reason"] != "COUNTER"])
            summary = endgame.waystones(scope, tiers, budget, ref)
            require(tab["result"] == ("PARTIAL" if tab["unresolved"] else summary["result"]),
                    "SNAPSHOT_TIER_RESULT", ref)
            budget -= summary["probes"]
            coverage.append(summary)
        require(coverage, "SNAPSHOT_WAYSTONES_NOT_FOUND", ref)
        stash["waystoneCoverage"] = coverage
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
        json.dumps(stash, ensure_ascii=False, separators=(",", ":")) + "\n",
        encoding="utf-8",
    )
    return {"characterImage": character, "stash": {**stash, "json_path": str(path)}}


def guild_snapshot(capture, *, run=invoke_clipboard):
    """Archive guild contents without linking them to a character or personal budget."""
    def unexpected_character(frame, ref):
        raise StateError("GUILD_UNEXPECTED_CHARACTER", ref)

    report = run(capture, unexpected_character, guild=True)
    ref = report["invocationId"]
    fields(report["output"], ["stash"])
    stash = report["output"]["stash"]
    require(
        stash.get("stashKind") == "GUILD"
        and stash["schemaVersion"] == 1
        and stash["source"] == "resident-wgc"
        and stash["processId"] == capture["foreground"]["process_id"]
        and generation(report["ruleVersion"]) == generation(capture["rule"])
        and utc(capture["created_at"]) <= utc(stash["verifiedAt"])
        and stash["label"] is None
        and stash["currencyImage"] is None
        and stash["currencyTab"] is None,
        "GUILD_SNAPSHOT_SOURCE", ref,
    )
    tabs = stash["tabs"]
    require(
        1 <= len(tabs) == stash["tabCount"] <= 24
        and all(row["index"] == i for i, row in enumerate(tabs, 1))
        and all(
            row["layout"] in ("NORMAL", "QUAD", "UNSUPPORTED")
            and (row["result"] != "COMPLETE" or (
                row["layout"] != "UNSUPPORTED" and isinstance(row.get("items"), list)
            ))
            for row in tabs
        ),
        "GUILD_SNAPSHOT_COVERAGE", ref,
    )
    complete = all(row["result"] == "COMPLETE" for row in tabs)
    require(
        stash["result"] == ("COMPLETE" if complete else "PARTIAL"),
        "GUILD_SNAPSHOT_RESULTS", ref,
    )
    saved = dict(stash, invocationId=ref, ruleVersion=report["ruleVersion"],
                 itemCoverage=item_coverage(stash))
    root = state_root() / "guild_stash_scans"
    require(not root.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    prefix = utc(stash["verifiedAt"]).strftime("%Y%m%dT%H%M%SZ-")
    with tempfile.NamedTemporaryFile(dir=root, delete=False) as tmp:
        path = Path(tmp.name)
        try:
            tmp.write((json.dumps(saved, ensure_ascii=False, allow_nan=False) + "\n").encode())
            tmp.close()
            dest = root / (prefix + path.name + ".json")
            path.replace(dest)
        finally:
            path.unlink(missing_ok=True)
    return {"stash": {**saved, "json_path": str(dest)}}


def frame_input(data, *, native):
    # Only check request shape here. Source identity, freshness and digest
    # checks retain their own errors in the owning observation path.
    require(isinstance(data, dict) and "created_at" in data)
    fg, rule = data.get("foreground"), data.get("rule")
    require(isinstance(fg, dict) and {"executable_name", "process_id"} <= fg.keys())
    require(isinstance(rule, dict) and {"id", "status", "schemaVersion"} <= rule.keys())
    if native:
        require({"profile", "include_cursor", "width", "height", "sha256"} <= data.keys())
        path = data.get("png_path") or data.get("image_path")
        require(isinstance(path, str) and path)
    return data


def cli(argv, stdin):
    if len(argv) == 2 and argv[0] == "--index-names":
        from poe2_visible_names import build
        return build(argv[1])
    if argv == ["--visible-names"]:
        from poe2_visible_names import project
        return project(stdin)
    if len(argv) == 2 and argv[0] == "--visible" or argv == ["--visible", "shop", "--prices"]:
        from poe2_visible import ACTIONS, observe
        require(argv[1] in ACTIONS, "VISIBLE_TARGET")
        return observe(argv[1], frame_input(read_input(stdin), native=False), stream=stream, prices=len(argv) == 3)
    if argv[:1] == ["--resume-visible"]:
        from poe2_visible import observe
        require(len(argv) == 2 or (len(argv) == 4 and argv[2] == "--prior-run"), "VISIBLE_ARGUMENTS")
        capture = frame_input(read_input(stdin), native=True)
        capture_bytes(capture, "SNAPSHOT")
        at = utc(capture["created_at"])
        require(age(at, at, datetime.now(timezone.utc), 60) == "recent", "SNAPSHOT_STALE_CAPTURE")
        return observe("stash", capture, stream=stream, resume=argv[1], prior=argv[3] if len(argv)==4 else None)
    if argv == ["--guild"]:
        return guild_snapshot(read_input(stdin))
    parser = argparse.ArgumentParser(allow_abbrev=False)
    choice = parser.add_mutually_exclusive_group()
    for name in ("resume", "refresh", "status"):
        choice.add_argument("--" + name)
    parser.add_argument("--pages")
    parser.add_argument("--clipboard", action="store_true")
    args = parser.parse_args(argv)
    if args.status is not None:
        require(args.pages is None, "CHECKPOINT_ARGUMENTS")
        return {"checkpoint": checkpoints.load(args.status)}
    inputs = read_input(stdin)
    if not args.clipboard:
        require(isinstance(inputs, dict))
        require(not argv and not any(k in inputs for k in ("tiers", "tab", "tabCount", "maxProbes", "capture")),
                "SNAPSHOT_EXPLICIT_CLIPBOARD_REQUIRED")
        return snapshot(frame_input(inputs, native=True))
    if isinstance(inputs, dict) and ("tab" in inputs or "tabCount" in inputs):
        require(argv == ["--clipboard"], "CHECKPOINT_TARGETED")
        return clipboard_snapshot(inputs)
    pages = checkpoints.parse_pages(args.pages) if args.pages is not None else None
    require(args.refresh is None or pages, "CHECKPOINT_REFRESH_PAGES")
    parent = args.refresh if args.refresh is not None else args.resume
    if parent is not None:
        require(parent, "CHECKPOINT_ID")
    cp = checkpoints.Checkpoint(capture_native, pages, parent, args.refresh is not None)
    if cp.base and cp.base["tiers"] is not None and "tiers" not in inputs:
        inputs = dict(capture=inputs, tiers=cp.base["tiers"], maxProbes=cp.base["budget"])
    try:
        result = clipboard_snapshot(inputs, checkpoint=cp)
        cp.finish(result)
        return dict(result, checkpoint=cp.summary())
    except BaseException as error:
        cp.record["failure"] = error.detail if isinstance(error, StateError) else type(error).__name__
        cp.finish()
        raise


if __name__ == "__main__":
    try:
        print(json.dumps(cli(sys.argv[1:], sys.stdin.buffer), ensure_ascii=False))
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
