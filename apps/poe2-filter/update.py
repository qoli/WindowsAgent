"""One-shot 4-hour freshness check, rebuild and validation. No scheduler, login or game control."""

import argparse
import csv
import io
import json
import os
import sys
import tempfile
import time
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path

from build import ROOT, generate
from guide import render
from journal import Journal, inspect_log, iso
from market import require
from neversink import VERSION, REVISION
from policy import FLOOR, HIGHLIGHT, PRICE_TABLE, PRICED
from sources import check_snapshot, obtain
from tables import decision_list, label, price_csv
from verify import verify
from versions import BLUE12, BLUE12_MARKET, FIRST, SEED, filename, sha, target, version

INTERVAL = 4 * 60 * 60
COMMON = (
    "market.json",
    PRICE_TABLE,
    "Guide.html",
    "Latest-changes.csv",
    "Last-update.json",
)


def serialized(x):
    return (
        json.dumps(x, ensure_ascii=False, sort_keys=True, allow_nan=False, separators=(",", ":"))
        + "\n"
    ).encode()


def stamp(ts):
    return datetime.fromtimestamp(ts, timezone.utc).isoformat(timespec="seconds")


def due(ts, now):
    require(now >= ts, "system clock earlier than stored market snapshot")
    return max(0, ts + INTERVAL - now)


def records(m):
    return {(b, k): (decisions, q["ex"]) for b, cls, k, decisions, q in decision_list(m) if q}


def delta(old, new):
    before = records(old) if old else {}
    after = records(new)
    buf = io.StringIO(newline="")
    writer = csv.writer(buf)
    writer.writerow(
        ["BaseType", "組別", "之前 E", "現在 E", "之前白底", "目前白底", "之前藍底", "目前藍底"]
    )
    counts = dict(
        crossedUp=0,
        crossedDown=0,
        newQuotes=0,
        withdrawn=0,
        otherChanges=0,
        highlightUp=0,
        highlightDown=0,
    )
    for key in sorted(set(after) | set(before)):
        missing = (("native", "native"), None)
        a, v = before.get(key, missing)
        b, w = after.get(key, missing)
        if a == b and v == w:
            continue
        row = (
            "newQuotes"
            if v is None
            else "withdrawn"
            if w is None
            else "crossedUp"
            if "hide" in a and "base" in b and v < FLOOR <= w
            else "crossedDown"
            if "base" in a and "hide" in b and w < FLOOR <= v
            else "otherChanges"
        )
        counts[row] += 1
        if v is not None and w is not None:
            counts["highlightUp"] += int(v < HIGHLIGHT <= w)
            counts["highlightDown"] += int(w < HIGHLIGHT <= v)
        writer.writerow(
            [*key, v, w, label(a[0], v), label(b[0], w), label(a[1], v), label(b[1], w)]
        )
    return counts, buf.getvalue().encode("utf-8-sig")


def package(m, old=None, mode="initial", *, number=SEED):
    require(number >= SEED, "cannot mint a legacy version")
    name = filename(number)
    check_snapshot(m)
    # Render from the persisted key order, even if upstream returns tied rows or varying bands.
    saved_market = serialized(m)
    m = json.loads(saved_market)
    source = generate(m)
    checks = verify(source, m)
    change, report = delta(old, m)
    body = source.encode("utf8")
    result = dict(
        mode=mode,
        league=m["league"],
        thresholdE=FLOOR,
        highlightE=HIGHLIGHT,
        created=stamp(m["ts"]),
        nextDue=stamp(m["ts"] + INTERVAL),
        normalGroups=sum(map(len, m["normal"].values())),
        specialGroups=sum(map(len, m["exceptional"].values())),
        upstream=VERSION,
        revision=REVISION,
        strictness="NS4.5",
        whiteOnly=False,
        pricedRarities=PRICED,
        version=number,
        file=name,
        filterSHA256=sha(body),
        matrix=change,
        validation=checks,
    )
    return {
        "market.json": saved_market,
        PRICE_TABLE: price_csv(m),
        "Guide.html": render(m, source, checks, name).encode("utf-8"),
        "Latest-changes.csv": report,
        "Last-update.json": serialized(result),
        name: body,
    }


