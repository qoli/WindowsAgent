"""Export a standalone kit from the reviewed public inputs without fetching prices."""

import argparse
import json
from pathlib import Path

from build import ROOT, TARGET
from journal import HTML, history_page
from market import require
from neversink import input_name
from update import atomic, package, read_set, replace_set, validate_set

# Never glob a working kit. Logs, local comparisons and previous versions are private.
RESOURCES = (
    "README.md",
    input_name(4),
    input_name(5),
    "LICENSE-NeverSink.txt",
    "catalog.json",
    "layout.html",
    "history-template.html",
    "audit.py",
    "build.py",
    "filter_rules.py",
    "guide.py",
    "journal.py",
    "market.py",
    "neversink.py",
    "pc_transfer.py",
    "policy.py",
    "sources.py",
    "tables.py",
    "update.py",
    "verify.py",
    "versions.py",
)


def export(destination):
    require(not destination.exists(), "choose a new output directory")
    market = json.loads((ROOT / "market.json").read_text(encoding="utf-8"))
    files = package(market)
    require(files[TARGET] == (ROOT / TARGET).read_bytes(), "reference filter mismatch")
    destination.mkdir(mode=0o700, parents=True)
    for name in RESOURCES:
        atomic(destination / name, (ROOT / name).read_bytes())
    atomic(destination / HTML, history_page([]).encode("utf-8"))
    replace_set(destination, files, {})
    validate_set(read_set(destination))
    return json.loads(files["Last-update.json"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "destination", type=Path, help="new local kit directory outside the checkout"
    )
    args = parser.parse_args()
    print(json.dumps(export(args.destination.expanduser()), ensure_ascii=False))
