"""POE2WAY references via the price app. No game or trade session."""

import argparse
from collections import Counter
from contextlib import closing
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import uuid

HERE = Path(__file__).resolve().parent
APP = HERE.parents[4] / "apps/poe2-price"
sys.path.insert(0, str(APP))
from way_market import ReferenceMarket, single  # noqa: E402
from way_source import MarketData, MAX_SECONDS, ORIGIN, WayError, require  # noqa: E402

STATE = Path.home() / ".local/state/poe2-price"
CACHE = Path.home() / ".cache/windowsagent/poe2-market-way"


def read(path):
    require(
        path.is_file() and not path.is_symlink() and path.stat().st_size <= 32 << 20,
        "INPUT",
    )
    return json.loads(path.read_bytes())


def offline(root, path, league):
    # Include a committed WAL without opening the source in SQLite (even
    # mode=ro can update its shared-memory sidecar). Reject moving copies.
    require(
        path.is_file()
        and not path.is_symlink()
        and not Path(str(path) + "-journal").exists(),
        "DATABASE",
    )
    files = [path, Path(str(path) + "-wal")]

    def stamps():
        require(not any(f.is_symlink() for f in files), "DATABASE")
        return [
            (f.stat().st_ino, f.stat().st_size, f.stat().st_mtime_ns)
            if f.exists()
            else None
            for f in files
        ]

    before = stamps()
    for f, stamp, suffix in zip(files, before, ("", "-wal")):
        if stamp:
            shutil.copyfile(f, root / ("poe2way.sqlite3" + suffix))
    require(before == stamps(), "DATABASE_CHANGED")

    with closing(sqlite3.connect(root / "poe2way.sqlite3")) as db:
        db.execute(
            "SELECT league,section,variant,item,fetched,body FROM public_quotes LIMIT 0"
        )

    def deny(*args):
        # No request was dispatched. Clear only this private copy's
        # scheduled network slot, leaving the live MarketData untouched.
        local.next_at = 0
        raise WayError("OFFLINE_MISSING_OR_STALE")

    local = MarketData(root, league, fetch=deny)
    return local


def project(texts, state, bases, variants, root):
    # Compile the existing parser, modifier index and Engine.wayInput unchanged.
    # No private inputs in build files, command lines or the repository.
    overlay = root / "overlay.json"
    overlay.write_text(
        json.dumps(
            {
                "Replace": {
                    str(APP / "skill_projection.go"): str(HERE / "project.go.txt")
                }
            }
        )
    )
    payload = "\n".join(
        json.dumps(v, ensure_ascii=False) for v in (bases, variants, *texts)
    )
    binary = root / "project"
    build = subprocess.run(
        ["go", "build", "-mod=readonly", "-overlay=" + str(overlay), "-o", binary, "."],
        cwd=APP,
        timeout=90,
        env=dict(os.environ, GOPROXY="off", GOTOOLCHAIN="local", GOWORK="off"),
    )
    require(build.returncode == 0, "PROJECTOR_BUILD")
    proc = subprocess.run(
        [binary, state], text=True, input=payload, stdout=subprocess.PIPE, timeout=30
    )
    require(proc.returncode == 0, "PROJECTOR")
    rows = json.loads(proc.stdout)
    require(len(rows) == len(texts), "PROJECTOR")
    return rows


def copy_text(it):
    header = [it.get(k) for k in ("itemClass", "rarity", "name")]
    parts = it.get("sections")

    def line(v):
        return (
            isinstance(v, str)
            and v.strip()
            and v.strip() != "--------"
            and not set("\r\n\0").intersection(v)
        )

    if (
        not all(map(line, header))
        or not isinstance(parts, list)
        or len(parts) < 2
        or not all(isinstance(g, list) and all(map(line, g)) for g in parts)
        or it.get("unresolved")
        or it.get("copy", "FRESH") != "FRESH"
        or not re.fullmatch("[a-f0-9]{64}", it.get("fingerprint") or "")
        or not all(type(it.get(k)) is int and it[k] > 0 for k in ("row", "column"))
    ):
        return None
    first = ["物品種類: " + header[0], "稀有度: " + header[1], header[2], *parts[0]]
    return "\n--------\n".join("\n".join(g) for g in (first, *parts[1:]))


