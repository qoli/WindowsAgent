"""Compare planners on a frozen SQLite copy. No market, SFTP or live writes."""

import argparse
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time


def project(args, league):
    db = sqlite3.connect(args.db.resolve().as_uri() + "?mode=ro", uri=True)
    groups = {}
    try:
        db.execute("BEGIN")
        with tempfile.TemporaryDirectory(dir=args.output.parent) as folder:
            root = Path(folder)
            for name in ("bases.json", "variants.json", "appraisal.json"):
                shutil.copyfile(args.state / name, root / name)
            with (root / "copies.ndjson").open("x") as out:
                inputs = [
                    (
                        "manual",
                        "SELECT raw_text FROM copies JOIN snapshots USING(check_id) WHERE league=? AND source='clipboard'",
                    ),
                    ("scan", "SELECT raw_text FROM scan_copies WHERE league=?"),
                ]
                for group, sql in inputs:
                    if group == "scan" and not args.scans:
                        continue
                    for (raw,) in db.execute(sql, (league,)):
                        key = hashlib.sha256(
                            "\n".join(raw.splitlines()).strip().encode()
                        ).hexdigest()
                        if key not in groups:
                            groups[key] = group
                            print(json.dumps(dict(key=key, raw=raw)), file=out)
            subprocess.run(
                [args.projector.resolve(), "-test.run", "^TestProjectHistory$"],
                env={**os.environ, "POE2_REPLAY_DIR": str(root.resolve())},
                check=True,
            )
            with (root / "projections.ndjson").open() as src:
                cases = [json.loads(s) for s in src]
            for case in cases:
                case["cohort"] = groups[case["key"]]
            return sorted(cases, key=lambda x: (x["cohort"], x["key"]))
    finally:
        db.close()


def replay(args):
    sys.path.insert(0, str(args.planner.resolve()))
    from appraisal import Vocabulary, plan, STRATEGY
    from weights import WeightTable

    def load(name):
        return json.loads((args.state / name).read_text())

    settings = load("connection.json")
    vocab = Vocabulary.load(
        args.state, settings, load("bases.json"), load("variants.json")
    )
    table = WeightTable.load(args.state, settings, vocab)
    cases = project(args, settings["league"])
    print(len(cases), Counter(r["cohort"] for r in cases), flush=True)
    if not cases:
        raise ValueError("no eligible copies")
    counts = Counter()
    with args.output.open("x") as out:
        for index, case in enumerate(cases, 1):
            req = case["request"]
            start = time.monotonic()
            item = vocab.read(req)
            steps = plan(item, table, start + 1, threading.Event())
            result = "plan" if steps else "no_match"
            elapsed = round((time.monotonic() - start) * 1000, 4)
            row = dict(
                **case,
                strategy=STRATEGY,
                category=item.group,
                slot=item.slot,
                result=result,
                steps=steps,
                ms=elapsed,
                weightsId=table.digest,
                ranks=table.receipt(item),
            )
            print(json.dumps(row, ensure_ascii=False), file=out, flush=True)
            counts[result] += 1
            if index % 50 == 0:
                print(index, counts, flush=True)
    print(len(cases), counts, flush=True)


if __name__ == "__main__":
    os.umask(0o077)
    cli = argparse.ArgumentParser(description=__doc__)
    for field in ("db", "state", "projector", "output"):
        cli.add_argument("--" + field, type=Path, required=True)
    cli.add_argument(
        "--planner", type=Path, default=Path(__file__).resolve().parents[1]
    )
    cli.add_argument("--scans", action="store_true")
    replay(cli.parse_args())
