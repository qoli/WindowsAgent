"""Read local PoE2 observations and reconcile personal stash descriptions."""
import argparse
from collections import Counter, defaultdict
from contextlib import closing
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import sqlite3
import sys

DEFAULT_DB = Path.home() / ".local/state/poe2-price/prices.sqlite3"
CORRUPTED = {"已汙染", "已污染", "已腐化", "Corrupted"}
RANGE = re.compile(r"(?<=\d)\([+-]?\d+(?:\.\d+)?-[+-]?\d+(?:\.\d+)?\)")
TAGS = {"固定詞綴": "implicit", "附魔": "enchant", "符文": "rune",
        "已破裂": "fractured", "已工藝": "crafted", "已褻瀆": "desecrated"}


def clipboard(raw):
    lines = raw.lstrip("\ufeff").splitlines()
    if len(lines) < 4 or "--------" not in lines[3:]:
        return None
    kind = re.fullmatch(r"(?:物品種類|物品類別|Item Class)[:：] *(.+)", lines[0])
    rarity = re.fullmatch(r"(?:稀有度|Rarity)[:：] *(.+)", lines[1])
    if not kind or not rarity or not lines[2]:
        return None
    groups = [[]]
    for line in lines[3:]:
        if line == "--------":
            groups.append([])
        elif line:
            groups[-1].append(line)
    return kind[1], rarity[1], lines[2], tuple(tuple(g) for g in groups)


def visible(key):
    # Project only advanced modifier markup. Keep actual rolls, ordering,
    # sockets, level, corruption, notes, group boundaries and all other text.
    groups = []
    for group in key[3]:
        lines = []
        modifier = None
        for line in group:
            if line.startswith("{ ") and line.endswith(" }"):
                modifier = line[2:-2].split(" ", 1)[0]
                continue
            if modifier:
                line = RANGE.sub("", line)
                if modifier in TAGS:
                    line += " (" + TAGS[modifier] + ")"
            lines.append(line)
        groups.append(tuple(lines))
    return (*key[:3], tuple(groups))


def corrupted(key):
    return any(line in CORRUPTED for g in key[3][1:] for line in g)


def load(db, league):
    sql = """SELECT s.*,c.raw_text,r.provider AS origin,r.at AS response_at,
             r.partial,r.error,r.match_count
             FROM valued_snapshots s LEFT JOIN copies c USING(check_id)
             LEFT JOIN responses r ON r.event_id=s.response_id AND r.check_id=s.check_id
             WHERE s.league=? ORDER BY s.observed_us DESC,s.check_id DESC"""
    rows = [dict(row) for row in db.execute(sql, (league,))]
    for row in rows:
        key = clipboard(row["raw_text"]) if row["source"] == "clipboard" and row["raw_text"] else None
        if key and row["corrupted"] is not None and corrupted(key) != bool(row["corrupted"]):
            key = None
        row["key"] = key
    return rows


def successful(row):
    return (row["outcome"] == "priced" and row["price"] and row["display_at"]
            and row["display_us"] is not None and row["origin"] and not row["error"])


def quote(db, rows):
    priced = [r for r in rows if successful(r)]
    if not priced:
        return None
    r = max(priced, key=lambda x: (x["display_us"], x["observed_us"], x["check_id"]))
    offers = db.execute("SELECT currency,amount FROM offers WHERE response_id=? ORDER BY position",
                        (r["response_id"],))
    return dict(checkId=r["check_id"], league=r["league"], observedAt=r["observed_at"],
                responseAt=r["response_at"], displayedAt=r["display_at"], source=r["source"],
                provider=r["origin"], label=r["provider"], price=r["price"],
                conditions=r["conditions"], reference=r["reference"], cachedFrom=r["cached_from"],
                partial=bool(r["partial"]), matchCount=r["match_count"], sampleCount=r["sample_count"],
                samples=[dict(x) for x in offers], estimatedDiv=r["estimated_d"],
                method=r["value_method"], conversionAt=r["conversion_at"])


def recent(db, rows, limit, name):
    groups = defaultdict(list)
    for r in rows:
        if not r["name"] or (name and name not in r["name"] and name not in (r["base"] or "")):
            continue
        groups[r["key"] or r["check_id"]].append(r)
    items = []
    for history in list(groups.values())[:limit]:
        r = history[0]
        items.append(dict(checkId=r["check_id"], name=r["name"], base=r["base"], source=r["source"],
                          observedAt=r["observed_at"], outcome=r["outcome"], corrupted=r["corrupted"],
                          observations=len(history), quote=quote(db, history)))
    return dict(mode="RECENT", total=len(groups), items=items, truncated=len(groups) > limit)


def stash_key(item):
    fields = [item.get(k) for k in ("itemClass", "rarity", "name")]
    groups = item.get("sections")
    if (not all(isinstance(x, str) and x for x in fields) or not isinstance(groups, list)
            or len(groups) < 2 or not all(isinstance(g, list) and all(isinstance(x, str)
            and x for x in g) for g in groups) or item.get("unresolved")):
        return None
    key = (*fields, tuple(tuple(g) for g in groups))
    if item.get("corruptedMarker", corrupted(key)) != corrupted(key):
        return None
    return key