def snapshot(stash, tab, league, state, bases, variants, root):
    require(
        stash.get("stashKind", "PERSONAL") == "PERSONAL" and stash.get("tabs"),
        "PERSONAL_STASH",
    )
    require(stash.get("league", league) == league, "LEAGUE")
    pages = stash["tabs"]
    ids = [page["index"] for page in pages]
    require(
        all(type(i) is int and i > 0 for i in ids)
        and len(set(ids)) == len(ids)
        and (tab is None or tab in ids),
        "TAB",
    )
    gaps, items, texts, selected = [], [], [], []
    if stash.get("result") != "COMPLETE" or stash.get("tabCount", len(ids)) != len(ids):
        gaps.append(dict(reason="SNAPSHOT_INCOMPLETE"))
    for page in pages:
        idx = page["index"]
        if tab is not None and idx != tab:
            continue
        if (
            page.get("result") != "COMPLETE"
            or page.get("items") is None
            or page.get("unresolved", []) is None
        ):
            gaps.append(
                dict(tab=idx, reason="PAGE_INCOMPLETE", result=page.get("result"))
            )
        for cell in page.get("unresolved") or []:
            gaps.append(
                dict(tab=idx, **{k: cell.get(k) for k in ("row", "column", "reason")})
            )
        for it in page.get("items") or []:
            out = dict(
                tab=idx,
                pageAt=page.get("verifiedAt"),
                status="MISSING_EVIDENCE",
                quote=None,
                **{
                    k: it[k]
                    for k in (
                        "section",
                        "page",
                        "group",
                        "row",
                        "column",
                        "width",
                        "height",
                        "name",
                        "itemClass",
                        "rarity",
                        "fingerprint",
                    )
                    if k in it
                },
            )
            items.append(out)
            text = copy_text(it)
            if text:
                texts.append(text)
                selected.append((out, it))
    if texts:
        for (out, it), result in zip(
            selected, project(texts, state, bases, variants, root)
        ):
            if (
                "corrupted" in result
                and it.get("corruptedMarker", result["corrupted"])
                != result["corrupted"]
            ):
                out["status"] = "CORRUPTION_CONFLICT"
                continue
            out.update(result)
            if "query" in out:
                for k in ("league", "mode", "id", "at"):
                    out["query"].pop(k)
    return items, gaps


def resolve(q, bases, variants):
    require(isinstance(q, dict), "REQUEST")
    kind = q.get("kind")
    name = q.get("name", q.get("base"))
    require(isinstance(name, str) and name.strip(), "REQUEST")

    def same(a, b):
        return isinstance(b, str) and a.strip().casefold() == b.strip().casefold()

    found = []
    for b in bases:
        if kind in (None, "base") and any(same(name, b[k]) for k in ("TW", "EN")):
            found.append(("base", b["EN"], None))
    for v in variants:
        k = {"unique": "unique", "currency": "exchange", "gem": "lineage"}.get(
            v["Rarity"]
        )
        if not k or kind not in (None, k):
            continue
        prefix = "Name" if k == "unique" else "Base"
        if not any(same(name, v[prefix + lang]) for lang in ("EN", "TW")):
            continue
        if (
            k == "unique"
            and "base" in q
            and not any(same(q["base"], v["Base" + lang]) for lang in ("TW", "EN"))
        ):
            continue
        found.append((k, v["BaseEN"], v["NameEN"]))
    kind, base, unique = single(found)
    require(kind == "unique" or not ("base" in q and "name" in q), "REQUEST")
    args = {k: v for k, v in q.items() if k not in ("kind", "base", "name")}
    if kind == "unique":
        args.setdefault("variant", "standard")
        args.setdefault("rolls", [])
        args["name"] = unique
    if kind == "base":
        require("level" in args, "LEVEL_REQUIRED")
        args.setdefault("variant", "normal")
        args.setdefault("sockets", 0)
    require(not args.keys() & {"mode", "id", "at", "league"}, "REQUEST")
    return dict(kind=kind, base=base, **args)


