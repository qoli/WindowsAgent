"""Simulate whole personal-stash moves. Coordinates here are (column, row)."""

import hashlib
import json
import re
import sys
from dataclasses import dataclass
from functools import lru_cache

from poe2_evidence import StateError, fields, number, read_input, require, utc

SIZES = {"NORMAL": 12, "QUAD": 24}
MAX_STEPS = 20
HEX = re.compile(r"[0-9a-f]{64}")
COMMAND = re.compile(
    r"([^@\x00-\x1f]{1,80})@([1-9]\d?),([1-9]\d?) +to +([1-9]\d?),([1-9]\d?)", re.ASCII
)


def digest(data):
    raw = json.dumps(
        data, ensure_ascii=False, sort_keys=True, separators=(",", ":"), allow_nan=False
    )
    return hashlib.sha256(raw.encode()).hexdigest()


def page_from(snapshot, tab):
    """Keep the selected page's own provenance when other pages came from later scans."""
    require(type(snapshot) is dict and number(tab, 1, 24), "SWAP_PAGE")
    require(snapshot.get("stashKind", "PERSONAL") == "PERSONAL", "SWAP_PERSONAL")
    key = str(tab)
    if "actionId" in snapshot:
        page = snapshot["output"]
        require(
            snapshot["actionId"] == "poe2/stash-withdraw"
            and snapshot["runtime"] == "windows-streaming-action-v1"
            and snapshot["ruleId"] == "PathOfExileSteam.exe"
            and snapshot["state"] == "COMPLETED"
            and page["source"] == "resident-wgc"
            and page["mode"] == "REVIEW"
            and number(page["schemaVersion"], 1, 1)
            and number(page["tabIndex"], tab, tab),
            "SWAP_REVIEW",
        )
        count, pid = page["tabCount"], page["processId"]
        gen, ref = snapshot["ruleVersion"]["generation"], snapshot["invocationId"]
    else:
        if "checkpoint" in snapshot:
            cp = snapshot["checkpoint"]
            require(
                number(cp["format"], 1, 1)
                and cp["states"][key] == "COMPLETE"
                and cp.get("stashKind", "PERSONAL") == "PERSONAL",
                "SWAP_CHECKPOINT",
            )
            count, pid = cp["count"], cp["pid"]
            page, proof = cp["pages"][key], cp["provenance"][key]
            gen, ref = cp["generation"], cp["invocationId"]
        else:
            require(
                number(snapshot["schemaVersion"], 1, 1)
                and snapshot["source"] == "resident-wgc"
                and snapshot["result"] in ("COMPLETE", "PARTIAL")
                and len(snapshot["tabs"]) == snapshot["tabCount"]
                and [p["index"] for p in snapshot["tabs"]]
                == list(range(1, len(snapshot["tabs"]) + 1))
                and tab <= snapshot["tabCount"],
                "SWAP_SNAPSHOT",
            )
            count, pid = snapshot["tabCount"], snapshot["processId"]
            gen, ref = snapshot["ruleVersion"]["generation"], snapshot["invocationId"]
            page = snapshot["tabs"][tab - 1]
            proof = (
                snapshot["pageProvenance"][key]
                if "pageProvenance" in snapshot
                else None
            )
        if "checkpoint" in snapshot or "pageProvenance" in snapshot:
            require(
                type(proof) is dict
                and proof["verifiedAt"] == page["verifiedAt"]
                and proof["sha256"] == digest(page),
                "SWAP_PROVENANCE",
            )
            gen, ref = proof["generation"], proof["invocationId"]
        require(
            number(page["index"], tab, tab)
            and page["slotsChecked"] == SIZES.get(page["layout"], 0) ** 2,
            "SWAP_COVERAGE",
        )
    require(
        page.get("stashKind", "PERSONAL") == "PERSONAL"
        and page["layout"] in SIZES
        and page["result"] == "COMPLETE"
        and page["unresolved"] == []
        and number(count, tab, 24)
        and number(pid)
        and HEX.fullmatch(gen)
        and re.fullmatch(r"act_[a-zA-Z0-9_-]{1,80}", ref),
        "SWAP_PAGE",
    )
    utc(page["verifiedAt"])
    evidence = dict(
        layout=page["layout"],
        tabIndex=tab,
        tabCount=count,
        processId=pid,
        generation=gen,
        verifiedAt=page["verifiedAt"],
        invocationId=ref,
    )
    return evidence, Board(SIZES[page["layout"]], page["items"])


