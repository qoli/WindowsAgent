"""Generate an independent, self-contained POE2 normal filter from local reviewed data."""

import re
from collections import defaultdict
from datetime import datetime, timezone

from market import CAT as C
from market import LEAGUE, ROOT, require
from policy import cells, unique_groups
from sources import BANDS, check_snapshot

TARGET = "Ange-T15-Bases-v2.filter"

# size, text (None preserves rarity), background, border, minimap+beam, alert
PALETTE = {
    "jackpot": (45, "41 14 35", "255 244 202", "255 50 94", "0 Red Star", 65),
    "divine": (43, "40 25 0", "255 221 125", "255 255 255", "0 Yellow Diamond", 48),
    "trade": (38, "255 240 186", "41 36 18", "255 204 78", "1 Yellow Diamond", 0),
    "bulk": (33, "255 222 158", "36 31 23", "160 128 72", None, 0),
    "small": (27, "212 197 172", "23 22 22", None, None, 0),
    "gold": (23, "213 177 98", "33 27 14", None, None, 0),
    "potential": (43, "255 246 255", "77 32 111", "239 149 255", "0 Purple Star", 32),
    "multi": (36, "255 219 255", "49 27 71", "171 122 239", "1 Purple Diamond", 0),
    "roll": (35, "255 208 162", "70 38 18", "255 152 69", "2 Orange Diamond", 0),
    "thin": (33, None, "15 40 41", "131 186 179", None, 0),
    "appraise": (34, None, "22 30 59", "111 168 255", "2 Blue Hexagon", 0),
    "possible": (33, None, "26 35 48", "112 150 192", None, 0),
    "missing": (25, None, "23 23 27", "94 94 103", None, 0),
    "chase": (45, "255 250 232", "146 28 77", "255 218 98", "0 Pink Star", 39),
    "value": (39, "255 228 169", "81 38 11", "255 157 44", "1 Orange Star", 0),
    "check": (34, "255 182 121", "45 27 23", "226 128 68", "2 Orange Circle", 0),
    "shard": (26, "218 162 119", "34 30 29", "122 119 115", None, 0),
    "premium": (43, None, "9 46 51", "69 255 229", "0 Cyan Hexagon", 0),
    "base": (37, None, "9 34 38", "68 200 186", "2 Cyan Hexagon", 0),
    "inspect": (32, None, "20 29 34", "72 137 149", None, 0),
    "jewel": (36, None, "37 22 49", "207 147 246", "2 Purple Circle", 0),
    "quiet": (27, None, "19 21 25", None, None, 0),
    "route": (36, "224 255 234", "9 46 34", "98 226 155", "2 Green Square", 0),
    "unknown": (35, None, "41 26 48", "223 162 255", None, 0),
}


def quoted(values):
    return " ".join('"' + x + '"' for x in sorted(set(values)))


def style(key):
    size, fg, bg, border, icon, sound = PALETTE[key]
    out = ["SetFontSize " + str(size)]
    if fg:
        out.append("SetTextColor " + fg + " 255")
    out.append("SetBackgroundColor " + bg + " 244")
    if border:
        out.append("SetBorderColor " + border + " 255")
    if icon:
        out += [
            "MinimapIcon " + icon,
            "PlayEffect " + icon.split()[1] + ("" if icon.startswith("0") else " Temp"),
        ]
    if sound:
        out.append("PlayAlertSound 6 " + str(sound))
    return out


