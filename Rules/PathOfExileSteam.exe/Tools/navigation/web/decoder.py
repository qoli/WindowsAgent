"""Build the private Act-Decoder image library from one immutable upstream revision."""

from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
from io import BytesIO
import json
from pathlib import Path
import re
import sys
import time
from urllib.parse import quote
from urllib.request import urlopen

from PIL import Image
import cv2
import numpy as np

REV = "299465000cdca442856a623f04b2c362aa9005e0"
ROOT = f"https://raw.githubusercontent.com/Lailloken/Exile-UI/{REV}/"
LICENSE = "https://raw.githubusercontent.com/Lailloken/Exile-UI/1562a81f8ed7920fe245637d93ff6829a080b4ce/LICENSE.md"
INDEX_HASH = "5e2b376c3378a7ed15f56589b2173f27bbfc03316c8fc9b1635c0e482c92ccba"


def read_url(url):
    for attempt in range(3):
        try:
            with urlopen(url, timeout=30) as r:
                data = r.read(1 << 20)
            if len(data) >= 1 << 20:
                raise ValueError("oversize public asset")
            return data
        except OSError:
            if attempt == 2:
                raise
            time.sleep(2**attempt)


def fetch(folder):
    folder.mkdir(parents=True, exist_ok=True)
    index = folder / "file-list.json"
    raw = (
        index.read_bytes() if index.exists() else read_url(ROOT + "file-list%202.json")
    )
    if sha256(raw).hexdigest() != INDEX_HASH:
        raise ValueError("Act-Decoder index mismatch")
    index.write_bytes(raw)
    if not (folder / "LICENSE.txt").exists():
        (folder / "LICENSE.txt").write_bytes(read_url(LICENSE))
    names = [
        n
        for n in json.loads(raw)
        if re.fullmatch(r"g[1-6]_[a-z0-9_]+ [0-9_x]+\.jpg", n)
    ]

    def load(name):
        path = folder / name.replace(" ", "-")
        if not path.exists():
            time.sleep(0.35)
            data = read_url(ROOT + "zones%202/" + quote(name))
            im = Image.open(BytesIO(data))
            if im.format != "JPEG" or max(im.size) > 2048:
                raise ValueError("unexpected decoder image")
            im.verify()
            path.write_bytes(data)
        return path

    with ThreadPoolExecutor(4) as workers:
        return list(workers.map(load, names))


# Clearfell has several qualitatively different outlines. Only mark unambiguous
# skull and gate symbols. Alternatives remain visible in the original diagram.
CLEARFELL = {
    "1_1": [
        (370, 227, "boss", "Beira"),
        (521, 185, "exit", "The Grelwood"),
        (35, 209, "exit", "Mud Burrow"),
        (461, 334, "event", "神秘營地"),
    ],
    "2_1": [(206, 356, "boss", "Beira"), (250, 505, "event", "神秘營地")],
    "3_1": [(66, 285, "boss", "Beira"), (105, 188, "exit", "The Grelwood")],
    "3_2": [(321, 153, "boss", "Beira"), (569, 192, "exit", "The Grelwood")],
    "3_3": [
        (501, 399, "exit", "The Grelwood"),
        (241, 76, "exit", "Mud Burrow"),
        (232, 559, "event", "神秘營地"),
    ],
}

# Upright labels from the pinned decoder's legend and zone-specific "-x"
# notes. A single dot without an explanation identifies a point of interest
# only. It does not identify a specific monster or exit.
LEGEND_PINS = {
    "g2_3-1.jpg": [(572, 549, "event", "地標 1")],
    "g4_4_1-1.jpg": [
        (493, 332, "event", "試煉 1"),
        (405, 162, "event", "試煉 2"),
        (183, 181, "event", "試煉 3"),
        (23, 146, "event", "寂靜大廳"),
        (317, 321, "exit", "Halls of the Dead"),
    ],
    "g4_4_2-1.jpg": [
        (216, 37, "event", "試煉 1"),
        (507, 91, "event", "試煉 2"),
        (520, 501, "event", "試煉 3"),
        (185, 459, "boss", "Yama The White"),
        (262, 339, "exit", "Trial of the Ancestors"),
    ],
}


