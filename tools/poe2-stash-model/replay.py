"""Offline geometry experiment for the PoE2 stash landing planner."""
import argparse
from collections import Counter
import json
from pathlib import Path
from random import Random
from types import SimpleNamespace

PLAN = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe/Actions/stash-plan/main.star"
LAYOUTS = {"NORMAL": 12, "QUAD": 24}


def split_model(seed, validation=False):
    # This pure Rule is also valid Python. Only load the repository entrypoint.
    plan = SimpleNamespace()
    exec(compile(PLAN.read_text(encoding="utf-8"), str(PLAN), "exec"), vars(plan))
    rng = Random(seed)
    other = Random(seed + 1)
    held = {}
    for shape, groups in plan.PROTOTYPES.items():
        values = sorted({v for _, rows in groups for v in rows})
        selected = set(rng.sample(values, max(1, len(values) // 5)))
        if validation:
            remaining = sorted(set(values) - selected)
            selected = set(other.sample(remaining, len(selected)))
        held[shape] = sorted(selected)
        plan.PROTOTYPES[shape] = [(kind, [v for v in rows if v not in selected])
                                  for kind, rows in groups if any(v not in selected for v in rows)]
    return plan, held


def cells(i, w, h, size):
    return [i + y * size + x for y in range(h) for x in range(w)]


def stride(w, h):
    return 50 if w == 1 and h <= 2 else 30


def generate(held, size, density, noise, seed):
    # Use separate randomness so clean and noisy pages have identical geometry.
    rng, flips = Random(seed), Random(seed + 100000)
    grid, truth = [-1] * (size * size), set()
    for i in range(len(grid)):
        if grid[i] != -1 or rng.random() >= density:
            continue
        fits = [(w, h) for w, h in held if i % size + w <= size and i // size + h <= size
                and all(grid[j] == -1 for j in cells(i, w, h, size))]
        w, h = rng.choice(fits)
        truth.add((i, w, h))
        value = rng.choice(held[w, h])
        bits = stride(w, h)
        for j in reversed(cells(i, w, h, size)):
            mask = sum(1 << b for b in range(bits) if flips.random() < noise)
            grid[j] = (value & ((1 << bits) - 1)) ^ mask
            value >>= bits
    return grid, truth


def baseline(plan, layout, grid):
    ctx = SimpleNamespace(inputs={"layout": layout, "profiles": grid})
    return {(p["index"] - 1, p["width"], p["height"]) for p in plan.main(ctx)["origins"]
            if p["width"] and p["height"]}


def candidates(plan, grid, size):
    # Each proposal has a bit mask, total cost and optional rectangle.
    result = {}
    for i, value in enumerate(grid):
        if value < 0:
            continue
        choices = [(1 << i, 350, None)]  # Leave a cell unresolved.
        for (w, h), groups in plan.PROTOTYPES.items():
            if i % size + w > size or i // size + h > size:
                continue
            indices = cells(i, w, h, size)
            if any(grid[j] < 0 for j in indices):
                continue
            bits, vector = stride(w, h), 0
            for j in indices:
                vector = (vector << bits) | (grid[j] & ((1 << bits) - 1))
            total = bits * len(indices)
            _, error, _ = plan.nearest(vector, groups, total)
            if error <= 190:
                cost = error + plan.PENALTY[total] if error else 0
                choices.append((sum(1 << j for j in indices), cost * len(indices), (i, w, h)))
        result[i] = choices
    return result


def normalize(options):
    # Subtract a common per-cell lower bound. Complete covers all pay the
    # same offset, but partial states covering more cells aren't overcharged.
    floor = {i: 350 for i in options}
    for choices in options.values():
        for mask, cost, _ in choices:
            for j in bits_set(mask):
                floor[j] = min(floor[j], cost // mask.bit_count())
    return {i: [(mask, cost - sum(floor[j] for j in bits_set(mask)), rect)
                for mask, cost, rect in choices] for i, choices in options.items()}


def bits_set(mask):
    while mask:
        bit = mask & -mask
        yield bit.bit_length() - 1
        mask ^= bit


def solve(options, width):
    # Equal occupied masks have identical futures. Keep consensus on exact ties.
    states = {0: (0, frozenset())}
    for i, choices in options.items():
        next_states = {}
        for used, (score, rects) in states.items():
            for mask, cost, rect in ([(0, 0, None)] if used & (1 << i) else choices):
                if used & mask:
                    continue
                key = (used | mask) & ~(1 << i)
                value = score + cost
                old = next_states.get(key)
                if old and old[0] < value:
                    continue
                take = rects | {rect} if rect else rects
                if old and old[0] == value:
                    take = take & old[1]
                next_states[key] = (value, take)
        states = dict(sorted(next_states.items(), key=lambda pair: pair[1][0])[:width])
    return states[0][1]


def measure(truth, predicted):
    return Counter(pages=1, reference=len(truth), matched=len(truth & predicted),
                   extra=len(predicted - truth), missed=len(truth - predicted),
                   exact_pages=int(truth == predicted))


def experiment(count, seed, validation=False):
    plan, held = split_model(seed, validation)
    report = {}
    for layout, size in LAYOUTS.items():
        for density in (0.25, 1.0):
            for noise in (0, 0.05):
                totals = {k: Counter() for k in ("planner", "raw64", "beam1", "beam64", "agreement")}
                for n in range(count):
                    grid, truth = generate(held, size, density, noise, seed + n + (1000000 if validation else 0))
                    first = baseline(plan, layout, grid)
                    options = candidates(plan, grid, size)
                    normalized = normalize(options)
                    beam = solve(normalized, 64)
                    for key, result in (("planner", first), ("raw64", solve(options, 64)),
                                        ("beam1", solve(normalized, 1)), ("beam64", beam),
                                        ("agreement", first & beam)):
                        totals[key].update(measure(truth, result))
                report[f"{layout} fill={density} noise={noise}"] = totals
    return report


def rectangles(rows, size, proposals=False):
    result, used = set(), set()
    for row in rows:
        r, c, w, h = (row[k] for k in ("row", "column", "width", "height"))
        if not (1 <= r <= size and 1 <= c <= size):
            raise ValueError("Invalid origin")
        if proposals and w == h == 0:
            continue
        if not (1 <= w <= size-c+1 and 1 <= h <= size-r+1):
            raise ValueError("Invalid rectangle")
        i = (r-1)*size + c-1
        region = cells(i, w, h, size)
        if used.intersection(region):
            raise ValueError("Overlapping rectangles")
        used.update(region)
        result.add((i, w, h))
    return result


def audit(data):
    # Only compare complete pages. The scanner output is a dependent reference.
    counts = Counter()
    for tab in data.get("stash", data)["tabs"]:
        if tab["layout"] not in LAYOUTS:
            counts["special"] += 1
            continue
        if tab["result"] != "COMPLETE" or tab["unresolved"]:
            counts["partial"] += 1
            continue
        size = LAYOUTS[tab["layout"]]
        points = tab["landingPlan"]["points"]
        counts["abstentions"] += sum(p["width"] == p["height"] == 0 for p in points)
        counts.update(measure(rectangles(tab["items"], size), rectangles(points, size, True)))
    return counts


def summarize(report):
    totals = {}
    for condition in report.values():
        for name, counts in condition.items():
            totals.setdefault(name, Counter()).update(counts)
    for counts in totals.values():
        matched = counts["matched"]
        proposals = matched + counts["extra"]
        counts["precision"] = matched / proposals if proposals else None
        counts["recall"] = matched / counts["reference"] if counts["reference"] else None
    return totals


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pages", type=int, default=5, help="pages per condition")
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--snapshot", type=Path, action="append", default=[])
    parser.add_argument("--validation", action="store_true", help="use disjoint validation profiles")
    args = parser.parse_args()
    if args.pages < 0:
        parser.error("negative page count")
    audits = [audit(json.loads(p.read_bytes())) for p in args.snapshot]
    report = experiment(args.pages, args.seed, args.validation) if args.pages else {}
    print(json.dumps(dict(seed=args.seed, validation=args.validation, audits=audits,
                          totals=summarize(report), synthetic=report), indent=2))
