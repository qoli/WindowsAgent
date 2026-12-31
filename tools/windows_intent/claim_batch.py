"""Reserve a verified F9 batch once. This conveys no operation authority."""

import argparse
import json
import os
from pathlib import Path
import sys
import tempfile

from channel import ID, SFTP, batch_access, directory, require, safe_error
from preferences import for_batch, location


def claim(channel, bid, exe, last_id, revision):
    """Reserve the current batch once, after the player-facing frame review."""
    _, batch = batch_access(channel, bid, latest=True)
    last = batch["frames"][-1]
    require(
        batch["rule"]["id"] == exe and last["id"] == last_id,
        "changed_task_frame",
    )
    prefs = for_batch(exe)
    require(prefs["revision"] == revision, "changed_f9_agreement")
    require(prefs["enabled"] and prefs["markdown"], "inactive_f9_agreement")
    state = location(exe).parent.parent / "state" / "f9-claims"
    require(state.resolve() == state, "unsafe_claim_directory")
    state.mkdir(mode=0o700, parents=True, exist_ok=True)
    try:
        with (state / bid).open("xb") as handle:
            handle.write(last["sha256"].encode())
    except FileExistsError:
        raise ValueError("task_already_claimed") from None
    return {"batch": bid, "exe": exe, "claimed": True}


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument("--batch", required=True)
    parser.add_argument("--exe", required=True)
    parser.add_argument("--revision", required=True, type=int)
    parser.add_argument("--last", required=True, metavar="FRAME_ID")
    args = parser.parse_args()
    require(
        ID.fullmatch(args.batch) and ID.fullmatch(args.last), "invalid_task_request"
    )
    with (
        tempfile.TemporaryDirectory() as tmp,
        SFTP(directory(), Path(tmp)) as transport,
    ):
        return claim(transport, args.batch, args.exe, args.last, args.revision)


if __name__ == "__main__":
    try:
        print(json.dumps(main(), ensure_ascii=False))
    except Exception as exc:
        print(json.dumps({"error": safe_error(exc)}))
        sys.exit(1)
