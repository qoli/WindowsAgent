"""Compile a private, reproducible campaign index. No page markup is served."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
import json
from pathlib import Path
import re
import time
from urllib.request import urlopen

from bs4 import BeautifulSoup
from decoder import add_decoder

DB = "https://poe2db.tw"
QUTM = "f99941367db57617e15017c3ed74d92a0c7eeaba"
QUTM_HASH = "4d8639b27923623e4116df8eabbc3588e250388e2228af4916a386a57adab838"


def cached(dest, url):
    if not dest.exists():
        dest.parent.mkdir(exist_ok=True, parents=True)
        time.sleep(1)
        with urlopen(url, timeout=30) as response:
            data = response.read(6 << 20)
        if not data or len(data) >= 6 << 20:
            raise ValueError(f"invalid response size for {url}")
        dest.write_bytes(data)
    return dest.read_bytes()


def page(cache, name, locale="us"):
    if not re.fullmatch(r"[A-Za-z0-9_%'-]+", name):
        raise ValueError(f"invalid page slug: {name}")
    dest = cache / ("pages" if locale == "us" else "tw") / (name + ".html")
    return BeautifulSoup(cached(dest, f"{DB}/{locale}/{name}").decode(), "html.parser")


def slug(anchor):
    return anchor["href"].split("/")[-1]


def chapters(cache):
    names, translations = {}, {}
    for act in range(1, 7):
        en, tw = [page(cache, f"Act_{act}", lang) for lang in ("us", "tw")]
        rows = en.select(f"#Act{act}Area tr:has(td:first-child a.WorldAreas)")
        localized = tw.select("tr:has(td:first-child a.WorldAreas)")
        if not rows or not localized:
            raise ValueError(f"missing chapter {act}")
        for row in rows:
            link = row.select_one("a.WorldAreas")
            key = slug(link)
            names[key] = link.text.strip()
            match = next(
                (r for r in localized if slug(r.select_one("a.WorldAreas")) == key),
                None,
            )
            if not match:
                continue
            translations[link.text.strip()] = match.select_one(
                "a.WorldAreas"
            ).text.strip()
            monsters = {
                slug(a): a.text.strip() for a in match.select("a.MonsterVarieties")
            }
            for monster in row.select("a.MonsterVarieties"):
                if slug(monster) in monsters:
                    translations[monster.text.strip()] = monsters[slug(monster)]
            left, right = [
                r.select("td:last-child > div > span:first-child") for r in (row, match)
            ]
            if len(left) == len(right):
                for a, b in zip(left, right):
                    if a.img and b.img and a.img["src"] == b.img["src"]:
                        translations[a.get_text(strip=True)] = b.get_text(strip=True)
    return names, translations


def topology(svg):
    # Numeric edges and classified landmarks only. Never forward SVG or HTML.
    coords = []
    index = {}
    edges = []
    pins = []

    def node(tag, x, y):
        point = (int(tag[x]), int(tag[y]))
        if point not in index:
            index[point] = len(coords)
            coords.append(point)
        return index[point]

    for line in svg.select("line"):
        edges.append((node(line, "x1", "y1"), node(line, "x2", "y2")))
    for item in svg.select("text"):
        label = item.get_text(strip=True).lower().strip(",")
        kind = None
        if label in (
            "boss",
            "boss1",
            "boss2",
            "bossman",
            "miniboss",
            "crowbell_v1",
            "jamanra",
        ):
            kind = "boss"
        elif label.startswith(
            ("entrance", "exit", "town_", "stairs", "mud_entrance", "to_pits")
        ):
            kind = "exit"
        elif label.startswith(("checkpoint", "waypoint")):
            kind = "beacon"
        elif label in (
            "campsite",
            "witch_hut",
            "soultree",
            "blacksmith",
            "gallows",
            "secret_chamber",
            "quest",
        ):
            kind = "event"
        if kind:
            pins.append((node(item, "x", "y"), kind, label))
    return dict(source="db", points=coords, edges=edges, pins=pins)


def community(layout):
    points, pins = [], []
    for i, icon in enumerate(layout["icons"]):
        points.append([round(icon[k] * 1000) for k in ("x", "y")])
        if icon["id"] == "empty":
            continue
        kind = {
            "entrance": "exit",
            "myplayer": "start",
            "boss": "boss",
            "waypoint": "beacon",
            "checkpoint": "beacon",
        }.get(icon["id"], "event")
        label = icon.get("label", "").strip() or icon["id"]
        pins.append((i, kind, label))
    edges = [[line["fromIconId"], line["toIconId"]] for line in layout["lines"]]
    if any(i < 0 or i >= len(points) for edge in edges for i in edge):
        raise ValueError("unknown Qutm node")
    return dict(source="qutm", points=points, edges=edges, pins=pins)


def clearfell(mirror):
    # Approximate landmark relationships transcribed from the two Campaign
    # Codex diagrams. These are neither collision polygons nor numeric seeds.
    points = [[474, 1183], [820, 420], [1240, 450], [728, 491]]
    points.extend(
        [[838, 1004], [427, 708], [415, 790]]
        if mirror
        else [[455, 695], [874, 946], [790, 939]]
    )
    return dict(
        source="guide",
        points=points,
        outline=[[96, 897], [820, 194], [1425, 566], [669, 1333]],
        edges=[[0, 4], [4, 1], [1, 2]],
        pins=[
            [0, "exit", "Clearfell Encampment"],
            [1, "boss", "Beira"],
            [2, "exit", "The Grelwood"],
            [3, "beacon", "checkpoint"],
            [4, "event", "神秘營地"],
            [5, "exit", "Mud Burrow"],
            [6, "beacon", "waypoint"],
        ],
    )


def zones(doc, key, translations, layouts):
    for tag in doc.select("[data-tabname]"):
        match = re.fullmatch(
            r"(.+?) <small>(G([1-6])_[A-Za-z0-9_]+)</small>", tag["data-tabname"]
        )
        if not match:
            continue
        name, area, act = match.groups()
        info = tag.find_next_sibling("div")
        level = next(
            x.get_text(strip=True).split(":")[-1]
            for x in info.select(".property")
            if x.get_text().startswith("Area Level:")
        )
        events, variants = {}, []

        def event(label, kind, **extra):
            events[label] = dict(
                name=label, zh=translations.get(label, ""), kind=kind, **extra
            )

        for boss in info.select(".property a.MonsterVarieties"):
            event(boss.text.strip(), "boss")
        if area == "G1_2":
            variants.extend([clearfell(False), clearfell(True)])
        variants.extend(
            community(v) for v in layouts.get(area, []) if len(v["icons"]) > 1
        )
        for block in tag.find_next_siblings():
            if block.has_attr("data-tabname"):
                break
            if block.name != "div" or "card" not in block.get("class", []):
                continue
            for row in block.select(".flex-grow-1.ms-2"):
                if not row.div or not row.parent.img:
                    continue
                symbol = row.parent.img.get("alt", "")
                label = row.div.get_text(" ", strip=True)
                if not label or symbol.endswith("Done") or label in events:
                    continue
                kind = (
                    "boss"
                    if "Boss" in symbol
                    else "chest"
                    if "Chest" in symbol
                    else "event"
                )
                event(label, kind)
            for svg in block.select("svg.topology"):
                graph = topology(svg)
                if graph["edges"] and graph not in variants:
                    variants.append(graph)
        for link in info.select(".property a.WorldAreas"):
            event(link.text.strip(), "exit", to=slug(link))
        yield (
            area,
            dict(
                name=name,
                zh=translations.get(name, ""),
                act=int(act),
                level=int(level),
                slug=key,
                events=list(events.values()),
                layouts=variants,
            ),
        )


def build(cache):
    raw = cached(
        cache / "layouts.json",
        f"https://raw.githubusercontent.com/Vyary/qutm/{QUTM}/src/assets/layouts.json",
    )
    if sha256(raw).hexdigest() != QUTM_HASH:
        raise ValueError("Qutm layout hash mismatch")
    layouts = json.loads(raw)
    names, translations = chapters(cache)
    result = {}
    with ThreadPoolExecutor(3) as workers:
        for key, doc in zip(names, workers.map(lambda name: page(cache, name), names)):
            for area, data in zones(doc, key, translations, layouts):
                if area in result:
                    raise ValueError("duplicate area " + area)
                result[area] = data
    if not {"G1_2", "G2_1", "G3_1", "G4_town", "G5_8_1", "G6_town"} <= result.keys():
        raise ValueError("incomplete campaign")
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cache", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    data = build(args.cache)
    add_decoder(data, args.output.parent / "decoder")
    tmp = args.output.with_suffix(".tmp")
    tmp.write_text(json.dumps(data, ensure_ascii=False, separators=(",", ":")))
    tmp.replace(args.output)
    print(
        len(data),
        "areas,",
        sum(bool(z["layouts"]) for z in data.values()),
        "with layouts,",
        sum(len(z["layouts"]) for z in data.values()),
        "layouts",
    )
