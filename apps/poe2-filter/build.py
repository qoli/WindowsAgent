"""Apply the NS4.5 changes to a complete pinned NeverSink PoE2 filter."""

from collections import defaultdict
from datetime import datetime, timezone

import neversink as ns
from market import CAT as C
from market import LEAGUE, ROOT, require
from policy import FLOOR, price_kind, protected
from sources import BANDS, check_snapshot

TARGET = "Ange-T15-NS4.5.filter"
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


def white_bases(m):
    # Earlier NS blocks protect exotic items, top exceptional bases and special chancing
    # properties. The two ordinary chancing belts are deliberately absent here.
    parts = defaultdict(list)
    for base in C["study"]:
        if protected(base, "ordinary"):
            continue
        cap = C["proof"][base][1]
        for band in BANDS:
            kind = price_kind(m["normal"].get(base, {}).get(band))
            minimum = {"<75": 1, "75-79": 75, "80": 80, "81": 81, "82": 82, "83+": 83}[band]
            if kind == "base" and minimum >= ns.ECONOMY_LEVELS.get(base, 101):
                continue
            if kind != "native":
                parts["regular", band, cap, kind].append(base)
        for band, group in (("79", "low"), ("82", "high")):
            exceptional = m["exceptional"].get(base, {})
            sockets = price_kind(exceptional.get("s" + band))
            quality = price_kind(exceptional.get("q" + band))
            # Exceptional items that pass (or lack a price) retain their original NS4 look.
            if quality == "hide":
                parts["quality", group, cap, "hide"].append(base)
            if cap and sockets == "hide" and not protected(base, "sockets"):
                parts["sockets", group, cap, "hide"].append(base)
                # No combined prices. Both individual observations must be below the floor.
                if quality == "hide":
                    parts["both", group, cap, "hide"].append(base)

    lines = ["# Ange NS4.5 | Begin white crafting bases"]
    for (family, band, cap, kind), names in sorted(parts.items()):
        classes = {C["proof"][name][0] for name in names}
        require(classes <= set(C["gear_classes"]) and set(names) <= set(C["names"]), "unknown base")
        extra = family in ("sockets", "both")
        high = family in ("quality", "both")
        for i in range(0, len(names), 52):
            chunk = sorted(names)[i : i + 52]
            label = f"{family}-{band.replace('<', 'lt').replace('+', 'p')}-cap{cap}-{kind}-{i // 52 + 1}"
            lines.extend(
                [
                    "",
                    ("Hide" if kind == "hide" else "Show") + " # $type->ange26 $tier->" + label,
                    "\tRarity Normal",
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
    lines.extend(["", "# Ange NS4.5 | End white crafting bases"])
    return "\n".join(lines)


def generate(m):
    check_snapshot(m)
    now = datetime.fromtimestamp(m["ts"], timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
    head = [
        f"# Ange T15 NS4.5 | Path of Exile 2 {C['version']} | {LEAGUE}",
        f"# {now} | POE2WAY and MrW | regular white bases >= {FLOOR} Exalted Orbs",
        f"# Independent edit of NeverSink {ns.VERSION} DEFAULT (4 Very Strict and 5 Uber Strict)",
        "# DEFAULT subscription snapshots. Project and license: " + ns.URL,
        "# All currencies visible. Uniques and chancing keep NS4. No price rule for magic or rare items.",
        "# Between NS4 and NS5 for equipment except the explicit white-base market rules.",
        *[
            "# " + line
            for line in (ROOT / "LICENSE-NeverSink.txt").read_text(encoding="utf8").splitlines()
            if line.strip()
        ],
        "",
    ]
    return "\n".join(head) + ns.assemble(white_bases(m))
