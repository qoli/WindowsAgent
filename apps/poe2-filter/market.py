"""Python standard library and system curl. Only public, same-league observations are accepted."""

import json
import math
import shutil
import subprocess
import time
import urllib.parse
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent
CAT = json.loads((ROOT / "catalog.json").read_text(encoding="utf8"))
LEAGUE = CAT["league"]
CATEGORIES = "Currency Fragments Ritual Abyss Breach Delirium Essences Expedition Forgemarks Idols LineageSupportGems Runes SoulCores Verisium UncutGems".split()


def require(ok, why):
    if not ok:
        raise ValueError(why)


def positive(x):
    return type(x) in (int, float) and math.isfinite(x) and x > 0


def public_bytes(url):
    curl = shutil.which("curl")
    require(curl, "System curl is required")
    result = subprocess.run(
        [
            curl,
            "-q",
            "--proto",
            "=https",
            "--silent",
            "--show-error",
            "--compressed",
            "--connect-timeout",
            "12",
            "--max-time",
            "95",
            "--max-filesize",
            "32000000",
            "--fail",
            "--location",
            "--max-redirs",
            "3",
            "--proto-redir",
            "=https",
            "--url",
            url,
        ],
        capture_output=True,
    )
    if result.returncode:
        raise RuntimeError(
            f"Public price download failed for {url}: {result.stderr.decode(errors='replace').strip()}"
        )
    require(0 < len(result.stdout) < 32_000_000, "unexpected public response size")
    return result.stdout


def load_url(url):
    return json.loads(public_bytes(url))


def prices_and_uniques(folder=None, notify=None):
    def read(name, url):
        if folder:
            return json.loads((folder / (name + ".json")).read_text(encoding="utf8"))
        return load_url(url)

    prices = {}
    if notify:
        notify("source", name="poe.ninja")
    for group in CATEGORIES:
        query = urllib.parse.urlencode(dict(league=LEAGUE, type=group))
        data = read(group, "https://poe.ninja/poe2/api/economy/exchange/current/overview?" + query)
        require(data["core"]["primary"] == "divine" and data["lines"], group + " unpriced")
        names = {x["id"]: x["name"] for x in data["items"]}
        require(len(names) == len(data["items"]), group + " duplicate ids")
        for line in data["lines"]:
            n = names[line["id"]]
            d = line.get("primaryValue")
            vol = line.get("volumePrimaryValue")
            require(n not in prices and positive(d), n + " missing or duplicate quote")
            prices[n] = [group, d, vol if positive(vol) else 0]
    require(prices["Divine Orb"][1] == 1, "currency scale")
    if notify:
        notify("received", name="poe.ninja", count=len(prices), unit="種通貨與交換物")
        notify("source", name="POE2 Radar")
    feed = read("radar", "https://www.poe2-radar.abrdns.com/data/conquerorsofwraeclast/items.json")
    require(feed["league"] == LEAGUE, "wrong league")
    unique = defaultdict(list)
    motion = {}
    for row in feed["items"]:
        b = row.get("base_type")
        if (
            not b
            or not row["type"].startswith("Unique")
            or b.startswith(("Runemastered ", "Runeforged "))
        ):
            continue
        w = (row.get("w") or {}).get("24h") or []
        stable = (
            len(w) == 10
            and w[1] == 1
            and isinstance(w[7], list)
            and 1 not in w[7]
            and type(w[8]) in (int, float)
            and w[8] <= 0.30
        )
        if row.get("spark"):
            seq = [z for z in row["spark"] if type(z) in (int, float) and math.isfinite(z)]
            if seq:
                motion[row["name"]] = round(seq[-1], 1)
        unique[b].append(
            [
                row["name"],
                row["name_tw"],
                row.get("value_div"),
                row.get("listings"),
                row.get("confidence"),
                row["ts"],
                row.get("corrupted"),
                stable,
            ]
        )
    require(len(unique) > 300, "incomplete unique table")
    if notify:
        notify("received", name="POE2 Radar", count=len(unique), unit="種傳奇底材")
    return dict(
        league=LEAGUE,
        ts=int(time.time()),
        latest=feed["latest_ts"],
        prices=prices,
        uniques=unique,
        uniqueMotion=motion,
    )