def run(args, root):
    league, state = args.league, args.state.expanduser().resolve()
    require(
        league.strip() == league
        and 0 < len(league.encode()) <= 100
        and league.isprintable(),
        "LEAGUE",
    )
    bases, variants = read(state / "bases.json"), read(state / "variants.json")
    if args.stash:
        stash = read(args.stash.expanduser())
        items, gaps = snapshot(stash, args.tab, league, state, bases, variants, root)
    else:
        require(args.tab is None, "TAB")
        q = json.loads(args.query) if args.query is not None else dict(name=args.name)
        items, gaps = [dict(query=resolve(q, bases, variants), quote=None)], []
    if args.db:
        market = offline(root, args.db.expanduser(), league)
    else:
        CACHE.mkdir(mode=0o700, parents=True, exist_ok=True)
        require(not CACHE.is_symlink() and CACHE.resolve() != state, "STORE")
        market = MarketData(CACHE, league)
    engine = ReferenceMarket(state, league, bases, variants, market=market)
    memo = {}
    stop = threading.Event()
    end = time.monotonic() + 120
    for item in items:
        if "query" not in item:
            continue
        q = item["query"]
        key = json.dumps(q, sort_keys=True)
        if key not in memo:
            req = dict(
                q,
                mode="poe2way",
                league=league,
                at=int(time.time()),
                id=uuid.uuid4().hex,
            )
            try:
                reply = engine.reference(
                    req, stop, min(end, time.monotonic() + MAX_SECONDS)
                )
                memo[key] = dict(status="REFERENCE", quote=reply)
            except WayError as exc:
                if str(exc) == "REQUEST" and not args.stash:
                    raise
                memo[key] = dict(status=str(exc), quote=None)
            except (KeyError, TypeError, AttributeError, ValueError, OverflowError):
                memo[key] = dict(status="DATA", quote=None)
        item.update(memo[key])
        item["scope"] = "WHITE_BASE_ONLY" if q["kind"] == "base" else q["kind"].upper()
        if q.get("rolls") and item["quote"] and item["quote"].get("groups") != "MATCH":
            item["groupGap"] = item["quote"].get("groups")
    partial = gaps or any(not x["quote"] or x.get("groupGap") for x in items)
    return dict(
        source=ORIGIN,
        league=league,
        offline=bool(args.db),
        unit="E",
        snapshotAt=stash.get("verifiedAt") if args.stash else None,
        pageAt=next(
            (
                page.get("verifiedAt")
                for page in stash["tabs"]
                if page["index"] == args.tab
            ),
            None,
        )
        if args.tab is not None
        else None,
        snapshotResult=stash.get("result") if args.stash else None,
        generatedAt=datetime.now(timezone.utc).isoformat(),
        items=items,
        gaps=gaps,
        coverage=Counter(x["status"] for x in items),
        result="PARTIAL" if partial else "COMPLETE",
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--league", required=True)
    parser.add_argument("--state", type=Path, default=STATE)
    parser.add_argument("--db", type=Path)
    parser.add_argument("--tab", type=int)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--stash", type=Path)
    group.add_argument("--query")
    group.add_argument("--name")
    try:
        with tempfile.TemporaryDirectory() as root:
            report = run(parser.parse_args(), Path(root))
        print(json.dumps(report, ensure_ascii=False, allow_nan=False))
    except (
        WayError,
        OSError,
        sqlite3.Error,
        ValueError,
        TypeError,
        AttributeError,
        KeyError,
        subprocess.SubprocessError,
    ) as exc:
        print(
            "POE2WAY:",
            str(exc) if isinstance(exc, WayError) else type(exc).__name__,
            file=sys.stderr,
        )
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
