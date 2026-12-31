"""Apply the NS4.5 changes to a complete pinned NeverSink PoE2 filter."""

from collections import defaultdict
from datetime import datetime, timezone

import neversink as ns
from filter_rules import indexed, item, parse
from market import CAT as C
from market import LEAGUE, ROOT, require
from policy import (
    FLOOR,
    GOLD_BORDER,
    GOLD_FONT,
    HIGHLIGHT,
    HIGHLIGHT_GROUP,
    PRICE_GROUP,
    PRICED,
    price_kind,
    protected,
)
from sources import BANDS, check_snapshot
from versions import SEED, filename

TARGET = filename(SEED)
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


BAND_MIN = {"<75": 1, "75-79": 75, "80": 80, "81": 81, "82": 82, "83+": 83, "low": 79, "high": 82}


def conditions(names, rarities, band, cap, extra, quality):
    classes = {C["proof"][n][0] for n in names}
    require(classes <= set(C["gear_classes"]) and set(names) <= set(C["names"]), "unknown base")
    return [
        "\tRarity " + " ".join(rarities),
        "\tAreaLevel >= 65",
        "\tAlwaysShow False",
        "\tCorrupted False",
        "\tMirrored False",
        *("\t" + cond for cond in BAND_LIMITS[band]),
        "\tSockets " + (f">= {cap + 1}" if extra else f"<= {cap}"),
        *("\t" + cond for cond in quality),
        "\tClass == " + ns.quoted(classes),
        "\tBaseType == " + ns.quoted(names),
    ]


def crafting_bases(m, *, separate_gold=False):
    # Share a block only when both rarities have the same outcome. The stock chancing
    # and economy rules only cover Normal items, even for an identical BaseType.
    parts = defaultdict(list)
    for base in C["study"]:
        ordinary = tuple(r for r in PRICED if not protected(base, "ordinary", r))
        if not ordinary:
            continue
        cap = C["proof"][base][1]
        for band in BANDS:
            quote = m["normal"].get(base, {}).get(band)
            if separate_gold and quote and quote["ex"] >= HIGHLIGHT:
                continue
            kind = price_kind(quote)
            minimum = BAND_MIN[band]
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
                    *conditions(
                        chunk,
                        rarities,
                        band,
                        cap,
                        extra,
                        ["Quality >= 21" if high else "Quality <= 20"],
                    ),
                ]
            )
            if kind == "base":
                lines.extend(ns.BASE_STYLE)
    lines.extend(["", "# Ange NS4.5 | End Normal and Magic crafting bases"])
    return "\n".join(lines)


def plain_filter(m):
    """The 12E filter, without any 30E styling, for this exact market snapshot."""
    return ns.assemble(crafting_bases(m))


def gold_actions(block):
    """Retain the winning NeverSink look and its exact sound, beam and icon."""
    require(block.show, "highlight would unhide " + block.tag)
    actions = dict(block.act)
    actions["SetFontSize"] = str(max(GOLD_FONT, int(actions["SetFontSize"])))
    actions["SetBorderColor"] = GOLD_BORDER
    return tuple(f"\t{k} {v}" for k, v in actions.items())


def highlight_rules(m):
    # Quote ranges are disjoint. At 24% and 27% NeverSink can change the
    # original style. Use that style even when both exceptional variants occur.
    prior = indexed(parse(plain_filter(m)))
    parts = defaultdict(list)

    def collect(base, band, extra, high_quality):
        cls, cap = C["proof"][base][:2]
        level = BAND_MIN[band]
        ranges = ((21, 23), (24, 26), (27, None)) if high_quality else ((0, 20),)
        for lo, hi in ranges:
            by_style = defaultdict(list)
            for rarity in PRICED:
                x = item(
                    cls, base, rarity, ItemLevel=level, Sockets=cap + 1 if extra else 0, Quality=lo
                )
                hit = prior(x)
                kind = hit.kind if hit.kind in ("chance", "special") else "base"
                by_style[kind, gold_actions(hit)].append(rarity)
            for (kind, style), rarities in by_style.items():
                parts[band, cap, extra, lo, hi, tuple(rarities), kind, style].append(base)

    for base, rows in m["normal"].items():
        for band, quote in rows.items():
            if quote["ex"] >= HIGHLIGHT:
                collect(base, band, False, False)
    for base, rows in m["exceptional"].items():
        for suffix, band in (("79", "low"), ("82", "high")):
            sockets = rows.get("s" + suffix, {}).get("ex", 0) >= HIGHLIGHT
            quality = rows.get("q" + suffix, {}).get("ex", 0) >= HIGHLIGHT
            if sockets:
                collect(base, band, True, False)
            if quality:
                collect(base, band, False, True)
            if sockets or quality:
                collect(base, band, True, True)

    lines = [f"# Ange NS4.5 | {HIGHLIGHT}E+ amber border, original NeverSink cues"]
    for key, names in sorted(parts.items()):
        band, cap, extra, lo, hi, rarities, kind, style = key
        quality = ([f"Quality >= {lo}"] if lo else []) + ([f"Quality <= {hi}"] if hi else [])
        for i in range(0, len(names), 52):
            chunk = sorted(names)[i : i + 52]
            group = band.replace("<", "lt").replace("+", "p")
            label = f"{kind}-{group}-q{lo}-{len(lines)}"
            lines.extend(
                [
                    "",
                    f"Show # $type->{HIGHLIGHT_GROUP} $tier->{label}",
                    *conditions(chunk, rarities, band, cap, extra, quality),
                    *style,
                ]
            )
    return "\n".join(lines)


def generate(m):
    check_snapshot(m)
    now = datetime.fromtimestamp(m["ts"], timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
    head = [
        f"# Ange T15 NS4.5 {FLOOR}E / {HIGHLIGHT}E | Path of Exile 2 {C['version']} | {LEAGUE}",
        f"# {now} | POE2WAY and MrW | Normal and Magic bases >= {FLOOR} Exalted Orbs",
        f"# Independent edit of NeverSink {ns.VERSION} DEFAULT (4 Very Strict and 5 Uber Strict)",
        "# DEFAULT subscription snapshots. Project and license: " + ns.URL,
        "# All currencies visible. Uniques and Normal-only chancing keep NS4. No price rule for rares.",
        f"# {HIGHLIGHT}E+ adds an amber border and minimum font size {GOLD_FONT}. No extra sounds.",
        "# Magic uses the same base reference, without estimating affixes or resale value.",
        *[
            "# " + line
            for line in (ROOT / "LICENSE-NeverSink.txt").read_text(encoding="utf8").splitlines()
            if line.strip()
        ],
        "",
    ]
    return "\n".join(head) + ns.assemble(crafting_bases(m, separate_gold=True), highlight_rules(m))
