"""Read only the requested F9 snapshots into the active Desktop turn."""

import argparse
import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

from preferences import for_batch
from channel import (
    ID,
    SHA,
    SCRATCH,
    SFTP,
    batch_access,
    pc_path,
    require,
    safe_error,
)
from windows_companion.artifacts import atomic, verify


def read_frames(bid, requested, scratch=SCRATCH):
    require(ID.fullmatch(bid) and 0 < len(requested) <= 90, "invalid_batch")
    folder, _ = pc_path(requested[0][0])
    ids = []
    for filename, digest in requested:
        parent, image = pc_path(filename)
        require(
            folder == parent and SHA.fullmatch(digest) and image not in ids,
            "invalid_frame_request",
        )
        ids.append(image)
    scratch.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(not scratch.is_symlink(), "unsafe_scratch")
    output = Path(tempfile.mkdtemp(prefix=f"view-{bid}-", dir=scratch))
    try:
        with SFTP(folder, output) as channel:
            _, batch = batch_access(channel, bid)
            frames = batch["frames"]
            require([f["id"] for f in frames] == ids, "wrong_frame_order")
            paths = []
            for f, (_, digest) in zip(frames, requested):
                require(
                    f["sha256"] == digest
                    and type(f["bytes"]) is int
                    and 0 < f["bytes"] <= 32 << 20
                    and type(f["width"]) is type(f["height"]) is int
                    and min(f["width"], f["height"]) > 0
                    and f["width"] * f["height"] <= 40_000_000,
                    "invalid_frame_metadata",
                )
                name = f["id"] + ".jpg"
                data = channel.get("F9/frames/" + name, f["bytes"])
                verify(f, data)
                path = output / name
                atomic(path, data)
                paths.append(str(path))
            _, current = batch_access(channel, bid)
            require(batch == current, "changed_batch")
            exe = batch["rule"]["id"]
            return {
                "batch": bid,
                "image_paths": paths,
                "exe": exe,
                "preferences": for_batch(exe),
            }
    except BaseException:
        shutil.rmtree(output)
        raise


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument("--batch", required=True)
    parser.add_argument(
        "--frame",
        action="append",
        nargs=2,
        required=True,
        metavar=("PC_PATH", "SHA256"),
    )
    args = parser.parse_args()
    return read_frames(args.batch, args.frame)


if __name__ == "__main__":
    try:
        print(json.dumps(main(), ensure_ascii=False))
    except Exception as exc:
        print(json.dumps({"error": safe_error(exc)}))
        sys.exit(1)
