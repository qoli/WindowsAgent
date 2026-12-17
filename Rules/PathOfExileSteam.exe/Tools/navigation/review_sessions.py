"""Offline event review for matched endgame instances, with no PC access."""

import argparse
import collections
import hashlib
import json
import math
from pathlib import Path
import random
import statistics

CATEGORIES = {"navigation", "progress", "other", "unclear"}
ARMS = ("visible", "hidden")
MODES = {
    "MAP",
    "HIDE",
    "HUB",
    "STILL",
    "LOCK",
    "RETURN",
    "EXPLORE",
    "LANDMARK",
    "RECHECK",
    "NO_ROUTE",
}


def require(test, label):
    if not test:
        raise ValueError(label)


def number(n):
    return type(n) is int


def windows(keys):
    result = []
    for t in sorted(keys):
        if not result or t != result[-1][1] + 1:
            result.append([t, t])
        else:
            result[-1][1] = t
    return result


def make_index(log, first=None, last=None):
    # Require the identical exported replay pipeline in BOTH arms.
    rows = {}
    previous = None
    for line in log.splitlines():
        row = json.loads(line)
        require(isinstance(row, dict), "expected a decision object")
        t = row.get("T")
        require(
            number(t)
            and isinstance(row.get("Mode"), str)
            and row["Mode"] in MODES
            and "decision" not in row,
            "expected an offline navigation decision stream",
        )
        require(previous is None or t > previous, "non-increasing slot")
        previous = t
        if (first is None or t >= first) and (last is None or t <= last):
            rows[t] = row["Mode"]
    require(rows, "no slots")
    start = min(rows) if first is None else first
    stop = max(rows) if last is None else last
    require(0 < stop - start + 1 <= 86400, "invalid review interval")
    missing = windows(set(range(start, stop + 1)) - rows.keys())
    candidates = windows(t for t, mode in rows.items() if mode == "MAP")
    return dict(
        schema=1,
        cohort="unreviewed",
        instance="",
        pair="",
        layout="",
        arm="",
        start=start,
        stop=stop,
        sha256=hashlib.sha256(log).hexdigest(),
        missing=missing,
        exclude=[],
        candidates=candidates,
        events=[dict(first=a, last=b, purpose="unreviewed") for a, b in candidates],
        finished=None,
        verified=False,
    )


