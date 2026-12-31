"""Compare planners on a frozen SQLite copy. No market, SFTP or live writes."""

import argparse
from collections import Counter
from contextlib import closing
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


class FrozenImpact:
    """Private, read-only inputs. Even a missing page has no network path."""

    def __init__(self, folder, league):
        from way_impact import check_table

        uri = (folder / "poe2way.sqlite3").resolve().as_uri() + "?mode=ro"
        self.tables = {}
        with closing(sqlite3.connect(uri, uri=True)) as db:
            for page, fetched, raw in db.execute(
                "SELECT variant,fetched,body FROM public_quotes WHERE league=? AND section='impact' AND item=''",
                (league,),
            ):
                doc = json.loads(raw)
                check_table(doc, page, league, fetched)
                self.tables[page] = (doc, fetched, True)
        if not self.tables:
            raise ValueError("empty impact snapshot")

    def impact(self, page, stop, deadline):
        from way_source import WayError

        if page not in self.tables:
            raise WayError("NO_PAGE")
        return self.tables[page]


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
    impact = None
    if args.impact_dir:
        from way_impact import INDEX, ImpactIndex

        impact = ImpactIndex(
            json.loads((args.impact_dir / INDEX).read_bytes()),
            vocab,
            FrozenImpact(args.impact_dir, settings["league"]),
        )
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
            stop = threading.Event()
            evidence = (
                impact.evaluate(req["base"], item, table, stop, start + 1)
                if impact
                else None
            )
            steps = (
                plan(item, table, start + 1, stop, evidence)
                if impact
                else plan(item, table, start + 1, stop)
            )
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
            if evidence:
                row["impact"] = evidence.receipt()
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
    cli.add_argument("--impact-dir", type=Path)
    replay(cli.parse_args())
