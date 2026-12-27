"""Local unique-item join against public POE2 Radar exports. Python 3.10+."""
import argparse
from collections import Counter, defaultdict
from datetime import datetime, timezone
import json
import math
from pathlib import Path
import re
import sys
import urllib.request

ROOT = "https://www.poe2-radar.abrdns.com/data/"
PREFIX = "Runemastered "
MARKERS = {"已汙染", "已污染", "已腐化", "Corrupted"}
TAGS = ["需求上升", "被掃貨", "強勢", "走弱", "低流動性"]


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def data(path, offline):
    if offline:
        return json.loads((offline / path).read_bytes())
    with urllib.request.build_opener(NoRedirect).open(ROOT + path, timeout=25) as response:
        raw = response.read(16_777_217)
    if len(raw) > 16_777_216:
        raise ValueError("RADAR_SIZE")
    return json.loads(raw)


def export(league, offline):
    status = data("status.json", offline)
    selected = [x for x in status["leagues"] if league.casefold() in
                (x["league"].casefold(), x["slug"].casefold())]
    if len(selected) != 1 or not re.fullmatch("[a-z0-9-]+", selected[0]["slug"]):
        raise ValueError("RADAR_LEAGUE")
    meta = selected[0]
    path = meta["slug"] + "/items.json"
    feed = data(path, offline)
    if (feed["league"] != meta["league"] or not isinstance(feed["items"], list)
            or not feed["items"]):
        raise ValueError("RADAR_EXPORT")
    return feed, meta, ROOT + path


def timestamp(ts):
    return datetime.fromtimestamp(ts, timezone.utc).isoformat() if ts else None


def numeric(value):
    return type(value) in (float, int) and math.isfinite(value)


def price(row, unit):
    v = row.get("value_" + unit)
    return v if numeric(v) and v > 0 else None


def quote(row):
    # Radar static.js row(): c, source, relative, listings, volume, demand,
    # sell ratio, tags, divine change, exalted change.
    window = (row.get("w") or {}).get("24h")
    if not isinstance(window, list) or len(window) != 10:
        window = [None] * 10
    change, source, _, listings, _, _, _, tags, div, ex = window
    observed = numeric(change) and source in (1, 2)
    labels = ([TAGS[i] for i in tags] if isinstance(tags, list) and
              all(type(i) is int and 0 <= i < len(TAGS) for i in tags) else None)
    return dict(key=row["key"], base=row["base_tw"], at=timestamp(row.get("ts")),
                div=price(row, "div"), ex=price(row, "ex"), listings=row.get("listings"),
                confidence=row.get("confidence"), trend=(row.get("sig") or {}).get("trend"),
                change24h=change if observed else None, divChange24h=div, exChange24h=ex,
                source24h={1: "history", 2: "spark"}.get(source),
                listingsChange24h=listings, tags24h=labels,
                swept24h=(1 in tags) if labels is not None and observed and source == 1 else None)


def compare(row, families):
    base = row.get("base_type")
    if not base:
        return dict(status="UNKNOWN_FAMILY")
    upgraded = base.startswith(PREFIX)
    family = (row["name_tw"], row["name"], base.removeprefix(PREFIX), row["corrupted"])
    peers = families[family][not upgraded]
    if len(peers) != 1:
        return dict(status="AMBIGUOUS_PAIR" if peers else "NO_PAIR")
    original, rune = (peers[0], row) if upgraded else (row, peers[0])
    spread = {}
    for unit in ("div", "ex"):
        a, b = price(original, unit), price(rune, unit)
        spread[unit] = round(b - a, 8) if a and b else None
    return dict(status="ALREADY_RUNEMASTERED" if upgraded else
                "CORRUPTED" if row["corrupted"] else "CANDIDATE",
                counterpart=quote(peers[0]), runemasteredMinusOriginal=spread,
                materialCost="NOT_INCLUDED", recipeVerified=False)