def atomic(path, payload):
    path.parent.mkdir(exist_ok=True)
    require(not path.is_symlink(), "refuse to replace a symlink")
    fd, src = tempfile.mkstemp(dir=path.parent, prefix=".ange-", suffix=".tmp")
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(payload)
            f.flush()
            os.fsync(f.fileno())
        require(Path(src).read_bytes() == payload, "staging mismatch")
        os.replace(src, path)
    finally:
        Path(src).unlink(missing_ok=True)


def read_set(folder):
    require(not folder.is_symlink(), "unexpected output directory")
    info = folder / "Last-update.json"
    require(not info.is_symlink(), "unexpected receipt link")
    keys = COMMON
    if info.is_file():
        keys += (target({info.name: info.read_bytes()}),)
    for k in keys:
        require(not (folder / k).is_symlink(), "file links unsupported")
    return {k: (folder / k).read_bytes() for k in keys if (folder / k).is_file()}


def validate_set(files):
    key = target(files)
    require(set(files) == set(COMMON) | {key}, "incomplete managed edition")
    m = check_snapshot(json.loads(files["market.json"]))
    metadata = json.loads(files["Last-update.json"])
    digest = sha(files[key])
    require(digest == metadata["filterSHA256"], "NS4.5 was edited manually; preserving it")
    if version(files) == FIRST:
        require(
            digest == BLUE12 and sha(files["market.json"]) == BLUE12_MARKET, "wrong v005 reference"
        )
    else:
        require(files[key] == generate(m).encode("utf-8"), "snapshot and filter differ")
    return m


def replace_set(folder, next_files, previous):
    """Publish the new file before retiring the exact earlier managed copy."""
    require(read_set(folder) == previous, "edition changed while refreshing")
    old = target(previous) if previous else None
    new = target(next_files) if next_files else None
    if new and old != new:
        path = folder / new
        require(
            not path.exists() and not path.is_symlink(), "version exists or was edited manually"
        )
    written = []
    try:
        # Publish the receipt only after its filter and all of its sidecars exist.
        keys = [new, *COMMON] if new else []
        for k in keys:
            dest = folder / k
            require(not dest.is_symlink(), "unexpected output link")
            require(
                dest.read_bytes() == previous[k] if k in previous else not dest.exists(),
                "file changed during publication",
            )
            atomic(dest, next_files[k])
            written.append(k)
        for k in previous.keys() - next_files.keys():
            dest = folder / k
            require(
                not dest.is_symlink() and dest.read_bytes() == previous[k],
                "file changed during retirement",
            )
            dest.unlink()
            written.append(k)
        require(read_set(folder) == next_files, "read-back mismatch")
    except BaseException:
        for k in reversed(written):
            dest = folder / k
            if dest.is_symlink() or (
                dest.read_bytes() if dest.exists() else None
            ) != next_files.get(k):
                continue
            if k in previous:
                atomic(dest, previous[k])
            else:
                dest.unlink()
        raise


