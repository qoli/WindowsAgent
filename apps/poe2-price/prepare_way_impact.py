"""Compile a private, pinned crosswalk from saved public POE2WAY English mod pages."""

import argparse
from collections import defaultdict
import hashlib
import json
import os
from pathlib import Path
import re
import sqlite3
import time

from appraisal import BASE_IMPLICITS
from way_impact import FORMAT, INDEX, MOD, PAGE, ImpactIndex, check_table
from way_source import MAX_BYTES, MarketData, WayError, require


def decode(page, html):
    """Read JSON literals in document order. Never evaluate website scripts."""
    require(PAGE.fullmatch(page) and len(html) <= MAX_BYTES)
    text = html.decode("utf-8")
    decoder = json.JSONDecoder()
    chunks = []
    for m in re.finditer(r"self\.__next_f\.push\(\[1,", text):
        value, _ = decoder.raw_decode(text, m.end())
        require(isinstance(value, str))
        chunks.append(value)
    data = "".join(chunks)
    marker = '{"locale":"en","pageSlug":"' + page + '"'
    require(data.count(marker) == 1)
    model, _ = decoder.raw_decode(data, data.index(marker))
    return model


def crosswalk(model, known):
    """Only a single normal trade stat, never a hybrid or essence alias."""
    ids = defaultdict(set)
    for section in model["sections"]:
        if section["id"] not in ("prefix", "suffix"):
            continue
        for group in section["groups"]:
            for entry in group["tiers"]:
                mod = entry["mod"]
                if not isinstance(mod, dict) or mod.get("gen") != section["id"]:
                    continue
                trade = mod.get("trade")
                stats = mod.get("stats")
                if not (
                    isinstance(trade, list)
                    and len(trade) == 1
                    and isinstance(stats, list)
                    and len(stats) in (1, 2)
                ):
                    continue
                options = trade[0]["ids"]
                if len(options) != 1 or options[0] not in known:
                    continue
                bounds = tuple((lo, hi) for _, lo, hi in stats)
                if not all(type(n) in (int, float) for b in bounds for n in b):
                    continue
                if not all(0 <= lo <= hi <= 50000 for lo, hi in bounds):
                    continue
                key = "x" + options[0].removeprefix("explicit.stat_")
                ident = entry["id"]
                require(MOD.fullmatch(ident))
                ids[(key, entry["tier"], bounds)].add(ident)
    return [
        (*pair, next(iter(choices)))
        for pair, choices in sorted(ids.items())
        if len(choices) == 1
    ]


_LINK = re.compile(r"\[(?:[^|\[\]]+\|)?([^|\[\]]+)\]")
_VALUE = re.compile(r"\+?(?:\((\d+(?:\.\d+)?)[–-](\d+(?:\.\d+)?)\)|(\d+(?:\.\d+)?))")


def _signature(text):
    return "".join(_LINK.sub(r"\1", text).casefold().split()).replace("+#", "#")


def base_implicits(vocab, records):
    """Join exact English references to existing templates, never to new IDs."""
    refs = defaultdict(set)
    for template, spec in vocab.index.items():
        refs[_signature(spec["ref"])].add(template)
    by_base = defaultdict(set)
    for row in records:
        name = row["name"]
        if name in vocab.bases:
            by_base[name].add(tuple(sorted(row.get("implicits", []))))
    bases = {}
    for name, variants in by_base.items():
        if len(variants) != 1:
            continue
        candidates = defaultdict(set)
        for raw in next(iter(variants)):
            if not isinstance(raw, str) or len(raw) > 512 or "#" in raw:
                continue
            text = _LINK.sub(r"\1", raw)
            bounds = tuple(
                (float(m[1] or m[3]), float(m[2] or m[3]))
                for m in _VALUE.finditer(text)
            )
            if not 1 <= len(bounds) <= 2 or not all(
                0 <= lo <= hi <= 50000 for lo, hi in bounds
            ):
                continue
            templates = refs.get(_signature(_VALUE.sub("#", text)), ())
            # Localized aliases must refer to exactly the same market stat.
            if (
                len(
                    {
                        (vocab.index[k]["stat"], vocab.index[k]["local"])
                        for k in templates
                    }
                )
                == 1
            ):
                for template in templates:
                    if template.count("#") == len(bounds):
                        candidates[template].add(bounds)
        result = {k: next(iter(v)) for k, v in candidates.items() if len(v) == 1}
        if result:
            bases[name] = result
    return dict(format=1, appraisal=vocab.digest, bases=bases)