def report(stash, feed, meta, url):
    exact = defaultdict(list)
    families = defaultdict(lambda: defaultdict(list))
    for row in feed["items"]:
        if (row.get("kind") != "stash" or not row.get("type", "").startswith("Unique")
                or not row.get("name_tw") or not row.get("base_tw")
                or type(row.get("corrupted")) is not bool):
            continue
        exact[row["name_tw"], row["base_tw"], row["corrupted"]].append(row)
        base = row.get("base_type")
        if base:
            key = (row["name_tw"], row["name"], base.removeprefix(PREFIX), row["corrupted"])
            families[key][base.startswith(PREFIX)].append(row)

    gaps, rows, positions = [], [], set()
    if stash.get("result") != "COMPLETE":
        gaps.append(dict(reason="SNAPSHOT_INCOMPLETE"))
    if meta["latest_ts"] != feed["latest_ts"] or meta["items"] != len(feed["items"]):
        gaps.append(dict(reason="EXPORT_CHANGED"))
    tabs = stash["tabs"]
    if not tabs or len({t["index"] for t in tabs}) != len(tabs):
        raise ValueError("STASH_TABS")
    if len(tabs) != stash.get("tabCount", len(tabs)):
        gaps.append(dict(reason="MISSING_TABS"))
    for tab in tabs:
        idx = tab["index"]
        if tab.get("result") != "COMPLETE":
            gaps.append(dict(tab=idx, reason=tab.get("result") or "TAB_UNKNOWN"))
        items, unresolved = tab.get("items"), tab.get("unresolved", [])
        if items is None and tab.get("result") != "IMAGE":
            gaps.append(dict(tab=idx, reason="MISSING_ITEMS"))
        if unresolved is None and tab.get("result") != "IMAGE":
            gaps.append(dict(tab=idx, reason="UNKNOWN_COVERAGE"))
        for cell in unresolved or []:
            gaps.append(dict(tab=idx, row=cell.get("row"), column=cell.get("column"),
                             reason=cell.get("reason", "UNRESOLVED")))
        for item in items or []:
            if item.get("rarity") != "傳奇":
                continue
            location = {k: item[k] for k in ("section", "group", "page", "row", "column") if k in item}
            pos = idx, tuple(location.items())
            record = dict(tab=idx, **location, name=item.get("name"), fingerprint=item.get("fingerprint"))
            rows.append(record)
            sections = item.get("sections")
            if (not all(type(item.get(k)) is int and item[k] > 0 for k in ("row", "column"))
                    or pos in positions):
                record.update(status="DUPLICATE_POSITION" if pos in positions else "NO_POSITION")
                continue
            positions.add(pos)
            if (not sections or not isinstance(sections, list)
                    or not all(isinstance(g, list) and all(isinstance(v, str) for v in g) for g in sections)
                    or len(sections[0]) != 1 or not sections[0][0] or not record["name"]
                    or item.get("unresolved")):
                record.update(status="MISSING_IDENTITY")
                continue
            base = sections[0][0]
            corrupted = any(line.strip() in MARKERS for group in sections[1:] for line in group)
            record.update(base=base, corrupted=corrupted)
            if item.get("base", base) != base or item.get("corruptedMarker", corrupted) != corrupted:
                record.update(status="CONFLICTING_IDENTITY")
                continue
            hits = exact[record["name"], base, corrupted]
            if len(hits) != 1:
                record.update(status="AMBIGUOUS" if hits else "NO_MATCH")
                continue
            row = hits[0]
            q = quote(row)
            record.update(status="MATCHED" if q["div"] or q["ex"] else "UNPRICED",
                          variant="RUNEMASTERED" if (row.get("base_type") or "").startswith(PREFIX)
                          else "ORIGINAL", quote=q, upgrade=compare(row, families))
            if not q["at"] or q["change24h"] is None or q["swept24h"] is None:
                gaps.append(dict(tab=idx, **location, reason="INCOMPLETE_MARKET_HISTORY"))
    totals = {}
    for unit in ("div", "ex"):
        values = [r["quote"][unit] for r in rows if r.get("quote", {}).get(unit)]
        totals[unit] = dict(count=len(values), value=round(sum(values), 8) if values else None)
    result = "PARTIAL" if gaps or any(x["status"] != "MATCHED" for x in rows) else "COMPLETE"
    return dict(result=result, league=feed["league"], source=url, snapshotAt=stash.get("verifiedAt"),
                latestAt=timestamp(feed["latest_ts"]), statusAt=timestamp(meta["latest_ts"]),
                generatedAt=datetime.now(timezone.utc).isoformat(), exPerDiv=feed.get("ex_per_div"),
                uniqueCount=len(rows), coverage=Counter(r["status"] for r in rows),
                estimates=totals, gaps=gaps, items=rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--stash", required=True, type=Path)
    parser.add_argument("--league", required=True)
    parser.add_argument("--offline", type=Path, help="local data directory with status.json and slug/items.json")
    args = parser.parse_args()
    try:
        stash = json.loads(args.stash.read_bytes())
        if stash.get("stashKind", "PERSONAL") != "PERSONAL" or not isinstance(stash.get("tabs"), list):
            raise ValueError("PERSONAL_STASH_REQUIRED")
        result = report(stash, *export(args.league, args.offline))
        result["offline"] = bool(args.offline)
        print(json.dumps(result, ensure_ascii=False, allow_nan=False))
    except (ValueError, OSError, TypeError, KeyError, AttributeError, OverflowError) as exc:
        print("Radar failed:", exc, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