@dataclass(frozen=True)
class Item:
    name: str
    width: int
    height: int
    fingerprint: str


def mask(n, pos, width, height):
    x, y = pos
    require(number(x, 1, n - width + 1) and number(y, 1, n - height + 1), "SWAP_BOUNDS")
    row = ((1 << width) - 1) << (x - 1)
    return sum(row << (r * n) for r in range(y - 1, y - 1 + height))


@lru_cache(maxsize=16)
def rectangles(n, w, h):
    return tuple(
        ((x, y), mask(n, (x, y), w, h))
        for y in range(1, n + 2 - h)
        for x in range(1, n + 2 - w)
    )


def footprint(n, pos, item):
    return mask(n, pos, item.width, item.height)


def occupied(n, entries):
    used = 0
    for pos, item in entries:
        part = footprint(n, pos, item)
        require(not used & part, "SWAP_OVERLAP")
        used |= part
    return used


def grid(n, bits):
    return format(bits, f"0{n * n}b")[::-1].translate(str.maketrans("01", "EO"))


class Board:
    def __init__(self, n, records):
        self.n, self.items = n, {}
        require(isinstance(records, list) and len(records) <= n * n, "SWAP_ITEMS")
        for raw in records:
            pos = (raw["column"], raw["row"])
            item = Item(raw["name"], raw["width"], raw["height"], raw["fingerprint"])
            require(
                isinstance(item.name, str)
                and 1 <= len(item.name) <= 80
                and number(item.width, 1, 2)
                and number(item.height, 1, 4)
                and HEX.fullmatch(item.fingerprint)
                and pos not in self.items,
                "SWAP_ITEM",
            )
            self.items[pos] = item
        self.used = occupied(n, self.items.items())

    def targets(self, commands):
        require(
            isinstance(commands, list) and 1 <= len(commands) <= MAX_STEPS, "SWAP_MOVES"
        )
        goals = {}
        for line in commands:
            match = COMMAND.fullmatch(line) if isinstance(line, str) else None
            require(match, "SWAP_SYNTAX")
            name, x, y, tx, ty = match.groups()
            pos, dest = (int(x), int(y)), (int(tx), int(ty))
            require(pos in self.items and self.items[pos].name == name, "SWAP_SOURCE")
            require(pos not in goals, "SWAP_DUPLICATE")
            goals[pos] = dest
        # Every explicit source is relative to the original board, including in cycles.
        for src, dst in list(goals.items()):
            if dst in self.items and dst not in goals:
                goals[dst] = src
        return goals

    def clear(self, rect):
        fields(rect, ("x", "y", "width", "height"))
        w, h = rect["width"], rect["height"]
        require(number(w, 1, self.n) and number(h, 1, self.n), "SWAP_BOUNDS")
        zone = mask(self.n, (rect["x"], rect["y"]), w, h)
        needed = (self.used & zone).bit_count()
        available = self.n**2 - (self.used | zone).bit_count()
        if needed > available:
            problem = StateError("SWAP_CAPACITY")
            problem.detail.update(
                requiredFreeCells=needed,
                availableFreeCells=available,
                shortfall=needed - available,
            )
            raise problem
        chosen = [
            (p, i) for p, i in self.items.items() if footprint(self.n, p, i) & zone
        ]
        require(len(chosen) <= MAX_STEPS, "SWAP_STEP_LIMIT")
        chosen.sort(
            key=lambda pair: (-pair[1].width * pair[1].height, pair[0][1], pair[0][0])
        )
        # Only stationary items constrain the final packing. When an item
        # straddles the boundary, its outside cells become usable too. The
        # separate scheduler must prove those cells are free BEFORE each pickup.
        moving = occupied(self.n, chosen)
        take, seen = budget(), set()

        def place(k, used, goals):
            if (k, used) in seen:
                return None
            take()
            seen.add((k, used))
            if k == len(chosen):
                return goals
            src, item = chosen[k]
            options = rectangles(self.n, item.width, item.height)
            for reuse in (False, True):
                for dst, bits in options:
                    if used & bits or bool(moving & bits) != reuse:
                        continue
                    found = place(k + 1, used | bits, {**goals, src: dst})
                    if found is not None:
                        return found
            return None

        result = place(0, (self.used ^ moving) | zone, {})
        require(result is not None, "SWAP_NO_PACKING")
        return result


