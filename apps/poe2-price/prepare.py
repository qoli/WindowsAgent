"""Prepare the bilingual trade base index from a pinned, user-supplied archive."""

import argparse
import hashlib
import json
import re
import unicodedata
from pathlib import Path
import zipfile

COMMIT = "7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d"
FILES = {
    "LICENSE": "492c7c2f00db9201310483e164895b6b2a97a45176c329b31ccf6bcccfc90cee",
    "LICENSES/exiled-exchange-2.MIT": "0098f188f2aadd625a958c37ad800058a3288475393eb6df5fe71f3f258a62c6",
    "data/poe2/cmn-Hant/items.ndjson": "91dbf3d262a11fca155295db8ecfb53a4d452d1aace66115760d5f953b020ded",
    "data/poe2/trade/intl/items.json": "67344e8c7f900124a8c304d0ed684796c22be0b6e358be45312402b812049655",
    "data/poe2/cmn-Hant/stats.ndjson": "517973ccfacd5c85bb5b6adca2b5c5dc9a237468713f4dbb4047b680bd902994",
    "data/poe2/trade/intl/stats.json": "4e6f9b75710ba2cb9047a3ad7741d70002460aa6f3a6f67486f5f9cbf38d9865",
}


def jewel_index(data):
    """Unambiguous positive, single-value percentage modifiers only."""
    official = {
        i["id"]: i["text"]
        for g in json.loads(data["data/poe2/trade/intl/stats.json"])["result"]
        if g["id"] == "explicit"
        for i in g["entries"]
        if not i.get("option")
    }
    candidates = {}
    for raw in data["data/poe2/cmn-Hant/stats.ndjson"].splitlines():
        if not raw:
            continue
        entry = json.loads(raw)
        trade = entry.get("trade") or {}
        ids = (trade.get("ids") or {}).get("explicit") or []
        if (
            entry.get("better") != 1
            or len(ids) != 1
            or set(trade) != {"ids"}
            or official.get(ids[0]) != entry.get("ref")
        ):
            continue
        if not re.fullmatch(r"explicit\.stat_[0-9]{1,10}", ids[0]):
            continue
        for matcher in entry.get("matchers", []):
            if set(matcher) != {"string"}:
                continue
            template = "".join(unicodedata.normalize("NFKC", matcher["string"]).split())
            if not re.fullmatch(
                r"[\u3400-\u9fff]*#%[\u3400-\u9fff]+", template
            ) or not any(s in template for s in ("增加#%", "穿透#%")):
                continue
            label = template.replace("增加#%", "").replace("#%", "").replace("你的", "")
            if not 2 <= len(label) <= 12:
                continue
            candidates.setdefault(template, set()).add((ids[0], label))
    index = {}
    for template, pairs in sorted(candidates.items()):
        if len(pairs) == 1:
            stat, label = next(iter(pairs))
            index[template] = {
                "key": "j" + stat.split("_")[-1],
                "id": stat,
                "label": label,
            }
    if len(index) < 20:
        raise ValueError("Incomplete jewel index")
    return index


def prepare(source, dest):
    with zipfile.ZipFile(source) as archive:
        if archive.comment.decode() != COMMIT:
            raise ValueError("Wrong archive revision")
        data = {}
        for suffix, digest in FILES.items():
            (name,) = [n for n in archive.namelist() if n.partition("/")[2] == suffix]
            if archive.getinfo(name).file_size > 16 << 20:
                raise ValueError("Entry too large")
            content = archive.read(name)
            if hashlib.sha256(content).hexdigest() != digest:
                raise ValueError("Wrong digest for " + suffix)
            data[suffix] = content.decode("utf8")
    groups = json.loads(data["data/poe2/trade/intl/items.json"])["result"]
    bases = {
        entry["type"]: group["id"]
        for group in groups
        if group["id"]
        in {"weapon", "armour", "accessory", "flask", "map", "jewel", "sanctum"}
        for entry in group["entries"]
        if not entry.get("name") and entry.get("type")
    }
    entries = [
        json.loads(s) for s in data["data/poe2/cmn-Hant/items.ndjson"].splitlines() if s
    ]
    pairs = sorted(
        {
            (i["name"], i["refName"])
            for i in entries
            if i.get("namespace") == "ITEM"
            and i.get("name")
            and i.get("refName") in bases
        }
    )
    if len(pairs) < 500:
        raise ValueError("Unexpectedly small index")
    dest.mkdir(exist_ok=True, parents=True)
    mods = jewel_index(data)
    (dest / "jewels.json").write_text(
        json.dumps(mods, ensure_ascii=False), encoding="utf8"
    )
    index = [{"TW": tw, "EN": en, "Group": bases[en]} for tw, en in pairs]
    (dest / "bases.json").write_text(
        json.dumps(index, ensure_ascii=False), encoding="utf8"
    )
    # Bind translated variants to exact names and types the market supports.
    unique = {
        (x["name"], x["type"])
        for g in groups
        for x in g["entries"]
        if x.get("name") and x.get("type") and x.get("flags", {}).get("unique")
    }
    exchange = {
        (g["id"], x["type"])
        for g in groups
        if g["id"] in {"currency", "gem"}
        for x in g["entries"]
        if not x.get("name") and x.get("type")
    }
    translations = {
        i["refName"]: i["name"]
        for i in entries
        if i.get("namespace") == "ITEM" and i.get("refName") and i.get("name")
    }
    variants = set()
    for item in entries:
        en, tw = item.get("refName"), item.get("name")
        if not en or not tw:
            continue
        if item.get("namespace") == "UNIQUE":
            base = item["unique"]["base"]
            if (en, base) in unique and base in translations:
                variants.add(("unique", en, tw, base, translations[base]))
        else:
            if (
                re.fullmatch(r"Uncut (Skill|Spirit|Support) Gem \(Level [1-9]\d?\)", en)
                and ("gem", en) in exchange
            ):
                # Uncut gems appear under the gem type on Trade, but their
                # level-specific quotes come from the exchange.
                variants.add(("currency", "", "", en, tw))
                continue
            group = "gem" if item.get("namespace") == "GEM" else "currency"
            if (group, en) in exchange:
                variants.add((group, "", "", en, tw))
    fields = ("Rarity", "NameEN", "NameTW", "BaseEN", "BaseTW")
    catalog = [dict(zip(fields, row)) for row in sorted(variants)]
    if len(catalog) < 700:
        raise ValueError("Incomplete market identity index")
    (dest / "variants.json").write_text(
        json.dumps(catalog, ensure_ascii=False), encoding="utf8"
    )
    notice = (
        "Bilingual names and modifier mappings from ExileAppraiser\n"
        f"https://github.com/Hsiung-Shao/exile-appraiser/tree/{COMMIT}\n\n"
        + data["LICENSE"]
        + "\n\n"
        + data["LICENSES/exiled-exchange-2.MIT"]
    )
    (dest / "NOTICE.txt").write_text(notice, encoding="utf8")
    print(
        f"Prepared {len(pairs)} bilingual bases, {len(catalog)} variants and {len(mods)} modifiers"
    )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    prepare(args.archive, args.output)
