"""Package reviewed private screen/snapshot pairs for offline geometry tests."""
import argparse
import hashlib
import json
from pathlib import Path

import numpy as np
from PIL import Image

import replay


def occupied(image, size):
    pitch = 840 // size
    rgb = np.asarray(image).reshape(size, pitch, size, pitch, 3).transpose(0, 2, 1, 3, 4)
    inner = rgb[:, :, 4:-4, 4:-4]
    return ((np.ptp(inner, axis=-1) > 18).mean((2, 3)) > .12) | (inner.mean(-1).max((2, 3)) > 90)


def owners(rects, size):
    ids = np.zeros(size * size, dtype=int)
    for k, (i, w, h) in enumerate(sorted(rects), 1):
        ids[replay.cells(i, w, h, size)] = k
    return ids.reshape(size, size)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def build(pairs, destination):
    destination = destination.resolve()
    if destination.is_relative_to(Path(__file__).resolve().parents[2]):
        raise ValueError("Keep private data outside the checkout")
    pages, seen = [], set()
    for pair in pairs:
        source, snapshot = Path(pair["image"]), Path(pair["snapshot"])
        data = json.loads(snapshot.read_bytes())
        tab, = [t for t in data.get("stash", data)["tabs"] if t["index"] == pair["tab"]]
        size = replay.LAYOUTS[tab["layout"]]
        if tab["result"] != "COMPLETE" or tab["unresolved"]:
            raise ValueError("Incomplete reference")
        rects = replay.rectangles(tab["items"], size)
        with Image.open(source) as frame:
            if frame.size != (2560, 1440):
                raise ValueError("Expected native keyboard screenshot")
            image = frame.crop((22, 168, 862, 1008)).convert("RGB")
        if not np.array_equal(occupied(image, size), owners(rects, size) > 0):
            raise ValueError("Screen and reference occupancy disagree")
        key = hashlib.sha256(image.tobytes()).hexdigest()
        if key in seen:
            raise ValueError("Duplicate grid")
        seen.add(key)
        plan = tab["landingPlan"]
        pages.append((image, dict(group=tab["index"], size=size, pixels=key,
                                  source=digest(source), snapshot=digest(snapshot),
                                  reference=sorted(rects), model=plan["model"],
                                  saved=sorted(replay.rectangles(plan["points"], size, True)))))
    if not pages:
        raise ValueError("No reviewed pairs")
    destination.mkdir(mode=0o700, exist_ok=False)
    for image, page in pages:
        image.save(destination / (page["pixels"] + ".png"))
    (destination / "index.json").write_text(json.dumps([p for _, p in pages], indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pairs", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    build(json.loads(args.pairs.read_bytes()), args.destination)