def build(folder, vocab, league, now):
    known = {
        spec[k]
        for spec in vocab.index.values()
        for k in ("stat", "local")
        if spec.get(k)
    }
    pages, tables = {}, {}
    records = []
    owners = defaultdict(set)
    for path in sorted(folder.glob("*.html")):
        name = path.stem
        model = decode(name, path.read_bytes())
        records.extend(model["craft"]["bases"])
        mods = crosswalk(model, known)
        if not mods:
            continue
        pages[name] = dict(mods=mods, bases=[])
        for base in model["craft"]["bases"]:
            if base["name"] in vocab.bases:
                owners[base["name"]].add(name)
        values = model.get("values")
        if not isinstance(values, dict):
            continue
        for entry in values["byMod"].values():
            if entry.get("verdict") == "$undefined":
                del entry["verdict"]
        table = dict(page=name, locale="en", values=values)
        try:
            check_table(table, name, league, now)
        except WayError as exc:
            if str(exc) != "STALE":
                raise
            continue
        # Keep the original HTTP observation time, even on an offline rebuild.
        fetched = int(path.stat().st_mtime)
        require(fetched <= now + 60)
        tables[name] = fetched, table
    for base, names in sorted(owners.items()):
        if len(names) == 1:
            pages[next(iter(names))]["bases"].append(base)
    pages = {slug: row for slug, row in pages.items() if row["bases"]}
    index = dict(format=FORMAT, appraisal=vocab.digest, pages=pages)
    ImpactIndex(index, vocab, None)
    static = base_implicits(vocab, records)
    vocab.set_base_implicits(static)
    return index, {key: val for key, val in tables.items() if key in pages}, static


def main():
    from appraisal import Vocabulary

    os.umask(0o077)
    cli = argparse.ArgumentParser(description=__doc__)
    for field in ("state", "pages", "output"):
        cli.add_argument("--" + field, type=Path, required=True)
    args = cli.parse_args()

    def load(name):
        return json.loads((args.state / (name + ".json")).read_text())

    settings = load("connection")
    vocab = Vocabulary.load(args.state, settings, load("bases"), load("variants"))
    index, tables, static = build(args.pages, vocab, settings["league"], time.time())
    args.output.mkdir(parents=True, exist_ok=False)
    data = json.dumps(
        index, ensure_ascii=False, sort_keys=True, separators=(",", ":")
    ).encode()
    (args.output / INDEX).write_bytes(data)
    bands = json.dumps(
        static, ensure_ascii=False, sort_keys=True, separators=(",", ":")
    ).encode()
    (args.output / BASE_IMPLICITS).write_bytes(bands)
    cache = MarketData(args.output, settings["league"])
    db = sqlite3.connect(cache.path)
    try:
        for page, (fetched, doc) in tables.items():
            cache.save(db, (cache.league, "impact", page, ""), fetched, doc)
    finally:
        db.close()
    print(
        json.dumps(
            dict(
                wayImpactSha256=hashlib.sha256(data).hexdigest(),
                baseImplicitsSha256=hashlib.sha256(bands).hexdigest(),
                implicitBases=len(static["bases"]),
                tables=len(tables),
                pages=len(index["pages"]),
                bases=sum(len(p["bases"]) for p in index["pages"].values()),
                mods=sum(len(p["mods"]) for p in index["pages"].values()),
            )
        )
    )


if __name__ == "__main__":
    main()
