"""Offline zh-Hant labels for identified visible magic items."""
import hashlib
import json
import re
import tempfile
from pathlib import Path

from poe2_evidence import read_input, require
from poe2_paths import state_root

ENTRY = re.compile(r'\{"id":"([A-Za-z0-9_]{1,96})","tier":[^,]{1,12},"mod":')
CACHE = "visible-names-zh-Hant-v1.json"


def index_pages(folder):
    """Local public POE2WAY pages, parsed as inert text."""
    folder = Path(folder)
    require(folder.is_dir() and not folder.is_symlink(), "NAME_DIRECTORY")
    files = sorted(folder.glob("*.html"))
    require(0 < len(files) <= 128, "NAME_PAGES")
    rows, digests = {}, []
    decoder = json.JSONDecoder()
    for path in files:
        require(not path.is_symlink() and path.is_file() and path.stat().st_size <= 8 << 20, "NAME_PAGE")
        data = path.read_bytes()
        text = data.decode().replace('\\"', '"')
        require('<html lang="zh-Hant"' in text and 'https://www.poe2way.com/db/' in text, "NAME_LOCALE")
        digests.append(hashlib.sha256(data).hexdigest())
        for match in ENTRY.finditer(text):
            try:
                mod, _ = decoder.raw_decode(text, match.end())
            except ValueError:
                continue  # Incomplete transfer chunk
            if not isinstance(mod, dict) or mod.get("gen") not in ("prefix", "suffix"):
                continue
            label, stats = mod.get("name"), mod.get("stats")
            if not isinstance(label, dict) or not isinstance(stats, list):
                continue
            word, locales = label.get("zh-Hant"), label.get("actualLocales")
            if (not isinstance(locales, dict) or locales.get("zh-Hant") != "zh-Hant"
                    or not isinstance(word, str) or not re.fullmatch(r"[一-鿿·・－]{1,40}", word)
                    or not 1 <= len(stats) <= 8 or not all(
                        isinstance(x, list) and len(x) == 3 and type(x[1]) is type(x[2]) is int
                        and x[1] <= x[2] for x in stats)):
                continue
            value = (mod["gen"], word, tuple((x[1], x[2]) for x in stats))
            rows.setdefault(match[1], set()).add(value)
    unique = {k: next(iter(v)) for k, v in rows.items() if len(v) == 1}
    require(unique, "NO_NAME_RECORDS")
    return {"format": 1, "pages": digests, "words": unique}


def build(folder):
    from poe2_visible import save
    index = index_pages(folder)
    root = state_root()
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    save(root / CACHE, index)
    return {"indexed": len(index["words"]), "pages": len(index["pages"])}


def load_index():
    path = state_root() / CACHE
    require(not path.is_symlink(), "NAME_CACHE")
    if not path.exists():
        return None
    require(path.is_file(), "NAME_CACHE")
    with path.open("rb") as f:
        index = read_input(f, limit=4 << 20)
    require(index["format"] == 1 and isinstance(index["words"], dict) and index["words"], "NAME_CACHE")
    digest = hashlib.sha256(json.dumps(index, sort_keys=True).encode()).hexdigest()
    return index["words"], digest


def magic_name(item, words):
    if (item.get("rarity") != "MAGIC" or item.get("identification") != "IDENTIFIED"
            or not item.get("baseName") or item.get("name") or "name" not in item["missing"]
            or "affixes" in item["missing"]):
        return None
    parts = {}
    for mod in item.get("affixes", []):
        if mod["group"] in ("implicit", "enchant"):
            continue
        if mod["group"] != "explicit" or mod["id"] not in words:
            return None
        side, value, bounds = words[mod["id"]]
        rolls = mod["rolls"]
        if (side not in ("prefix", "suffix") or side in parts or not value
                or not bounds or len(bounds) != len(rolls)
                or not all(type(v) is int and lo <= v <= hi for v, (lo, hi) in zip(rolls, bounds))):
            return None
        parts[side] = value
    base = item["baseName"]
    if "prefix" in parts:
        return parts["prefix"] + parts.get("suffix", "") + base
    if "suffix" in parts:
        return base + " " + parts["suffix"]
    return None


def name_coverage(index):
    # Only public ID, side and raw roll ranges are sent, never the dictionary text.
    if not index:
        return {}
    result = {}
    for key, (side, text, bounds) in index[0].items():
        if side in ("prefix", "suffix") and text and 1 <= len(bounds) <= 8:
            result[key] = [int(side == "suffix"), *(v for pair in bounds for v in pair)]
    require(len(result) <= 4096, "NAME_COVERAGE")
    return result


def tip_name(item, evidence):
    base = item.get("baseName")
    if (not base or item.get("name") or item.get("rarity") != "MAGIC"
            or item.get("identification") != "IDENTIFIED" or "name" not in item["missing"]
            or not any(m["group"] == "explicit" for m in item.get("affixes", []))):
        return None
    matches = [e for e in evidence if all(e.get(k) == item.get(k)
               for k in ("section", "group", "page", "row", "column"))]
    if len(matches) != 1:
        return None
    labels = matches[0]["lines"]
    if any("未鑑定" in v for v in labels):
        return None
    titles = [v for v in labels if base in v]
    if len(titles) != 1:
        return None
    title = titles[0]
    if title.count(base) != 1 or not re.fullmatch(r"[一-鿿·－ ]{1,96}", title):
        return None
    left, right = title.split(base)
    if (left and not right and left.endswith(("的", "之"))) or (not left and right.startswith(" ") and right.endswith("之")):
        return title
    return None


def enrich(page, index):
    if index is None or page.get("source") != "process-memory":
        return 0
    words, digest = index
    count = 0
    for item in page.get("items") or []:
        title = magic_name(item, words)
        if not title and page.get("tooltipEvidence"):
            tip = tip_name(item, page["tooltipEvidence"])
            if tip:
                item.update(name=tip, nameSource="VISIBLE_TOOLTIP")
                item["missing"].remove("name")
                count += 1
        if title:
            item.update(name=title, nameSource="POE2WAY_ZH_HANT_EXPLICIT", nameIndexSha256=digest)
            item["missing"].remove("name")
            count += 1
    return count


def project(stream):
    from poe2_visible import save, verify_page
    index = load_index()
    require(index, "NO_NAME_CACHE")
    doc = read_input(stream, limit=32 << 20)
    require(doc.get("source") == "VISIBLE_CONTENT" and doc.get("coverage") == "COMPLETE"
            and [p["index"] for p in doc["tabs"]] == doc["delivered"] == list(range(1, doc["tabCount"]+1))
            and sum(len(p["items"]) for p in doc["tabs"]) == doc["itemCount"], "VISIBLE_DOCUMENT")
    n = 0
    for page in doc["tabs"]:
        require(page["source"] == "process-memory" and page["result"] == "COMPLETE"
                and not page["unresolved"] and verify_page(page) == page["occupied"], "VISIBLE_DOCUMENT")
        n += enrich(page, index)
    root = state_root() / "visible_content"
    require(not root.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    target = Path(tempfile.mkdtemp(prefix="names-", dir=root)) / "stash.json"
    doc["projection"] = {"source": "POE2WAY_ZH_HANT_EXPLICIT", "added": n, "indexSha256": index[1]}
    save(target, doc)
    return dict(json_path=str(target), **doc["projection"])