def landmarks(im, samples):
    """Read only whole, standalone icons. Small skulls beside gates mean a
    different area's encounter. The green plane matches gold and grey skulls.
    """
    for kind, template in samples:
        th, tw = template.shape
        score = cv2.matchTemplate(im[:, :, 1], template, cv2.TM_CCOEFF_NORMED)
        peaks = (score >= 0.92) & (cv2.dilate(score, np.ones((9, 9))) == score)
        for y, x in zip(*np.where(peaks)):
            icon = im[y : y + th, x : x + tw]
            warmth = cv2.mean(icon)[2] - cv2.mean(icon)[0]
            if kind == "beacon" and warmth > -25:
                continue
            if kind == "boss" and abs(warmth) > 15 and warmth < 58:
                continue
            yield (
                kind,
                (int(x + tw // 2), int(y + th // 2)),
                19 if th == 30 and tw == 24 else 31,
            )


def add_decoder(areas, folder):
    groups = {}
    paths = fetch(folder)
    # Separate sizes in the pinned Act-Decoder legend. Keep all material in
    # the operator cache. Only marker facts go into the area index.
    samples = [
        ("boss", cv2.imread(str(folder / "g4_8b-1_1.jpg"))[475:505, 71:95, 1]),
        ("boss", cv2.imread(str(folder / "g1_2-1_1.jpg"))[207:247, 353:387, 1]),
        ("beacon", cv2.imread(str(folder / "g1_4-1.jpg"))[410:440, 284:324, 1]),
    ]
    for path in paths:
        code, branch = path.stem.split("-")
        area = "G" + code[1:]
        if area in ("G2_12_1", "G2_12_2"):
            area = "G2_12"
        if area not in areas:
            continue
        # An empty, solid purple square is the origin in the upstream legend.
        # Do not substitute a marked POI, an ambiguous square or a guessed spawn.
        im = cv2.imread(str(path))
        height, width = im.shape[:2]
        mask = cv2.inRange(im, (24, 0, 20), (100, 22, 90))
        entries = [
            (int(x + w // 2), int(y + h // 2))
            for x, y, w, h, n in cv2.connectedComponentsWithStats(mask)[2][1:]
            if 34 <= w <= 39
            and 34 <= h <= 39
            and n >= 1280
            and mask[y + h // 2, x + w // 2]
        ]
        children = any(other.stem.startswith(path.stem + "_") for other in paths)
        sample = int(im[0, 0, 2]) > 160 and int(im[0, 0, 0]) < 100
        mode = "clue" if children else "sample" if sample else "layout"
        if "x" in branch:
            mode = "note"
        points, pins = [], []
        if len(entries) == 1:
            points.append(entries[0])
            pins.append((0, "start", "入口"))
        if area == "G1_2":
            for x, y, kind, title in CLEARFELL.get(branch, []):
                pins.append((len(points), kind, title))
                points.append((x, y))
        replacements = {}
        if mode in ("layout", "sample"):
            for x, y, kind, title in LEGEND_PINS.get(path.name, []):
                replacements[len(points)] = 22
                pins.append((len(points), kind, title))
                points.append((x, y))
            hits = list(landmarks(im, samples))
            bosses = sum(k == "boss" for k, _, _ in hits)
            for kind, position, half in hits:
                if position in points:
                    continue
                title = (
                    "傳送點"
                    if kind == "beacon"
                    else "頭目候選"
                    if bosses > 1
                    else "頭目"
                )
                replacements[len(points)] = half
                pins.append((len(points), kind, title))
                points.append(position)
        groups.setdefault(area, []).append(
            dict(
                source="act",
                image=path.name,
                replacements=replacements,
                branch=branch,
                mode=mode,
                size=[width, height],
                points=points,
                pins=pins,
                edges=[],
            )
        )
    for zone, variants in groups.items():
        variants.sort(key=lambda v: (v["mode"] in ("clue", "note"), v["image"]))
        areas[zone]["layouts"][0:0] = variants


if __name__ == "__main__":
    print(len(fetch(Path(sys.argv[1]))), "Act-Decoder images")
