"""Paired selection audit. No network, live writes or counterfactual prices."""

import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path
import sqlite3
from statistics import median


def load(path):
    rows = {}
    with path.open() as source:
        for line in source:
            row = json.loads(line)
            key = row["key"]
            if key in rows or bool(row["steps"]) != (row["result"] == "plan"):
                raise ValueError("duplicate or inconsistent replay")
            rows[key] = row
    if not rows:
        raise ValueError("empty replay")
    return rows


def signature(step):
    return tuple(sorted((f["key"], f["min"]) for f in step["filters"]))


def first(row):
    return signature(row["steps"][0]) if row["steps"] else ()


def compare_impact(a, b):
    """Use the same after-snapshot to score the two plans. No price inference."""
    status = Counter()
    changes = Counter()
    slots = Counter()
    diagnostics = {
        name: Counter({"missingAnchor": 0, "crossTier": 0, "fullCombo": 0})
        for name in ("before", "after")
    }
    for k, after in b.items():
        data = after.get("impact", {})
        status[data.get("status", "skipped")] += 1
        stats = data.get("stats", [])
        anchors = {s["key"]: s["floor"] for s in stats if s["floor"]}
        combos = [set(g["keys"]) for g in data.get("combos", [])]
        changes["withBonus"] += any(s["bonus"] for s in stats)
        changes["withAnchor"] += bool(anchors)
        changes["withCombo"] += bool(combos)
        before = a[k]
        if first(before) != first(after):
            changes["firstChanged"] += 1
            changes["firstExpanded"] += len(first(before)) < len(first(after))
            slots[after["slot"]] += 1

        def path(x):
            return [(s.get("role"), signature(s)) for s in x["steps"]]

        changes["planChanged"] += path(before) != path(after)
        for label, row in (("before", before), ("after", after)):
            if not row["steps"]:
                continue
            keys = dict(first(row)).keys()
            metric = diagnostics[label]
            metric["fullCombo"] += any(group <= keys for group in combos)
            metric["missingAnchor"] += not anchors.keys() <= keys
            metric["crossTier"] += any(
                s.get("role") != "reference"
                and len(s["filters"]) == len(keys)
                and any(f["min"] < anchors.get(f["key"], 0) for f in s["filters"])
                for s in row["steps"]
            )
    return dict(status=status, changes=changes, firstChangedBySlot=slots, **diagnostics)


def observed(dbfile, a, b):
    # Only match actual observations, with both the copied item and every
    # filter bound identical. The old low-five sample cannot reconstruct
    # a larger window, different filters or missing seller identities.
    db = sqlite3.connect(dbfile.resolve().as_uri() + "?mode=ro", uri=True)
    counts = Counter()
    keys = set()
    try:
        for raw, request, total, partial, error, priced in db.execute("""
            SELECT c.raw_text, q.request_json, r.match_count, r.partial,
                   r.error, a.median_d IS NOT NULL
            FROM reviewed_rounds a JOIN responses r ON a.response_id=r.event_id
            JOIN price_queries q ON q.check_id=r.check_id AND q.request_id=r.request_id
            JOIN copies c ON c.check_id=r.check_id
            WHERE q.provider='official' AND r.provider='official'
        """):
            key = hashlib.sha256(
                "\n".join(raw.splitlines()).strip().encode()
            ).hexdigest()
            if key not in a:
                continue
            actual = signature(json.loads(request)["request"])
            keys.add(key)
            counts["rounds"] += 1
            counts["oldWithBand"] += priced
            if partial or error:
                counts["incomplete"] += 1
                continue
            for name, rows in [("before", a), ("after", b)]:
                if actual in [signature(r) for r in rows[key]["steps"]]:
                    counts[name + "MatchingConditions"] += 1
                    counts[name + "MatchingSmallWindow"] += int(0 < total <= 5)
    finally:
        db.close()
    return dict(items=len(keys), **counts)


def describe(rows):
    count = Counter(r["result"] for r in rows)
    plans = [r for r in rows if r["steps"]]
    references = sum(r["steps"][0].get("role") == "reference" for r in plans)
    weapons = [
        r
        for r in rows
        if r["category"] == "weapon"
        and r["request"]["rarity"] != "unique"
        and "crit" in r["request"]["metrics"]
        and "dps" in r["request"]["metrics"]
    ]
    return dict(
        count=len(rows),
        plans=count["plan"],
        fullComparisons=len(plans) - references,
        references=references,
        rejected=count["no_match"],
        errors=count["model_error"],
        medianMs=median(r["ms"] for r in rows if r["steps"]) if plans else None,
        oneFilterNonUnique=sum(
            len(first(r)) == 1 and r["request"]["rarity"] != "unique" for r in plans
        ),
        attackWithCrit=len(weapons),
        retainedExactCritAndDamage=sum(
            dict(first(r)).get("crit") == r["request"]["metrics"]["crit"]
            and bool(set(dict(first(r))) & {"dps", "edps", "pdps"})
            for r in weapons
        ),
    )


def compare(a, b, db=None):
    if a.keys() != b.keys():
        raise ValueError("unequal cohorts")
    groups = {}
    flow = Counter()
    same = 0
    for k, x in a.items():
        y = b[k]
        for field in ("cohort", "category", "slot"):
            if x[field] != y[field]:
                raise ValueError("different item classification")
        left, right = x["request"], y["request"]
        if any(
            left.get(f) != right.get(f)
            for f in (
                "rarity",
                "base",
                "name",
                "corrupted",
                "source",
                "advanced",
                "lines",
            )
        ):
            raise ValueError("different item identity")
        flow[x["result"] + "->" + y["result"]] += 1
        same += bool(first(x)) and first(x) == first(y)
        for group in ("all", x["category"], x["cohort"], left["rarity"]):
            groups.setdefault(group, []).append(k)
    out = {
        g: {
            label: describe([rows[k] for k in keys])
            for label, rows in [("before", a), ("after", b)]
        }
        for g, keys in groups.items()
    }
    report = dict(groups=out, flow=dict(flow), sameFirstConditions=same)
    if any("impact" in row for row in b.values()):
        report["impact"] = compare_impact(a, b)
    if db:
        report["archive"] = observed(db, a, b)
    return report


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("before", type=Path)
    cli.add_argument("after", type=Path)
    cli.add_argument("--db", type=Path)
    args = cli.parse_args()
    print(json.dumps(compare(load(args.before), load(args.after), args.db), indent=2))
