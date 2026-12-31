"""Apply the NS4.5 changes to a complete pinned NeverSink PoE2 filter."""

from collections import defaultdict
from datetime import datetime, timezone

import neversink as ns
from market import CAT as C
from market import LEAGUE, ROOT, require
from policy import FLOOR, PRICE_GROUP, PRICED, price_kind, protected
from sources import BANDS, check_snapshot

TARGET = f"Ange-T15-NS4.5-Blue{FLOOR}E.filter"
BAND_LIMITS = {
    "<75": ["ItemLevel < 75"],
    "75-79": ["ItemLevel >= 75", "ItemLevel <= 79"],
    "80": ["ItemLevel 80"],
    "81": ["ItemLevel 81"],
    "82": ["ItemLevel 82"],
    "83+": ["ItemLevel >= 83"],
    "low": ["ItemLevel >= 79", "ItemLevel <= 81"],
    "high": ["ItemLevel >= 82"],
}


def crafting_bases(m):
    # Share a block only when both rarities have the same outcome. The stock chancing
    # and economy rules only cover Normal items, even for an identical BaseType.
    parts = defaultdict(list)
    for base in C["study"]:
        ordinary = tuple(r for r in PRICED if not protected(base, "ordinary", r))
        if not ordinary:
            continue
        cap = C["proof"][base][1]
        for band in BANDS:
            kind = price_kind(m["normal"].get(base, {}).get(band))
            minimum = {"<75": 1, "75-79": 75, "80": 80, "81": 81, "82": 82, "83+": 83}[band]
            native_white = kind == "base" and minimum >= ns.ECONOMY_LEVELS.get(base, 101)
            rarities = ("Magic",) if native_white else ordinary
            if kind != "native":
                parts["regular", band, cap, kind, rarities].append(base)
        socket_rarities = tuple(r for r in ordinary if not protected(base, "sockets", r))
        for band, group in (("79", "low"), ("82", "high")):
            exceptional = m["exceptional"].get(base, {})
            sockets = price_kind(exceptional.get("s" + band))
            quality = price_kind(exceptional.get("q" + band))
            # Exceptional items that pass (or lack a price) retain their original NS4 look.
            if quality == "hide":
                parts["quality", group, cap, "hide", ordinary].append(base)
            if cap and sockets == "hide" and socket_rarities:
                parts["sockets", group, cap, "hide", socket_rarities].append(base)
                # No combined prices. Both individual observations must be below the floor.
                if quality == "hide":
                    parts["both", group, cap, "hide", socket_rarities].append(base)

    lines = ["# Ange NS4.5 | Begin Normal and Magic crafting bases"]
    for (family, band, cap, kind, rarities), names in sorted(parts.items()):
        classes = {C["proof"][name][0] for name in names}
        require(classes <= set(C["gear_classes"]) and set(names) <= set(C["names"]), "unknown base")
        extra = family in ("sockets", "both")
        high = family in ("quality", "both")
        for i in range(0, len(names), 52):
            chunk = sorted(names)[i : i + 52]
            label = f"{family}-{band.replace('<', 'lt').replace('+', 'p')}-cap{cap}-{kind}-{i // 52 + 1}"
            if rarities == ("Magic",):
                label += "-magic"
            lines.extend(
                [
                    "",
                    ("Hide" if kind == "hide" else "Show")
                    + f" # $type->{PRICE_GROUP} $tier->{label}",
                    "\tRarity " + " ".join(rarities),
                    "\tAreaLevel >= 65",
                    "\tAlwaysShow False",
                    "\tCorrupted False",
                    "\tMirrored False",
                    *("\t" + cond for cond in BAND_LIMITS[band]),
                    "\tSockets " + (f">= {cap + 1}" if extra else f"<= {cap}"),
                    "\tQuality " + (">= 21" if high else "<= 20"),
                    "\tClass == " + ns.quoted(classes),
                    "\tBaseType == " + ns.quoted(chunk),
                ]
            )
            if kind == "base":
                lines.extend(ns.BASE_STYLE)
    lines.extend(["", "# Ange NS4.5 | End Normal and Magic crafting bases"])
    return "\n".join(lines)


def generate(m):
    check_snapshot(m)
    now = datetime.fromtimestamp(m["ts"], timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
    head = [
        f"# Ange T15 NS4.5 Blue{FLOOR}E | Path of Exile 2 {C['version']} | {LEAGUE}",
        f"# {now} | POE2WAY and MrW | Normal and Magic bases >= {FLOOR} Exalted Orbs",
        f"# Independent edit of NeverSink {ns.VERSION} DEFAULT (4 Very Strict and 5 Uber Strict)",
        "# DEFAULT subscription snapshots. Project and license: " + ns.URL,
        "# All currencies visible. Uniques and Normal-only chancing keep NS4. No price rule for rares.",
        "# Magic uses the same base reference, without estimating affixes or resale value.",
        *[
            "# " + line
            for line in (ROOT / "LICENSE-NeverSink.txt").read_text(encoding="utf8").splitlines()
            if line.strip()
        ],
        "",
    ]
    return "\n".join(head) + ns.assemble(crafting_bases(m))