def travel(log, first=None, last=None):
    """Estimate repeated centreline distance only on measured V9 steps."""
    index = make_index(log, first, last)
    # Index observed segments by their bounding boxes. A perpendicular
    # crossing doesn't count. A return in the opposite direction does.
    bins = collections.defaultdict(list)
    tolerance = 12
    direction_limit = math.sqrt(0.5)

    def cells(a, b):
        return range(
            math.floor((min(a, b) - tolerance) / 32),
            math.floor((max(a, b) + tolerance) / 32) + 1,
        )

    prior = None
    segment = None
    segments = steps = unlinked = stationary = 0
    length = repeated = 0.0
    for line in log.splitlines():
        row = json.loads(line)
        t = row["T"]
        if t < index["start"] or t > index["stop"]:
            continue
        require(
            type(row.get("Linked")) is bool and number(row.get("Segment")),
            "expected a V9 replay with explicit step links",
        )
        if segment != row["Segment"]:
            bins.clear()
            prior = None
            segment = row["Segment"]
            segments += 1
        if row["Mode"] in {"HIDE", "HUB", "MAP"}:
            prior = None
            continue
        x, y = row["P"]["X"], row["P"]["Y"]
        require(
            all(type(n) in (int, float) and math.isfinite(n) for n in (x, y)),
            "invalid position",
        )
        before, prior = prior, (t, x, y)
        if before is None or not row["Linked"] or before[0] + 1 != t:
            unlinked += 1
            continue
        _, x0, y0 = before
        dx, dy = x - x0, y - y0
        distance = math.hypot(dx, dy)
        require(distance <= 67.001 and row["Mode"] != "LOCK", "invalid step link")
        if distance < 8:
            stationary += 1
            continue
        steps += 1
        length += distance
        ux, uy = dx / distance, dy / distance
        samples = math.ceil(distance / 4)
        for j in range(samples):
            px = x0 + (j + 0.5) * dx / samples
            py = y0 + (j + 0.5) * dy / samples
            for a, b, u, v, size in bins.get((px // 32, py // 32), ()):
                if abs(ux * u + uy * v) < direction_limit:
                    continue
                along = (px - a) * u + (py - b) * v
                across = (px - a) * v - (py - b) * u
                if 0 <= along <= size and abs(across) <= tolerance:
                    repeated += distance / samples
                    break

        for i in cells(x0, x):
            for j in cells(y0, y):
                bins[i, j].append((x0, y0, ux, uy, distance))

    return dict(
        start=index["start"],
        stop=index["stop"],
        sha256=index["sha256"],
        missing=index["missing"],
        segments=segments,
        measuredSteps=steps,
        unlinkedPositions=unlinked,
        subThresholdSteps=stationary,
        measuredPx=round(length, 2),
        repeatedPx=round(repeated, 2),
        repeatedShare=round(repeated / length, 5) if length else None,
    )


def review(item):
    require(
        isinstance(item, dict)
        and number(item.get("schema"))
        and item["schema"] == 1
        and item.get("verified") is True,
        "review required",
    )
    require(
        item["cohort"] == "endgame",
        "exclude development, campaign and synthetic traces",
    )
    require(
        item["arm"] in ARMS and type(item["finished"]) is bool,
        "arm or completion missing",
    )
    for k in ["instance", "pair", "layout", "sha256"]:
        require(isinstance(item[k], str) and item[k].strip(), "missing " + k)
    require(
        len(item["sha256"]) == 64
        and all(x in "0123456789abcdef" for x in item["sha256"]),
        "invalid replay digest",
    )
    require(
        isinstance(item["events"], list) and isinstance(item["exclude"], list),
        "events and exclude must be lists",
    )
    start, stop = item["start"], item["stop"]
    require(
        number(start) and number(stop) and 0 < stop - start + 1 <= 86400, "bad interval"
    )
    require(
        item["missing"] == [],
        "incomplete time series; keep this map out of paired scoring",
    )
    seconds = set(range(start, stop + 1))
    for a, b in item["exclude"]:
        require(number(a) and number(b) and start <= a <= b <= stop, "bad exclusion")
        selection = set(range(a, b + 1))
        require(selection <= seconds, "overlapping exclusion")
        seconds -= selection
    require(seconds, "empty exposure")
    counts = collections.Counter()
    duration = 0
    prev = start - 2
    for event in item["events"]:
        require(isinstance(event, dict), "expected an event object")
        a, b, kind = event["first"], event["last"], event["purpose"]
        require(
            isinstance(kind, str) and kind in CATEGORIES,
            "classify events, reject false positives and add missed openings",
        )
        require(
            number(a) and number(b) and start <= a <= b <= stop and a > prev + 1,
            "event out of bounds, duplicated, overlapping or not merged",
        )
        require(set(range(a, b + 1)) <= seconds, "event overlaps exclusion")
        counts[kind] += 1
        duration += b - a + 1
        prev = b
    n = sum(counts.values())
    return dict(
        instance=item["instance"],
        pair=item["pair"],
        arm=item["arm"],
        layout=item["layout"],
        activeSeconds=len(seconds),
        allOpens=n,
        findOpens=counts["navigation"],
        progressOpens=counts["progress"],
        otherOpens=counts["other"],
        unclear=counts["unclear"],
        openSeconds=duration,
        findPer10m=600 * counts["navigation"] / len(seconds),
        allPer10m=600 * n / len(seconds),
        openSecondsPer10m=600 * duration / len(seconds),
        finished=int(item["finished"]),
    )


def compare(items):
    groups = collections.defaultdict(dict)
    used = set()
    sources = collections.defaultdict(list)
    for item in items:
        r = review(item)
        require(r["instance"] not in used, "same map instance reused")
        used.add(r["instance"])
        for a, b in sources[item["sha256"]]:
            require(item["stop"] < a or item["start"] > b, "overlap in shared replay")
        sources[item["sha256"]].append((item["start"], item["stop"]))
        pair = groups[r["pair"]]
        require(r["arm"] not in pair, "duplicate treatment in pair")
        pair[r["arm"]] = r
    require(groups, "no complete pairs")
    for pair in groups.values():
        require(set(pair) == set(ARMS), "missing whole-map control")
        require(
            pair["visible"]["layout"] == pair["hidden"]["layout"],
            "different layout strata",
        )
    differences = {}
    for key in ("findPer10m", "allPer10m", "openSecondsPer10m", "finished"):
        ds = [q["visible"][key] - q["hidden"][key] for q in groups.values()]
        differences[key] = dict(
            visibleMinusHidden=statistics.mean(ds),
            negative=sum(d < 0 for d in ds),
            equal=ds.count(0),
            positive=sum(d > 0 for d in ds),
        )
    return dict(pairCount=len(groups), perPair=groups, differences=differences)


def assignment(pairs, seed):
    require(1 <= pairs <= 10000, "invalid number of pairs")
    rng = random.Random(seed)
    return [
        dict(pair=f"pair_{k + 1:03}", order=rng.sample(ARMS, 2)) for k in range(pairs)
    ]


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    sp = ap.add_subparsers(dest="cmd", required=True)
    for command in ("index", "travel"):
        p = sp.add_parser(command)
        p.add_argument("log", type=Path)
        p.add_argument("--first", type=int)
        p.add_argument("--last", type=int)
    p = sp.add_parser(
        "score", help="report one reviewed map without estimating an effect"
    )
    p.add_argument("form", type=Path)
    p = sp.add_parser("compare")
    p.add_argument("forms", nargs="+", type=Path)
    p = sp.add_parser("order")
    p.add_argument("--pairs", type=int, required=True)
    p.add_argument("--seed", type=int, required=True)
    args = ap.parse_args()
    try:
        if args.cmd == "index":
            res = make_index(args.log.read_bytes(), args.first, args.last)
        elif args.cmd == "travel":
            res = travel(args.log.read_bytes(), args.first, args.last)
        elif args.cmd == "score":
            res = review(json.loads(args.form.read_text(encoding="utf8")))
        elif args.cmd == "compare":
            res = compare(
                [json.loads(f.read_text(encoding="utf8")) for f in args.forms]
            )
        else:
            res = assignment(args.pairs, args.seed)
    except (KeyError, TypeError, ValueError, OSError) as e:
        ap.error(str(e))
    print(json.dumps(res, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
