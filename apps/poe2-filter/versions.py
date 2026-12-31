"""Ange release numbers belong to deliveries, independent of NS strictness and market time."""

import hashlib
import json
import re

from market import require

SEED = 6
FIRST = 5
# The original, pre-gold release is a rollback candidate, never regenerated as a gold filter.
BLUE12 = "36c9803220ab17133182ec9c802051eff68d78423dbc5ba6f2f15f1a38509c86"
BLUE12_MARKET = "c71066ea69a3aaa41d43efbf8130926461a9deec42a43ad025253b6c63999bf8"


def sha(data):
    return hashlib.sha256(data).hexdigest()


def filename(number):
    require(type(number) is int and FIRST <= number <= 999999999, "invalid version number")
    return f"Ange-T15-v{number:03d}.filter"


def number_of(name):
    match = re.fullmatch(r"Ange-T15-v([0-9]{3,9})\.filter", name)
    require(match and filename(int(match[1])) == name, "invalid version filename")
    return int(match[1])


def version(files):
    info = json.loads(files["Last-update.json"])
    number = info["version"]
    require(info["file"] == filename(number), "version and filename differ")
    return number


def target(files):
    return filename(version(files))