def budget():
    count = 0

    def tick():
        nonlocal count
        count += 1
        require(count <= 30000, "SWAP_SEARCH_LIMIT")

    return tick


def schedule(board, goals):
    """Search whole-object moves, preferring final cells over scratch cells."""
    n, items = board.n, board.items
    start = tuple(goals)
    end = tuple(goals.values())
    require(len(start) <= MAX_STEPS, "SWAP_STEP_LIMIT")
    final = occupied(n, ((goals.get(p, p), i) for p, i in items.items()))
    pieces = [items[p] for p in start]
    dest = [footprint(n, p, i) for p, i in zip(end, pieces)]
    take, seen = budget(), {}

    def search(current, used, remaining):
        if current == end:
            return []
        pending = [i for i, p in enumerate(current) if p != end[i]]
        if remaining < len(pending) or seen.get(current, -1) >= remaining:
            return None
        seen[current] = remaining
        take()
        ready = [i for i in pending if not dest[i] & used]
        wanted = sum(dest[i] for i in pending)  # Final rectangles are disjoint.

        def candidates():
            for i in ready:
                yield i, end[i], dest[i]
            if remaining == len(pending):
                return
            # Stage only a blocker. Keep every spare target available if possible.
            for spare in (True, False):
                for i in pending:
                    obj = pieces[i]
                    if not footprint(n, current[i], obj) & wanted:
                        continue
                    for p, bits in rectangles(n, obj.width, obj.height):
                        if (
                            not (used & bits)
                            and (not (final & bits)) == spare
                            and p != end[i]
                        ):
                            yield i, p, bits

        for i, target, bits in candidates():
            src, item = current[i], pieces[i]
            next_cells = (used ^ footprint(n, src, item)) | bits
            rest = search(
                current[:i] + (target,) + current[i + 1 :], next_cells, remaining - 1
            )
            if rest is not None:
                return [(i, src, target)] + rest
        return None

    path = search(start, board.used, MAX_STEPS)
    require(path is not None, "SWAP_NO_ROUTE_WITHIN_BUDGET")
    steps = []
    for i, (x, y), (tx, ty) in path:
        obj = pieces[i]
        steps.append(
            dict(
                row=y,
                column=x,
                toRow=ty,
                toColumn=tx,
                width=obj.width,
                height=obj.height,
                fingerprint=obj.fingerprint,
            )
        )
    return steps, final


def simulate(board, steps):
    """Replay from scratch with measured origins, including duplicate visible copies."""
    items = board.items.copy()
    grids = [grid(board.n, board.used)]
    for step in steps:
        src = (step["column"], step["row"])
        dst = (step["toColumn"], step["toRow"])
        obj = items[src]
        require(
            (obj.fingerprint, obj.width, obj.height)
            == (step["fingerprint"], step["width"], step["height"]),
            "SWAP_STEP",
        )
        bits = occupied(board.n, [*items.items(), (dst, obj)])
        items[dst] = items.pop(src)
        grids.append(grid(board.n, bits ^ footprint(board.n, src, obj)))
    return items, grids


