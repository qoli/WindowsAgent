"""Scoped observation tools for one ongoing F9 answer, in its own Desktop turn."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

from channel import (
    ID,
    CLIENT,
    SFTP,
    batch_access,
    directory,
    require,
    safe_error,
    decode,
)
from windows_companion.artifacts import atomic, get, locked, put
from windows_companion.frame import current_frame

STATE = Path.home() / ".local/state/windowsagent/f9-observation"
SCRIPT = Path(__file__).with_name("timeline.ps1")
RUN = re.compile("evr_[a-f0-9]{32}")
SESSION = re.compile("vlogsession_[a-f0-9]{32}")


def now_ms():
    return time.time_ns() // 1000000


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


def observe(root, folder, bid, *, seconds=None, mode="next"):
    require(ID.fullmatch(bid), "invalid_batch")
    path = root / (bid + ".json")
    with locked(root):
        with SFTP(folder, root) as channel:
            receipt, batch = batch_access(channel, bid, followup=True)
        if seconds is not None:
            require(1 <= seconds <= 3600, "duration_out_of_range")
            require(not path.exists(), "already_requested")
            require(0 <= now_ms() - receipt["sentMs"] <= 150000, "late_start")
            # Never start twice, even if the first timeline request loses its reply.
            record = {"client": receipt["clientId"], "observations": []}
            put(path, record)
        else:
            require(path.is_file() and not path.is_symlink(), "no_watch")
            record = get(path)
            require(
                record["client"] == receipt["clientId"] and record.get("watch"),
                "watch_identity_changed",
            )
        watch = record.get("watch")
        d = timeline(batch, seconds, watch, wait=mode == "next")
        saved = {k: d[k] for k in ("runId", "sessionId", "fromMs", "untilMs", "cursor")}
        saved["created"] = watch["created"] if watch else d["created"]
        d["created"] = saved["created"]
        record["watch"] = saved
        d["remainingMs"] = max(0, d["untilMs"] - now_ms())
        data = None
        if (
            mode in ("frame", "next")
            and d["remainingMs"]
            and d["state"] == "recording"
            and (mode == "frame" or d["events"])
        ):
            f, data, metadata = current_frame(root)
            require(
                d["fromMs"] <= f["observedMs"] < d["untilMs"], "frame_outside_watch"
            )
            dest = root / (f["id"] + ".jpg")
            record["observations"].append(f)
            d.update(
                metadata, image_path=str(dest), width=f["width"], height=f["height"]
            )
        previous, retained = record["observations"][:-3], record["observations"][-3:]
        with SFTP(folder, root) as channel:
            current, current_batch = batch_access(channel, bid, followup=True)
            require(
                current["clientId"] == receipt["clientId"] and current_batch == batch,
                "superseded",
            )
            if data is not None:
                atomic(dest, data)
                channel.watch_file(bid + "-" + dest.name, data)
            if data is not None or seconds is not None:
                # Optional follow-up references are for local geometric checks.
                # Only the Remote turn can publish an answer or a layout.
                manifest = dict(
                    batch=bid, fromMs=d["fromMs"], untilMs=d["untilMs"], frames=retained
                )
                channel.watch_file(bid + ".json", json.dumps(manifest).encode())
            record["observations"] = retained
            put(path, record)
            for ref in previous:
                require(ID.fullmatch(ref["id"]), "invalid_reference")
                channel.remove_reference(bid, ref["id"])
                (root / (ref["id"] + ".jpg")).unlink(missing_ok=True)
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
    STATE.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(
        not STATE.is_symlink() and not STATE.stat().st_mode & 0o077,
        "private_directory_required",
    )
    return observe(STATE, directory(), a.batch, seconds=a.start, mode=a.mode or "start")


if __name__ == "__main__":
    try:
        print(json.dumps(main(), ensure_ascii=False))
    except Exception as exc:
        print(json.dumps({"error": safe_error(exc)}))
        sys.exit(1)