def trade_note(groups):
    # Diagnostic only. Never strip a section from a lookup or quote key.
    if len(groups) < 3 or len(groups[-1]) != 1:
        return None
    if any(line.startswith(("備註:", "Note:")) for group in groups[:-1] for line in group):
        return None
    line = groups[-1][0]
    if re.fullmatch(r"(?:備註|Note): ~(?:b/o|price) (?:[1-9][0-9]*(?:/[1-9][0-9]*)?|"
                    r"(?:0|[1-9][0-9]*)\.[0-9]*[1-9][0-9]*) [a-z0-9]+(?:[-_][a-z0-9]+)*", line):
        return line
    return None


def difference(key, other):
    if not other:
        return "NO_CLIPBOARD_EVIDENCE"
    if key[:2] != other[:2]:
        return "CLASS_OR_RARITY"
    if key[3][0] != other[3][0]:
        return "BASE"
    if corrupted(key) != corrupted(other):
        return "CORRUPTION"
    left, right = visible(key)[3], visible(other)[3]
    a, b = trade_note(left), trade_note(right)
    if a != b and (left[:-1] if a else left) == (right[:-1] if b else right):
        return "TRADE_NOTE_ONLY"
    return "AFFIX_OR_DESCRIPTION"


def reconcile(db, rows, stash):
    exact, projected, names = defaultdict(list), defaultdict(list), defaultdict(list)
    for r in rows:
        key = r["key"]
        if key:
            exact[key].append(r)
            projected[visible(key)].append(r)
        names[key[2] if key else r["name"]].append(r)
    items, gaps = [], []
    tabs = stash["tabs"]
    if not tabs or stash.get("stashKind", "PERSONAL") != "PERSONAL":
        raise ValueError("PERSONAL_STASH_REQUIRED")
    if stash.get("result") != "COMPLETE" or stash.get("tabCount", len(tabs)) != len(tabs):
        gaps.append(dict(reason="SNAPSHOT_INCOMPLETE"))
    for tab in tabs:
        idx = tab["index"]
        if tab.get("result") != "COMPLETE" or tab.get("items") is None or tab.get("unresolved", []) is None:
            gaps.append(dict(tab=idx, reason=tab.get("result") if tab.get("result") != "COMPLETE"
                             else "MISSING_COVERAGE"))
        for cell in tab.get("unresolved") or []:
            gaps.append(dict(tab=idx, **{k: cell.get(k) for k in ("row", "column", "reason")}))
        for item in tab.get("items") or []:
            out = dict(tab=idx, quote=None, **{k: item[k] for k in
                       ("section", "group", "page", "row", "column", "name", "fingerprint") if k in item})
            items.append(out)
            key = stash_key(item)
            if not key or not item.get("row") or not item.get("column"):
                out.update(status="MISSING_EVIDENCE")
                continue
            out.update(corrupted=corrupted(key), base=key[3][0][0] if key[3][0] else key[2])
            same = exact.get(key, [])
            variants = projected.get(visible(key), [])
            if any(successful(r) for r in same):
                matches, status = same, "EXACT"
            elif len({r["key"] for r in variants if r["key"] != key}) > 1:
                out.update(status="AMBIGUOUS", candidates=len(variants))
                continue
            elif variants:
                matches, status = variants, "VISIBLE_AFFIXES" if len(variants) > len(same) else "EXACT"
            else:
                near = names.get(key[2], [])
                out.update(status="NAME_ONLY" if near else "UNMATCHED", candidates=len(near),
                           differences=Counter(difference(key, r["key"]) for r in near))
                continue
            out.update(status=status, observations=len(matches), lastSeen=matches[0]["observed_at"],
                       quote=quote(db, matches))
            if not out["quote"]:
                out.update(status="NO_SUCCESSFUL_QUOTE", identity=status)
    return dict(mode="STASH", snapshotAt=stash.get("verifiedAt"), gaps=gaps, items=items,
                coverage=Counter(x["status"] for x in items),
                result="PARTIAL" if gaps or any(not x["quote"] or x["quote"]["partial"]
                                                for x in items) else "COMPLETE")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", type=Path, default=DEFAULT_DB)
    parser.add_argument("--league", required=True)
    parser.add_argument("--stash", type=Path)
    parser.add_argument("--name")
    parser.add_argument("--limit", type=int, default=30)
    args = parser.parse_args()
    if not 1 <= args.limit <= 500 or (args.name and args.stash):
        parser.error("use --limit 1..500 and --name only for recent observations")
    try:
        with closing(sqlite3.connect(args.db.expanduser().resolve().as_uri() + "?mode=ro",
                                     uri=True, timeout=3)) as db:
            db.row_factory = sqlite3.Row
            db.execute("PRAGMA query_only=ON")
            db.execute("BEGIN")
            rows = load(db, args.league)
            result = (reconcile(db, rows, json.loads(args.stash.read_bytes())) if args.stash
                      else recent(db, rows, args.limit, args.name))
            result.update(league=args.league, leagueObservations=len(rows), provesOwnership=False,
                          generatedAt=datetime.now(timezone.utc).isoformat())
            print(json.dumps(result, ensure_ascii=False, allow_nan=False))
    except (sqlite3.Error, OSError, ValueError, KeyError, TypeError, AttributeError) as exc:
        print("Price history failed:", exc, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
