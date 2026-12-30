"""One-shot 4-hour freshness check, rebuild and validation. No scheduler, login or game control."""

import argparse
import csv
import hashlib
import io
import json
import os
import sys
import tempfile
import time
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path

from build import ROOT, TARGET, generate
from guide import render
from journal import Journal, inspect_log, iso
from market import require
from neversink import VERSION, REVISION
from policy import FLOOR, PRICED
from sources import check_snapshot, obtain
from tables import NAMES, decision_list, price_csv
from verify import verify

INTERVAL = 4 * 60 * 60
LIVE = (
    "market.json",
    "Thresholds-26E.csv",
    "Guide.html",
    "Latest-changes.csv",
    "Last-update.json",
    TARGET,
)


def sha(x):
    return hashlib.sha256(x).hexdigest()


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
    counts = dict(crossedUp=0, crossedDown=0, newQuotes=0, withdrawn=0, otherChanges=0)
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
        writer.writerow([*key, v, w, NAMES[a[0]], NAMES[b[0]], NAMES[a[1]], NAMES[b[1]]])
    return counts, buf.getvalue().encode("utf-8-sig")


def package(m, old=None, mode="initial"):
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
        created=stamp(m["ts"]),
        nextDue=stamp(m["ts"] + INTERVAL),
        normalGroups=sum(map(len, m["normal"].values())),
        specialGroups=sum(map(len, m["exceptional"].values())),
        upstream=VERSION,
        revision=REVISION,
        strictness="NS4.5",
        whiteOnly=False,
        pricedRarities=PRICED,
        file=TARGET,
        filterSHA256=sha(body),
        matrix=change,
        validation=checks,
    )
    return {
        "market.json": saved_market,
        "Thresholds-26E.csv": price_csv(m),
        "Guide.html": render(m, source, checks).encode("utf-8"),
        "Latest-changes.csv": report,
        "Last-update.json": serialized(result),
        TARGET: body,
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
    for k in LIVE:
        require(not (folder / k).is_symlink(), "file links unsupported")
    return {k: (folder / k).read_bytes() for k in LIVE if (folder / k).is_file()}


def validate_set(files):
    require(set(files) == set(LIVE), "incomplete managed edition")
    m = json.loads(files["market.json"])
    metadata = json.loads(files["Last-update.json"])
    require(
        sha(files[TARGET]) == metadata["filterSHA256"], "NS4.5 was edited manually; preserving it"
    )
    require(files[TARGET] == generate(m).encode("utf-8"), "snapshot and filter differ")
    return m


def replace_set(folder, next_files, previous):
    require(read_set(folder) == previous, "edition changed while refreshing")
    written = []
    try:
        for k in LIVE:
            if k == TARGET:
                require(
                    (folder / k).read_bytes() == previous[k]
                    if k in previous
                    else not (folder / k).exists(),
                    "protected filter changed",
                )
            atomic(folder / k, next_files[k])
            written.append(k)
        require(read_set(folder) == next_files, "read-back mismatch")
    except BaseException:
        for k in reversed(written):
            dest = folder / k
            if dest.read_bytes() != next_files[k]:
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
    if mode == "status" or (mode == "due" and delay):
        return dict(
            status="not due" if delay else "due",
            asOf=stamp(m["ts"]),
            remainingSeconds=delay,
            nextDue=stamp(m["ts"] + INTERVAL),
        )
    back = root / "previous"
    saved = read_set(back)
    if saved:
        validate_set(saved)
    if mode == "rollback":
        require(saved, "no previous managed edition")
        data = validate_set(saved)
    else:
        if notify:
            notify("stage", name="sources")
        data = check_snapshot(fetch(notify=notify) if fetch is obtain else fetch())
        require(data["ts"] >= at and data["ts"] > m["ts"], "stale fetch timestamp")
        require(
            data["asOf"] >= m["asOf"],
            "origin rolled back to an older report",
        )
    if notify:
        notify("stage", name="build")
    new = package(data, m, mode)
    validate_set(new)
    require(read_set(root) == current, "file changed during market fetch")
    if notify:
        stats = json.loads(new["Last-update.json"])["validation"]
        notify("validated", tests=stats["total"], blocks=stats["blocks"])
        notify("stage", name="replace")
    replace_set(back, current, saved)
    try:
        replace_set(root, new, current)
    except BaseException:
        if saved:
            replace_set(back, saved, current)
        raise
    return dict(
        status="rolled back" if mode == "rollback" else "updated",
        **json.loads(new["Last-update.json"]),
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
                hash=sha(body[TARGET]),
                matrix=res.get("matrix"),
            )
            if pc:
                journal.event("stage", name="pc")
                if transport is None:
                    from pc_transfer import transfer as transport
                stats = verify(body[TARGET].decode(), m)
                if res["status"] == "not due":
                    journal.event("validated", tests=stats["total"], blocks=stats["blocks"])
                older = read_set(root / "previous")
                allowed = []
                if older:
                    validate_set(older)
                    allowed.append(older[TARGET])
                result = transport(body[TARGET], allowed)
                require(
                    result
                    in (
                        "already verified",
                        "new file verified",
                        "managed NS4.5 replaced and verified",
                    ),
                    "PC read-back incomplete",
                )
                journal.event("pc", status=result, hash=sha(body[TARGET]))
                res["windows"] = result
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
        "--pc", action="store_true", help="Copy only the validated NS4.5 using POE2_FILTER_SFTP"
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
