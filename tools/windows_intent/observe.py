"""Scoped observation tools for one ongoing F9 answer, in its own Desktop turn."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

from inbox import (
    ID,
    STATE,
    atomic,
    decode,
    get,
    for_batch,
    load_profile,
    locked,
    matches,
    put,
    receipt,
    require,
    latest_batch,
)
from windows_companion.frame import current_frame
from receiver import current_session, error_code
from transport import CLIENT

SCRIPT = Path(__file__).with_name("timeline.ps1")
RUN = re.compile("evr_[a-f0-9]{32}")
SESSION = re.compile("vlogsession_[a-f0-9]{32}")


def now_ms():
    return time.time_ns() // 1000000


def check_access(root, p, bid):
    # Binding is immutable after F9. Do not route a later window or process.
    require(os.environ.get("CODEX_THREAD_ID") == p["threadId"], "wrong_desktop_thread")
    lease = current_session(root)
    require(
        lease and lease["route"] == p["route"] and lease["threadId"] == p["threadId"],
        "inactive_router",
    )
    r = get(receipt(root, bid))
    require(
        r["state"] == "sent" and r["threadId"] == p["threadId"] and "osd" not in r,
        "closed_answer",
    )
    b = latest_batch(root)
    require(b and matches(b, p) and b["id"] == bid, "superseded")
    return r, b


def timeline(batch, seconds=None, watch=None, wait=False):
    fields = {"RuleId": batch["rule"]["id"], "Generation": batch["rule"]["generation"]}
    if seconds is not None:
        require(
            type(seconds) is int and 1 <= seconds <= 3600 and not watch,
            "duration_out_of_range",
        )
        fields["Seconds"] = seconds
    else:
        require(
            watch
            and RUN.fullmatch(watch["runId"])
            and SESSION.fullmatch(watch["sessionId"]),
            "no_watch",
        )
        fields.update(
            RunId=watch["runId"],
            SessionId=watch["sessionId"],
            FromMs=watch["fromMs"],
            UntilMs=watch["untilMs"],
            After=watch["cursor"],
        )
    args = [
        str(CLIENT.with_name("ps1.sh")),
        str(SCRIPT.resolve()),
        "--execution-timeout",
        "26",
    ]
    for key, value in fields.items():
        args.extend(["--arg=-" + key, "--arg=" + str(value)])
    if wait:
        args.append("--arg=-WaitForIndex")
    output = subprocess.check_output(args, timeout=45).decode()
    d = decode(output[output.index("{") :])
    require(d["state"] == "COMPLETED", "timeline_execution_failed")
    out = d["output"]
    if out["exitCode"] != 0:
        msg = out["stderr"]["text"]
        # No raw stack, paths, token material or web response in an Agent prompt.
        reason = next(
            (
                e
                for e in (
                    "visual_log_unavailable",
                    "evidence_not_active",
                    "source_rule_mismatch",
                    "invalid_duration",
                    "invalid_watch_identity",
                    "visual_session_changed",
                    "watch_identity_changed",
                    "source_unhealthy",
                    "invalid_local_token",
                )
                if e in msg
            ),
            None,
        )
        raise ValueError(reason or "timeline_failed")
    data = decode(out["stdout"]["text"])
    require(
        RUN.fullmatch(data["runId"])
        and SESSION.fullmatch(data["sessionId"])
        and data["state"]
        in {"recording", "starting", "stopping", "completed", "failed"}
        and type(data["untilMs"]) is int
        and type(data["fromMs"]) is int
        and 0 < data["untilMs"] - data["fromMs"] <= 3600000
        and type(data["cursor"]) is int
        and data["cursor"] >= 0,
        "invalid_timeline",
    )
    if watch:
        require(
            all(
                data[k] == watch[k] for k in ("runId", "sessionId", "fromMs", "untilMs")
            )
            and data["cursor"] >= watch["cursor"],
            "timeline_replaced",
        )
    else:
        require(
            data["untilMs"] - data["fromMs"] <= seconds * 1000, "unexpected_duration"
        )
    data["invocationId"] = d["invocationId"]
    return data


def observe(root, p, bid, *, seconds=None, mode="next"):
    path = receipt(root, bid)
    with locked(root):
        r, batch = check_access(root, p, bid)
        watch = r.get("watch")
        if seconds is not None:
            require(1 <= seconds <= 3600, "duration_out_of_range")
            require("watchRequestedMs" not in r, "already_requested")
            require(for_batch(batch, p).get("visualLog", False), "watch_not_enabled")
            require(0 <= now_ms() - r["sentAt"] * 1000 <= 150000, "late_start")
            # A lost response is never a reason to start the recorder twice.
            put(path, {**r, "watchRequestedMs": now_ms()})
        else:
            require(watch, "no_watch")
    d = timeline(batch, seconds, watch, wait=mode == "next")
    saved = {
        k: d[k]
        for k in (
            "runId",
            "sessionId",
            "fromMs",
            "untilMs",
            "cursor",
            "state",
            "endsAt",
            "frames",
            "gaps",
            "tapFailures",
        )
    }
    saved["created"] = watch["created"] if watch else d["created"]
    d["created"] = saved["created"]
    with locked(root):
        r, _ = check_access(root, p, bid)
        put(path, {**r, "watch": saved})
    d["remainingMs"] = max(0, d["untilMs"] - now_ms())
    if (
        mode == "status"
        or not d["remainingMs"]
        or d["state"] != "recording"
        or (mode == "next" and not d["events"])
    ):
        return d
    if mode in ("frame", "next"):
        f, data, metadata = current_frame(root)
        require(d["fromMs"] <= f["observedMs"] < d["untilMs"], "frame_outside_watch")
        with locked(root):
            r, _ = check_access(root, p, bid)
            folder = root / "observed"
            folder.mkdir(exist_ok=True, mode=0o700)
            require(not folder.is_symlink(), "invalid_watch_folder")
            dest = folder / (f["id"] + ".jpg")
            atomic(dest, data)
            # The Desktop stream and the next WGC read progress independently.
            # Keep a bounded window until the renderer consumes each exact image.
            history = [*r.get("observations", []), f]
            put(path, {**r, "observations": history[-3:]})
            for previous in history[:-3]:
                require(ID.fullmatch(previous["id"]), "invalid_reference")
                (folder / (previous["id"] + ".jpg")).unlink(missing_ok=True)
        d.update(metadata, image_path=str(dest), width=f["width"], height=f["height"])
    return d


def main():
    os.umask(0o077)
    ap = argparse.ArgumentParser()
    ap.add_argument("--batch", required=True)
    command = ap.add_mutually_exclusive_group(required=True)
    command.add_argument("--start", type=int, metavar="SECONDS")
    for name in ("next", "status", "frame"):
        command.add_argument("--" + name, dest="mode", action="store_const", const=name)
    a = ap.parse_args()
    return observe(
        STATE, load_profile(), a.batch, seconds=a.start, mode=a.mode or "start"
    )


if __name__ == "__main__":
    try:
        print(json.dumps(main(), ensure_ascii=False))
    except Exception as exc:
        print(json.dumps({"error": error_code(exc)}))
        sys.exit(1)