def generate(m):
    check_snapshot(m)
    now = datetime.fromtimestamp(m["ts"], timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
    text = [
        "# Ange T15 Bases v2 | Path of Exile 2 " + C["version"] + " | " + LEAGUE,
        "# " + now + " | price snapshot | 26 Exalted Orbs inclusive",
        "# Based on " + C["source"] + " | FilterBlade.xyz",
        "# https://github.com/NeverSinkDev/NeverSink-Filter-for-PoE2",
        "# Market: POE2WAY / MrW. Threshold applies to known equipment only.",
        "# Purple star/diamond = same base, multiple unique outcomes. Blue = identify and check.",
        "# Exchange: poe.ninja. Unique estimates: POE2 Radar. See guide for methodology.",
        "# Pink star = possible chase. Orange star/circle = appraise. Small bronze/grey = shard candidate.",
        "# Currency is always visible. Only exact known equipment can be hidden.",
        *[
            "# " + line
            for line in (ROOT / "LICENSE-NeverSink.txt").read_text(encoding="utf8").splitlines()
            if line.strip()
        ],
    ]

    def rule(tag, key, *conditions, bases=None, classes=None):
        if classes is not None:
            require(set(classes) <= set(C["classes"]) and classes, "class " + tag)
            conditions = (*conditions, "Class == " + quoted(classes))
        if bases is not None:
            require(set(bases) <= set(C["names"]), tag + str(set(bases) - set(C["names"])))
            if not bases:
                return
        chunks = (
            [None]
            if bases is None
            else [sorted(set(bases))[i : i + 54] for i in range(0, len(set(bases)), 54)]
        )
        for i, chunk in enumerate(chunks):
            text.extend(
                [
                    "",
                    "# " + tag + ("-" + str(i + 1) if len(chunks) > 1 else "") + " / " + key,
                    "Hide" if key == "hide" else "Show",
                ]
            )
            cmds = list(conditions)
            if chunk:
                cmds.append("BaseType == " + quoted(chunk))
            if key != "hide":
                cmds += style(key)
            text.extend("    " + line for line in cmds)

    rule("progress", "route", classes=["Quest Items", "Instance Local Items"])
    rule("keys", "route", bases=["Gold Key", "Silver Key", "Bronze Key"])

    u = unique_groups(m)
    for cat in ["potential", "multi", "chase", "value", "roll"]:
        rule("unique-" + cat, cat, "Rarity Unique", bases=u[cat])
    for cond in (
        "TwiceCorrupted True",
        "HasVaalUniqueMod True",
        "IsVaalUnique True",
        "Corrupted True",
        "Mirrored True",
        "AnyEnchantment True",
        "Quality >= 20",
    ):
        rule("unique-" + cond.split()[0], "value", "Rarity Unique", cond)
    for count, group in [(2, "short"), (3, "long")]:
        rule(
            "unique-extra-" + group,
            "value",
            "Rarity Unique",
            "Sockets >= " + str(count),
            classes=C[group],
        )
    rule(
        "unique-shard",
        "shard",
        "Rarity Unique",
        "Corrupted False",
        "Mirrored False",
        bases=u["shard"],
    )
    rule("unique-check", "check", "Rarity Unique")
    rule("coins-large", "bulk", "StackSize >= 2500", bases=["Gold"])
    rule("coins-all", "gold", bases=["Gold"])
    prices = m["prices"]
    tiers = defaultdict(set)
    gems = defaultdict(list)
    for name, (group, d, v) in prices.items():
        tier = (
            "jackpot"
            if d >= 5 and v >= 20
            else "divine"
            if d >= 1 and v >= 10
            else "trade"
            if d >= 0.05
            else "bulk"
            if d >= 0.0025
            else "small"
        )
        if group == "UncutGems":
            match = re.fullmatch(r"(Uncut (?:Skill|Spirit|Support) Gem) \(Level (\d+)\)", name)
            if match:
                gems[(match[1], tier)].append(int(match[2]))
        elif name in C["stock"]:
            tiers[tier].add(name)
    for k in ["jackpot", "divine", "trade"]:
        rule("exchange-" + k, k, bases=tiers[k])
    # Bucket by approximate total value. Round stack thresholds upwards.
    for k, cut in [("trade", 0.05), ("bulk", 0.0025)]:
        stacks = defaultdict(list)
        for name in tiers["small"] | tiers["bulk"] if k == "trade" else tiers["small"]:
            group, d, vol = prices[name]
            if group == "LineageSupportGems":
                continue
            for limit in (2, 3, 5, 10, 15, 20, 30, 50, 100, 150, 200, 300, 500, 750, 1000):
                if limit * d >= cut:
                    stacks[limit].append(name)
                    break
        for limit in sorted(stacks, reverse=True):
            rule(
                "stack-" + k + "-" + str(limit),
                k,
                "StackSize >= " + str(limit),
                bases=stacks[limit],
            )
    for k in ["bulk", "small"]:
        rule("exchange-" + k, k, bases=tiers[k])
    for (name, k), levels in sorted(gems.items()):
        if k in ("small", "bulk"):
            continue
        for lev in sorted(levels):
            rule(
                "gem-" + name.replace(" ", "-") + "-" + str(lev),
                k,
                "GemLevel " + str(lev),
                'BaseType "' + name + '"',
            )
    for gem in ["Uncut Skill Gem", "Uncut Spirit Gem"]:
        lev = (
            21
            if any(
                t == gem and 20 in levels
                for (t, k), levels in gems.items()
                if k in ("trade", "divine", "jackpot")
            )
            else 20
        )
        rule("high-" + gem.split()[1], "trade", "GemLevel >= " + str(lev), 'BaseType "' + gem + '"')
    rule("uncut-all", "small", 'BaseType "Uncut Skill Gem" "Uncut Spirit Gem" "Uncut Support Gem"')
    rule(
        "league-watch",
        "trade",
        bases={"Mark of Silas", "Aldur's Saga", "Albino Rhoa Feather", "Zarokh's Reliquary Key"}
        - set(prices),
    )
    rule("small-missing", "small", bases={"Alchemy Shard", "Lesser Charging Rune"} - set(prices))
    rule(
        "trial",
        "route",
        bases=[
            "Djinn Barya",
            "Inscribed Ultimatum",
            "Test of Time Barya",
            "Test of Will Barya",
            "Test of Cunning Barya",
            "Test of Strength Barya",
            "Expedition Logbook",
        ],
    )
    rule("rare-keys", "divine", classes=["Vault Keys", "Pinnacle Keys"])
    rule(
        "tablet-priority",
        "trade",
        bases=["Abyss Tablet", "Delirium Tablet", "Overseer Tablet", "Ritual Tablet"],
    )
    rule("tablet", "route", 'Class "Tablet"')
    rule("wombgift-rare", "trade", bases=["Revelatory Wombgift"])
    rule("wombgift", "bulk", classes=["Wombgifts"])
    rule("unrated-omen", "divine", classes=["Omen"])
    rule("unrated-special", "trade", classes=["Map Fragments", "Coin", "Incubators"])
    rule("unrated-currency", "trade", classes=["Stackable Currency", "Augment"])
    rule("jewels", "jewel", classes=["Jewels"])
    rule("waystones-high", "route", "WaystoneTier >= 15", classes=["Waystones"])
    rule("waystones", "quiet", classes=["Waystones"])
    rule("gems", "jewel", classes=["Skill Gems", "Support Gems"])
    rule("special", "route", classes=["Fishing Rods"])
    rule("always", "route", "AlwaysShow True")

    allgear = C["gear_classes"]
    rule("campaign", "quiet", "AreaLevel < 65", classes=allgear)
    groups = cells(m)
    limits = {
        "<75": ["ItemLevel < 75"],
        "75-79": ["ItemLevel >= 75", "ItemLevel <= 79"],
        "80": ["ItemLevel 80"],
        "81": ["ItemLevel 81"],
        "82": ["ItemLevel 82"],
        "83+": ["ItemLevel >= 83"],
        "map": ["ItemLevel >= 79", "ItemLevel <= 81"],
        "high": ["ItemLevel >= 82"],
    }

    # A single section handles each physical condition. No Continue. No visibility of affix rolls.
    def tier(prefix, kind, names, classes, conds):
        if not names:
            return
        args = ["AreaLevel >= 65"] + conds
        if kind == "hide":
            rule(
                prefix + "-under26",
                "hide",
                "Rarity Normal Magic Rare",
                *args,
                classes=classes,
                bases=names,
            )
            return
        rule(
            prefix + "-" + kind,
            kind,
            "Rarity Normal",
            "Corrupted False",
            "Mirrored False",
            *args,
            classes=classes,
            bases=names,
        )
        # This carries no claim about the actual value or explicit mods of an unidentified item.
        rule(
            prefix + "-" + kind + "-check",
            "appraise" if kind in ("premium", "base") else "possible",
            "Rarity Magic Rare",
            *args,
            classes=classes,
            bases=names,
        )

    for count, group in [(2, "short"), (3, "long")]:
        extra = "Sockets >= " + str(count)

        def exact_span(names):
            return sorted(b for b in names if C["proof"][b][1] == count - 1)

        for ix, interval in [("79", "map"), ("82", "high")]:
            s = groups["s" + ix]
            q = groups["q" + ix]
            prefix = "dual-" + str(count) + "-" + ix
            high = set(s["premium"]) | set(q["premium"])
            tier(
                prefix,
                "premium",
                exact_span(high),
                C[group],
                limits[interval] + [extra, "Quality >= 21"],
            )
            low = set(s["hide"]) & set(q["hide"])
            tier(
                prefix,
                "hide",
                exact_span(low),
                C[group],
                limits[interval] + [extra, "Quality >= 21"],
            )
        # No direct joint distribution. Do not add two prices together.
        rule("dual-review-" + group, "appraise", extra, "Quality >= 21", classes=C[group])
        for ix, interval in [("79", "map"), ("82", "high")]:
            for kind in ("premium", "base", "thin", "hide"):
                tier(
                    "socket-" + str(count) + "-" + ix,
                    kind,
                    exact_span(groups["s" + ix][kind]),
                    C[group],
                    limits[interval] + [extra, "Quality <= 20"],
                )
        rule("unpriced-extra-" + group, "inspect", extra, classes=C[group])
    for ix, interval in [("79", "map"), ("82", "high")]:
        for kind in ("premium", "base", "thin", "hide"):
            tier(
                "quality-" + ix,
                kind,
                groups["q" + ix][kind],
                allgear,
                limits[interval] + ["Quality >= 21"],
            )
    rule("unpriced-quality", "inspect", "Quality >= 21", classes=allgear)
    for band in reversed(BANDS):
        for kind in ("premium", "base", "thin", "hide"):
            tier(
                "normal-" + band.replace("<", "lt").replace("+", "p"),
                kind,
                groups[band][kind],
                allgear,
                limits[band] + ["Quality <= 20"],
            )
    rule("unpriced-exotic", "inspect", bases=set(C["exotic"]) & set(C["gear"]), classes=allgear)
    rule("unpriced-gear", "missing", classes=allgear)
    rule("new-or-unclassified", "unknown")
    return "\n".join(text) + "\n"