@contextmanager
def lock(root):
    path = root / ".ange-update.lock"
    require(not path.is_symlink(), "unexpected lock link")
    with path.open("a+b") as f:
        if os.name == "nt":
            import msvcrt

            if not f.tell():
                f.write(b"0")
                f.flush()
            f.seek(0)
            msvcrt.locking(f.fileno(), msvcrt.LK_NBLCK, 1)
        else:
            import fcntl

            fcntl.flock(f.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


def run(root=ROOT, mode="due", fetch=obtain, now=None, notify=None):
    current = read_set(root)
    m = validate_set(current)
    at = int(time.time()) if now is None else now
    delay = due(m["ts"], at)
    back = root / "previous"
    saved = read_set(back)
    if saved:
        validate_set(saved)
        require(abs(version(saved) - version(current)) == 1, "non-consecutive editions")
    latest = max(version(current), version(saved) if saved else 0)
    if mode == "status" or (mode == "due" and delay):
        return dict(
            status="not due" if delay else "due",
            version=version(current),
            file=target(current),
            previous=target(saved) if saved else None,
            nextVersion=latest + 1,
            asOf=stamp(m["ts"]),
            remainingSeconds=delay,
            nextDue=stamp(m["ts"] + INTERVAL),
        )
    if mode == "rollback":
        require(saved, "no previous managed edition")
        # Restore exact bytes and number, even when the previous policy differs.
        new, backup = saved, current
    else:
        if notify:
            notify("stage", name="sources")
        data = check_snapshot(fetch(notify=notify) if fetch is obtain else fetch())
        latest_files = current if latest == version(current) else saved
        newest = validate_set(latest_files)
        require(data["ts"] >= at and data["ts"] > newest["ts"], "stale fetch timestamp")
        require(data["asOf"] >= newest["asOf"], "origin rolled back to an older report")
        if notify:
            notify("stage", name="build")
        new = package(data, m, mode, number=latest + 1)
        backup = latest_files
    validate_set(new)
    require(
        read_set(root) == current and read_set(back) == saved, "file changed during market fetch"
    )
    if notify:
        stats = json.loads(new["Last-update.json"])["validation"]
        notify("validated", tests=stats["total"], blocks=stats["blocks"])
        notify("stage", name="replace")
    if backup != saved:
        replace_set(back, backup, saved)
    try:
        replace_set(root, new, current)
    except BaseException:
        if backup != saved:
            replace_set(back, saved, backup)
        raise
    result = json.loads(new["Last-update.json"])
    if mode == "rollback":
        result.update(mode=mode, matrix=delta(m, validate_set(new))[0])
    return dict(
        status="rolled back" if mode == "rollback" else "updated",
        previous=target(backup),
        nextVersion=max(version(new), version(backup)) + 1,
        **result,
    )


def dispatch(root, mode="due", pc=False, fetch=obtain, transport=None, now=None):
    # All state changes and journal writes share the same per-kit lock.
    with lock(root):
        if mode == "log":
            events = inspect_log(root)
            return [e for e in events if e["event"] in ("begin", "local", "pc", "finish")]
        journal = Journal(root, mode, pc)
        try:
            res = run(root, mode, fetch, now, journal.event)
            body = read_set(root)
            m = validate_set(body)
            journal.event(
                "local",
                status=res["status"],
                market=iso(m["ts"]),
                due=iso(m["ts"] + INTERVAL),
                hash=sha(body[target(body)]),
                file=target(body),
                version=version(body),
                matrix=res.get("matrix"),
            )
            if pc:
                journal.event("stage", name="pc")
                if transport is None:
                    from pc_transfer import transfer as transport
                older = read_set(root / "previous")
                editions = {target(body): body[target(body)]}
                if older:
                    validate_set(older)
                    editions[target(older)] = older[target(older)]
                if version(body) != FIRST:
                    stats = verify(body[target(body)].decode(), m)
                    if res["status"] == "not due":
                        journal.event("validated", tests=stats["total"], blocks=stats["blocks"])
                delivery = transport(root, editions)
                require(
                    delivery.get("verified") is True and delivery.get("files"),
                    "PC read-back incomplete",
                )
                journal.event("pc", **delivery)
                res["windows"] = delivery
        except BaseException as e:
            journal.finish("failed", e)
            raise
        journal.finish(res["status"])
        return res


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group()
    for switch in ("now", "status", "rollback", "log"):
        group.add_argument("--" + switch, dest="mode", action="store_const", const=switch)
    parser.set_defaults(mode="due")
    parser.add_argument(
        "--pc", action="store_true", help="Publish the last two versions via POE2_FILTER_SFTP"
    )
    args = parser.parse_args()
    if args.pc and args.mode in ("status", "log"):
        parser.error("report only")
    if not (ROOT / "Last-update.json").is_file():
        parser.error("Run make_kit.py first, then use update.py in the exported directory")
    if args.mode == "status":
        print(json.dumps(run(mode="status")))
        return
    result = dispatch(ROOT, mode=args.mode, pc=args.pc)
    if args.mode == "log":
        for row in result:
            print(json.dumps(row, ensure_ascii=False))
        if not result:
            print("No runs during the past 72 hours.")
    else:
        print(json.dumps(result, ensure_ascii=False), flush=True)


if __name__ == "__main__":
    try:
        main()
    except Exception as err:
        from journal import category

        print("Update stopped: " + category(err) + " (check Update-history.html)", file=sys.stderr)
        raise SystemExit(1)