def plan(request):
    evidence, board = page_from(request["snapshot"], request["tabIndex"])
    require(("moves" in request) != ("clear" in request), "SWAP_TARGETS")
    goals = (
        board.targets(request["moves"])
        if "moves" in request
        else board.clear(request["clear"])
    )
    goals = {src: dst for src, dst in goals.items() if src != dst}
    steps, final = schedule(board, goals)
    result, grids = simulate(board, steps)
    require(
        result == {goals.get(p, p): i for p, i in board.items.items()}
        and grids[-1] == grid(board.n, final),
        "SWAP_PREDICTION",
    )
    changes = [
        {"name": board.items[src].name, "from": list(src), "to": list(dst)}
        for src, dst in goals.items()
    ]
    preview = dict(
        result="PLANNED" if steps else "UNCHANGED",
        page=evidence,
        changes=changes,
        steps=steps,
        before=grids[0],
        after=grids[-1],
        freeCells=grids[-1].count("E"),
        itemCount=len(result),
    )
    identities = [[x, y, vars(obj)] for (x, y), obj in sorted(board.items.items())]
    preview["planId"] = digest([preview, identities])
    return preview, result, grids


def verify(preview, predicted, review, execution=None):
    old = preview["page"]
    require(review.get("actionId") == "poe2/stash-withdraw", "SWAP_REVIEW")
    new, board = page_from(review, old["tabIndex"])
    require(
        all(old[k] == new[k] for k in ("layout", "tabCount", "processId", "generation"))
        and old["invocationId"] != new["invocationId"]
        and utc(old["verifiedAt"]) < utc(new["verifiedAt"]),
        "SWAP_REVIEW_IDENTITY",
    )
    require(board.items == predicted, "SWAP_REVIEW_MISMATCH")
    result = dict(
        result="MATCHED",
        page=new,
        planId=preview["planId"],
        itemCount=len(predicted),
        freeCells=preview["freeCells"],
    )
    if execution is not None:
        progress = execution["progress"]
        output = execution["output"]
        ref = execution["invocationId"]
        require(
            execution["actionId"] == "poe2/stash-swap"
            and execution["ruleId"] == "PathOfExileSteam.exe"
            and execution["runtime"] == "windows-streaming-action-v1"
            and execution["state"] == progress["terminal"] == "COMPLETED"
            and execution["ruleVersion"]["generation"] == new["generation"]
            and ref == progress["invocationId"]
            and ref not in (new["invocationId"], old["invocationId"])
            and preview["planId"] == progress["planId"]
            and output["result"] == "VERIFIED"
            and output["processId"] == new["processId"]
            and output["tabIndex"] == new["tabIndex"]
            and output["completed"] == progress["completed"] == len(preview["steps"])
            and output["occupancy"] == preview["after"]
            and output["verifiedAt"] == progress["observedAt"]
            and utc(old["verifiedAt"])
            < utc(output["verifiedAt"])
            < utc(new["verifiedAt"]),
            "SWAP_EXECUTION_MISMATCH",
        )
        result["verifiedInvocationId"] = ref
    return result


def run(mode, request):
    extra = {
        "plan": [],
        "verify": ["planId", "review"],
        "recover": ["planId"],
        "apply": ["planId", "capture", "modifier", "confirmation"],
    }
    optional = ["moves", "clear"]
    if mode == "verify":
        optional.append("execution")
    fields(request, ["snapshot", "tabIndex", *extra[mode]], optional)
    preview, predicted, grids = plan(request)
    if mode == "plan":
        return preview
    require(request["planId"] == preview["planId"], "SWAP_PLAN_CHANGED")
    if mode == "verify":
        if "execution" in request:
            require(type(request["execution"]) is dict, "SWAP_EXECUTION_MISMATCH")
        return verify(preview, predicted, request["review"], request.get("execution"))
    require(preview["result"] == "PLANNED", "SWAP_UNCHANGED")
    from poe2_swap import execute

    return execute(mode, request, preview, grids)


if __name__ == "__main__":
    try:
        data = read_input(sys.stdin.buffer, limit=32 << 20)
        print(json.dumps(run(sys.argv[1], data), ensure_ascii=False, allow_nan=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail, ensure_ascii=False))
    except (
        KeyError,
        TypeError,
        AttributeError,
        IndexError,
        ValueError,
        OSError,
    ) as error:
        sys.exit(json.dumps(dict(code="SWAP_INPUT_OR_STORAGE", message=str(error))))
