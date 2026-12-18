"""Offline two-corner probe on 840px private stash grids. No game access."""
import argparse
from collections import Counter
import json
from pathlib import Path

import numpy as np
from PIL import Image


def quad_hover_point(column, row):
    """Native cursor hotspot for one-based QUAD cells, for hover only."""
    if not (1 <= column <= 24 and 1 <= row <= 24):
        raise ValueError("Outside QUAD grid")
    return 22 + (column - 1)*35 + 5, 168 + (row - 1)*35 + 30


def patches(image, size, shape):
    """Return per-cell TL, TR, BL, BR highlight fractions."""
    if image.size != (840, 840) or size not in (12, 24):
        raise ValueError("Expected a native NORMAL or QUAD grid")
    p = 840 // size
    y, x = np.indices((p, p))
    near, far = np.minimum(x, y), np.maximum(x, y)
    if shape == "square":
        mask = (near >= round(.05*p)) & (far < round(.20*p))
    elif shape == "elbow":
        mask = (near >= round(.03*p)) & (near < round(.09*p)) & (far < round(.40*p))
    elif shape == "inset":
        mask = (near >= 2) & (near < 2 + round(.06*p)) & (far < round(.40*p))
    else:
        raise ValueError(shape)
    cells = np.asarray(image.convert("RGB")).reshape(size, p, size, p, 3).transpose(0, 2, 1, 3, 4)
    results = []
    for dy in (1, -1):
        for dx in (1, -1):
            r, g, b = np.moveaxis(cells[:, :, mask[::dy, ::dx]], -1, 0)
            results.append(((r < 25) & (b < 25) & (g >= 42) & (g <= 90)).mean(-1))
    return np.stack(results, -1)


def corners(scores, threshold=.25):
    # Only the inward quadrant may be green. Missing quadrants lie off-grid.
    size = len(scores)
    tl, br = set(), set()
    for y in range(size+1):
        for x in range(size+1):
            nw = scores[y-1, x-1, 3] if x and y else 0
            ne = scores[y-1, x, 2] if y and x < size else 0
            sw = scores[y, x-1, 1] if x and y < size else 0
            se = scores[y, x, 0] if x < size and y < size else 0
            if max(ne, sw) >= .10:
                continue
            if se >= threshold and nw < .10:
                tl.add((x, y))
            if nw >= threshold and se < .10:
                br.add((x, y))
    return tl, br


def probe(pair, col, row):
    # Search at most eight possible origins and eight opposite corners.
    tl, br = pair
    hits = []
    for x, y in tl:
        if not (x <= col < x+2 and y <= row < y+4):
            continue
        for right, bottom in br:
            if col < right <= x+2 and row < bottom <= y+4:
                hits.append((x, y, right-x, bottom-y))
    return hits[0] if len(hits) == 1 else None


def run(folder, shape, threshold=.25, shift=(0, 0), half=False):
    report = {}
    for sample in json.loads((folder / "labels.json").read_text()):
        size, rect = sample["size"], sample["rect"]
        with Image.open(folder / sample["image"]) as src:
            image = src.convert("RGB")
        if half:
            if size != 12:
                continue
            image = image.resize((420, 420), Image.Resampling.BILINEAR)
            canvas = Image.new("RGB", (840, 840))
            canvas.paste(image)
            image, size = canvas, 24
        if shift != (0, 0):
            canvas = Image.new("RGB", image.size)
            canvas.paste(image, shift)
            image = canvas
        pair = corners(patches(image, size, shape), threshold)
        counts = report.setdefault(size, Counter())
        if rect:
            x, y, w, h = rect
            counts["frames"] += 1
            counts["origin_hits"] += probe(pair, x, y) == tuple(rect)
        else:
            counts["controls"] += 1
        for j in range(12 if half else size):
            for i in range(12 if half else size):
                result = probe(pair, i, j)
                if rect and x <= i < x+w and y <= j < y+h:
                    counts["inside"] += 1
                    counts["correct"] += result == tuple(rect)
                    counts["incorrect"] += result is not None and result != tuple(rect)
                else:
                    key = "outside" if rect else "control"
                    counts[key + "_cells"] += 1
                    counts[key + "_false"] += result is not None
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    args = parser.parse_args()
    print(json.dumps({shape: dict(native=run(args.folder, shape),
                                  simulated_quad=run(args.folder, shape, half=True),
                                  shifted={str(offset): run(args.folder, shape, shift=offset)
                                           for offset in ((1, 0), (-1, 0), (0, 1), (0, -1))})
                      for shape in ("square", "elbow", "inset")}, indent=2))
