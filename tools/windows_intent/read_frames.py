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
    directory,
    pc_path,
    require,
    safe_error,
)
from windows_companion.artifacts import atomic, verify


def read_frames(bid, requested=None, scratch=SCRATCH):
    require(
        ID.fullmatch(bid) and (requested is None or 0 < len(requested) <= 90),
        "invalid_batch",
    )
    folder = directory() if requested is None else pc_path(requested[0][0])[0]
    ids = []
    for filename, digest in requested or ():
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
            receipt, batch = batch_access(channel, bid)
            frames = batch["frames"]
            if requested is None:
                require(
                    "framesHash" in receipt and "osd" in receipt,
                    "missing_frame_manifest",
                )
                ids = [f["id"] for f in frames]
                require(
                    len(set(ids)) == len(ids) and all(ID.fullmatch(i) for i in ids),
                    "invalid_frame_request",
                )
                requested = [(None, f["sha256"]) for f in frames]
            require([f["id"] for f in frames] == ids, "wrong_frame_order")
            paths = []
            for f, (_, digest) in zip(frames, requested):
                require(
                    SHA.fullmatch(digest)
                    and f["sha256"] == digest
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
            final, current = batch_access(channel, bid)
            require(
                batch == current
                and all(
                    receipt.get(k) == final.get(k)
                    for k in ("clientId", "framesHash", "osd", "visualLog")
                ),
                "changed_batch",
            )
            exe = batch["rule"]["id"]
            prefs = for_batch(exe)
            return {
                "batch": bid,
                "image_paths": paths,
                "exe": exe,
                "preferences": {
                    "revision": prefs["revision"],
                    "active": bool(prefs["markdown"]),
                },
                "osd": receipt.get("osd"),
                "visualLog": receipt["visualLog"],
                "frames": [
                    {k: f.get(k) for k in ("width", "height", "cursor", "pressedMs")}
                    for f in frames
                ],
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
