"""Build a local PoE2DB numeric tier index from public, saved Traditional Chinese pages.

Only normal single-line rolls with a known trade template can affect selection.
No game data or page content is needed at lookup time.
"""

import argparse
from collections import defaultdict
import hashlib
import html
import json
from pathlib import Path
import re
import unicodedata

# A new category or alternate page requires explicit review. Names are public
# PoE2DB page names. Extra shield pages share the trade category.
_PAGES = {
    "Claws": "Claw",
    "Daggers": "Dagger",
    "Wands": "Wand",
    "One_Hand_Swords": "One Hand Sword",
    "One_Hand_Axes": "One Hand Axe",
    "One_Hand_Maces": "One Hand Mace",
    "Sceptres": "Sceptre",
    "Spears": "Spear",
    "Flails": "Flail",
    "Bows": "Bow",
    "Staves": "Staff",
    "Two_Hand_Swords": "Two Hand Sword",
    "Two_Hand_Axes": "Two Hand Axe",
    "Two_Hand_Maces": "Two Hand Mace",
    "Quarterstaves": "Warstaff",
    "Crossbows": "Crossbow",
    "Traps": "TrapTool",
    "Talismans": "Talisman",
    "Amulets": "Amulet",
    "Rings": "Ring",
    "Belts": "Belt",
    "Quivers": "Quiver",
    "Tower_Shields": "TowerShield",
    "Targes": "Targe",
    "Bucklers": "Buckler",
    "Crest_Shields": "CrestShield",
    "Foci": "Focus",
}
for name, category in (
    ("Gloves", "Gloves"),
    ("Boots", "Boots"),
    ("Body_Armours", "Body Armour"),
    ("Helmets", "Helmet"),
):
    for suffix in ("str", "dex", "int", "str_dex", "str_int", "dex_int"):
        _PAGES[name + "_" + suffix] = category
_PAGES["Body_Armours_str_dex_int"] = "Body Armour"
for name in ("Ruby", "Emerald", "Sapphire", "Diamond"):
    _PAGES[name] = _PAGES["Time-Lost_" + name] = "Jewel"

_TOKEN = re.compile(r"\+?(?:\((\d+(?:\.\d+)?)—(\d+(?:\.\d+)?)\)|(\d+(?:\.\d+)?))")
SOURCE = "https://poe2db.tw/tw/Modifiers"
FORMAT = 1


def sha(body):
    return hashlib.sha256(body).hexdigest()


def parse_roll(markup):
    # Multi-line hybrids have separate mod families. Never elevate their
    # components as standalone tiers or count the unrelated text as a stat.
    if re.search(r"<br\b", markup, re.I):
        return None
    s = html.unescape(re.sub("<[^>]+>", "", markup))
    s = "".join(unicodedata.normalize("NFKC", s).split())
    ranges = []
    for match in _TOKEN.finditer(s):
        lo, hi, fixed = match.groups()
        lo, hi = float(fixed or lo), float(fixed or hi)
        if not 0 <= lo <= hi <= 50000:
            return None
        ranges.append((lo, hi))
    if not 1 <= len(ranges) <= 2:
        return None
    return _TOKEN.sub("#", s), tuple(ranges)


def read_page(page, body, templates):
    text = body.decode("utf8")
    if text.count("new ModsView(") != 1:
        raise ValueError(f"{page}: expected exactly one Modifiers table")
    obj, _ = json.JSONDecoder().raw_decode(text.split("new ModsView(", 1)[1])
    code = obj["opt"]["ItemClassesCode"]
    if code != _PAGES[page] or not obj["normal"]:
        raise ValueError(f"{page}: unexpected class or empty normal pool {code}")
    if code == "Jewel":
        category = obj["opt"]["BaseItemName"]
        if category != page.replace("_", " "):
            raise ValueError(f"{page}: unexpected jewel base")
    elif code in {"CrestShield", "Targe", "TowerShield"}:
        category = "Shield"
    else:
        category = "Trap" if code == "TrapTool" else code
    variants = defaultdict(list)
    for row in obj["normal"]:
        if str(row["ModGenerationTypeID"]) not in ("1", "2"):
            continue
        parsed = parse_roll(row["str"])
        if (
            not parsed
            or parsed[0] not in templates
            or len(row.get("ModFamilyList", [])) != 1
        ):
            continue
        template, bounds = parsed
        level, spawn = int(row["Level"]), int(row["DropChance"])
        if not 1 <= level <= 100 or spawn <= 0:
            continue
        family = row["ModFamilyList"][0]
        if not re.fullmatch(r"[a-zA-Z0-9_]+", family):
            continue
        identity = (template, family, int(row["ModGenerationTypeID"]))
        variants[identity].append((level, bounds, spawn))
    if not variants:
        raise ValueError(f"{page}: no compatible modifiers")
    for (template, family, side), values in sorted(variants.items()):
        ordered = sorted(set(values), reverse=True)
        # T1 denotes the strongest ordinary numeric tier. Never guess direction
        # from an arbitrary name or merge overlapping families to fill a gap.
        if any(
            a[0] == b[0] or sum(v[1] for v in a[1]) <= sum(v[1] for v in b[1])
            for a, b in zip(ordered, ordered[1:])
        ):
            continue
        yield category, template, family, side, tuple(ordered)


def build(directory, appraisal):
    templates = json.loads(appraisal)["modifiers"]
    data = defaultdict(set)
    hashes = {}
    for page in sorted(_PAGES):
        body = (directory / (page + ".html")).read_bytes()
        if len(body) > 8_000_000:
            raise ValueError("oversize page")
        hashes[page] = sha(body)
        for entry in read_page(page, body, templates):
            data[entry].add(page)
    families = [
        dict(
            category=cat,
            template=template,
            family=family,
            side=side,
            tiers=tiers,
            pages=sorted(pages),
        )
        for (cat, template, family, side, tiers), pages in sorted(data.items())
    ]
    return dict(
        format=FORMAT,
        source=SOURCE,
        appraisal=sha(appraisal),
        pages=hashes,
        families=families,
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pages", type=Path, required=True)
    parser.add_argument("--vocab", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    data = build(args.pages, args.vocab.read_bytes())
    encoded = json.dumps(
        data, ensure_ascii=False, sort_keys=True, separators=(",", ":")
    ).encode()
    with args.output.open("xb") as f:
        f.write(encoded)
    print(
        json.dumps(
            dict(
                sha256=sha(encoded),
                pages=len(data["pages"]),
                families=len(data["families"]),
                tiers=sum(len(row["tiers"]) for row in data["families"]),
            )
        )
    )


if __name__ == "__main__":
    main()
