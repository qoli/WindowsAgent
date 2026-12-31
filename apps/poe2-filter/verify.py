"""Offline order, visibility and style checks for the pinned PoE2 DEFAULT releases."""

import json
from collections import Counter
from itertools import product

import neversink as ns
from build import TARGET, generate, plain_filter
from filter_rules import CASH, GEAR, NUM, STUDY, TYPES, indexed, item, parse, play
from market import CAT, ROOT, require
from policy import FLOOR, GOLD_BORDER, GOLD_FONT, HIGHLIGHT, HIGHLIGHT_GROUP, PRICE_GROUP


def check_blocks(bs):
    require(bs and bs[-1].show and not bs[-1].cond, "missing terminal Show")
    require(len({b.tag for b in bs}) == len(bs), "duplicate block id")
    custom = [b for b in bs if b.group in (PRICE_GROUP, HIGHLIGHT_GROUP)]
    require(custom and any(not b.show for b in custom), "missing price rules")
    for b in bs:
        require(b.cond or b is bs[-1], "early catch-all")
        cond = {k: (op, v) for k, op, v in b.cond}
        if not b.show:
            test, classes = cond.get("Class", ("", set()))
            require(
                test == "==" and classes and classes <= GEAR | {"Jewels", "Waystones"},
                "currency or progression Hide " + b.tag,
            )
        if b.group not in (PRICE_GROUP, HIGHLIGHT_GROUP):
            continue
        gold = b.group == HIGHLIGHT_GROUP
        if gold:
            require(b.show and b.act.get("SetBorderColor") == GOLD_BORDER, "unsafe highlight")
        require(
            set(cond)
            == {
                "Rarity",
                "AreaLevel",
                "ItemLevel",
                "AlwaysShow",
                "Corrupted",
                "Mirrored",
                "Class",
                "BaseType",
                "Sockets",
                "Quality",
            },
            "base conditions changed",
        )
        require(
            cond["Rarity"][0] == "=="
            and cond["Rarity"][1] <= {"Normal", "Magic"}
            and cond["AreaLevel"] == (">=", 65),
            "rarity or campaign leak",
        )
        require(
            all(cond[k] == ("=", False) for k in ("AlwaysShow", "Corrupted", "Mirrored")),
            "special status leak",
        )
        test, names = cond["BaseType"]
        require(
            test == "=="
            and names <= STUDY
            and not names & CASH
            and (
                gold
                or (
                    not names & ns.EXOTIC
                    and not ("Normal" in cond["Rarity"][1] and names & ns.CHANCE_BASES)
                )
            ),
            "unsafe base filter list",
        )
        op, classes = cond["Class"]
        require(
            op == "==" and classes <= GEAR and all(CAT["proof"][n][0] in classes for n in names),
            "price rule class mismatch",
        )
        require("Continue" not in b.act and (b.show or not b.act), "price rule actions")
    return custom


def market_expected(m, x, native):
    """Compute visibility and the border independently from the individual observations."""
    if (
        x["Rarity"] not in ("Normal", "Magic")
        or x["AreaLevel"] < 65
        or any(x.get(k) for k in ("AlwaysShow", "Corrupted", "Mirrored"))
    ):
        return None, False
    name, level = x["BaseType"], x["ItemLevel"]
    extra = x.get("Sockets", 0) > CAT["proof"][name][1]
    quality = x.get("Quality", 0) >= 21
    if extra or quality:
        if level < 79:
            return None, False
        keys = (["s"] if extra else []) + (["q"] if quality else [])
        prices = m["exceptional"].get(name, {})
        rows = [prices.get(k + ("79" if level < 82 else "82")) for k in keys]
    else:
        band = (
            "<75"
            if level < 75
            else "75-79"
            if level <= 79
            else str(level)
            if level <= 82
            else "83+"
        )
        rows = [m["normal"].get(name, {}).get(band)]
    gold = any(row and row["ex"] >= HIGHLIGHT for row in rows)
    if native.group in ("exoticbases", "chancing") or native.tier in {
        "overqual1q1",
        "oversockt1s3",
        "oversockt1s2",
        "chancingoverqual",
        "chancingoversocket3",
        "chancingoversocket2",
    }:
        return None, gold
    if all(row and row["ex"] < FLOOR for row in rows):
        return False, False
    return (True if any(row and row["ex"] >= FLOOR for row in rows) else None), gold


def protected_region(text):
    # The same headings occur in the introductory table of contents.
    first = text.rindex("# [[2800]] Uniques")
    return text[first : text.index("# [[2900]]", first)]


def verify(text, m):
    bs = parse(text)
    custom = check_blocks(bs)
    unique_body = protected_region(text)
    require(
        unique_body == protected_region(ns.source(4))
        and len([b for b in bs if b.group == "uniques"])
        == unique_body.count("Rarity Unique")
        == 18,
        "NS4 unique section changed",
    )
    require(ns.FOUR[ns.CHANCING] + "\n\n" in text, "NS4 chancing changed")
    require(text == generate(m), "unexpected edits to generated filter")
    totals = Counter()
    four = indexed(parse(ns.source(4)))
    five = indexed(parse(ns.source(5)))
    unpriced = indexed(parse(ns.assemble("")))
    plain = indexed(parse(plain_filter(m)))
    actual = indexed(bs)
    reached = set()

    def replay(x, group, expected=None):
        out = actual(x)
        if expected is not None and out.show != expected:
            raise ValueError(f"{group} {x} matched {out.tag}, visibility expected {expected}")
        reached.add(out.line)
        totals[group] += 1
        return out

    def replay_gear(x, group):
        ref = unpriced(x)
        expected, gold = market_expected(m, x, ref)
        hit = replay(x, group, ref.show if expected is None else expected)
        old = plain(x)
        require((hit.group == HIGHLIGHT_GROUP) == gold, "incorrect 30E marker " + hit.tag)
        require(old.show == hit.show, "style changed visibility")
        if gold:
            actions = dict(old.act)
            actions["SetBorderColor"] = GOLD_BORDER
            actions["SetFontSize"] = str(max(GOLD_FONT, int(old.act["SetFontSize"])))
            require(hit.act == actions, f"highlight changed native cues {x} {hit.tag} {old.tag}")
            require((hit.kind == "chance") == (old.kind == "chance"), "chance style changed")
        else:
            require(hit.act == old.act, "style changed outside 30E range")
            if expected is None:
                require(hit.tag == ref.tag and hit.act == ref.act, "stock rule changed " + hit.tag)
            elif x["Rarity"] == "Magic" and not (
                x.get("Quality", 0) >= 21 or x.get("Sockets", 0) > CAT["proof"][x["BaseType"]][1]
            ):
                require(hit.group == PRICE_GROUP, "blue price rule bypassed " + hit.tag)
        return hit

    # No match can fall through a Hide for a currency class, including a new class.
    cash_types = TYPES - GEAR - {"Waystones", "Jewels"}
    cash_types |= {"Currency", "Unknown Currency", "Socketable", "Uncut Skill Gem", "Unknown"}
    for cls, area, level, count, rarity in product(
        sorted(cash_types),
        (1, 64, 65, 79, 83, 100),
        (1, 81, 100),
        (1, 2, 5, 20, 9999),
        ("Normal", "Magic", "Rare"),
    ):
        replay(
            item(cls, "Unpriced", rarity, AreaLevel=area, ItemLevel=level, StackSize=count),
            "specialClasses",
            True,
        )
    for name in sorted(CASH):
        for cls in ("Stackable Currency", "Augment", "Omen", "Map Fragments", "Wombgifts"):
            for area, stack in (
                (1, 1),
                (64, 2),
                (65, 1),
                (79, 1),
                (79, 4),
                (79, 8),
                (83, 20),
                (100, 9999),
            ):
                x = item(cls, name, AreaLevel=area, ItemLevel=area, StackSize=stack)
                hit = replay(x, "currency", True)
                require(int(hit.act.get("SetFontSize", 32)) >= 30, "minimized currency " + name)
    for b in sorted(set(CAT["unique"]) | STUDY | {"New unique"}):
        cls = CAT["proof"].get(b, ["New"])[0]
        for extra in (
            {},
            {"Corrupted": True},
            {"Sockets": 3},
            {"Quality": 27},
            {"TwiceCorrupted": True},
        ):
            x = item(cls, b, "Unique", **extra)
            hit = replay(x, "unique", True)
            require(hit.tag == four(x).tag, "wrong NS4 unique " + b)
        for unique in CAT["unique"].get(b, []):
            # Change the hidden identity and affixes of a drop without changing its label.
            x = item(cls, b, "Unique", Name=unique, Identified=False, mods=["unobservable", unique])
            require(
                replay(x, "unique", True).tag == four(item(cls, b, "Unique")).tag,
                "unidentified outcome leak",
            )
    for b in ns.CHANCE_BASES:
        for level in (1, 65, 79, 80, 81, 82, 83, 100):
            for r, corrupt, mirror in product(
                ("Normal", "Magic", "Rare", "Unique"), (True, False), (True, False)
            ):
                x = item("Belts", b, r, ItemLevel=level, Corrupted=corrupt, Mirrored=mirror)
                hit = replay_gear(x, "chance")
                require(
                    (hit.kind == "chance") == (r == "Normal" and not corrupt and not mirror),
                    "chancing rarity/state",
                )
                if hit.group == PRICE_GROUP:
                    require(r == "Magic", "belt price leak")
    # These decisions are computed from ungrouped prices independently of the generator.
    for b in sorted(STUDY):
        cls, cap, _, _ = CAT["proof"][b]
        for level in (1, 74, 75, 78, 79, 80, 81, 82, 83, 100):
            for sockets, q in (
                (0, 0),
                (cap, 20),
                (0, 21),
                (cap, 24),
                (cap, 27),
                *(([(cap + 1, 0), (cap + 1, 21), (cap + 1, 24), (cap + 1, 27)]) if cap else []),
            ):
                for rarity, group in (("Normal", "white"), ("Magic", "blue")):
                    x = item(cls, b, rarity, ItemLevel=level, Quality=q, Sockets=sockets)
                    replay_gear(x, group)
            if level == 81:
                for rarity in ("Normal", "Magic", "Rare"):
                    for state in (
                        {"AreaLevel": 64},
                        {"AreaLevel": 65},
                        {"Corrupted": True},
                        {"Mirrored": True},
                        {"AlwaysShow": True},
                    ):
                        x = item(cls, b, rarity, ItemLevel=level, **state)
                        hit = replay_gear(x, "status")
                        if state != {"AreaLevel": 65}:
                            require(
                                hit.group not in (PRICE_GROUP, HIGHLIGHT_GROUP),
                                "gate outside scope",
                            )
        for r, level, tier in product(("Magic", "Rare"), (65, 74, 79, 80, 81, 82, 83), range(6)):
            x = item(cls, b, r, ItemLevel=level, UnidentifiedItemTier=tier, Identified=False)
            hit = replay_gear(x, "unidentified")
            require(five(x).show <= unpriced(x).show <= four(x).show, "unpriced NS envelope")
            if r == "Rare":
                require(
                    hit.group not in (PRICE_GROUP, HIGHLIGHT_GROUP), "price rule reached rare gear"
                )
            if level == 81 and tier == 0:
                require(
                    actual(dict(x, mods=["Hellion's", "Runic", "Merciless"])) is hit,
                    "unknown affix used for gear",
                )
        for state in ({"Quality": 21}, {"Sockets": cap + 1}, {"AreaLevel": 64}):
            x = item(cls, b, "Rare", ItemLevel=80, **state)
            hit = replay_gear(x, "rare")
            require(five(x).show <= hit.show <= four(x).show, "rare envelope " + b)
    for tier, region, r in product(range(1, 17), (64, 77, 78, 79, 82), ("Normal", "Magic", "Rare")):
        x = item("Waystones", "Waystone", r, AreaLevel=region, WaystoneTier=tier)
        hit = replay(x, "maps")
        require(five(x).show <= hit.show <= four(x).show, "map envelope")
        if region == 79 and r == "Normal":
            require(hit.show == (tier >= 13), "mapping threshold")
    for cls, name in [
        ("Quest Items", "Quest"),
        ("Instance Local Items", "Unknown"),
        ("Pinnacle Keys", "Origin Core"),
        ("Coin", "Djinn Barya"),
        ("Vault Keys", "New Key"),
        ("Quest Items", "Silver Key"),
        ("Coin", "Inscribed Ultimatum"),
    ]:
        replay(item(cls, name), "progress", True)
    # Prove each new block has a winning match in the full ordered filter, including low bands.
    for b in custom:
        require(b.line in reached, "unreachable price rule " + b.tag)
        base = sorted(next(v for k, op, v in b.cond if k == "BaseType"))[0]
        x = item(CAT["proof"][base][0], base, "Magic", ItemLevel=1)
        for k, op, v in b.cond:
            if k in NUM and op in (">=", "", "=", "=="):
                x[k] = v
        for rarity in next(v for k, _, v in b.cond if k == "Rarity"):
            x["Rarity"] = rarity
            require(play(bs, x) is b and actual(x) is b, "shadowed rule " + b.tag)
            totals["order"] += 1
    return {
        "total": sum(totals.values()),
        "blocks": len(bs),
        "reachable": len(reached),
        "priceBlocks": len(custom),
        "highlightBlocks": sum(b.group == HIGHLIGHT_GROUP for b in custom),
        "ns4UniquesIdentical": True,
        **totals,
    }


if __name__ == "__main__":
    if (ROOT / "Last-update.json").is_file():
        from update import read_set, validate_set
        from versions import FIRST, target, version

        files = read_set(ROOT)
        market = validate_set(files)
        name = target(files)
        text = files[name].decode()
        if version(files) == FIRST:
            check_blocks(parse(text))
            result = {"legacyReleaseVerified": True}
        else:
            result = verify(text, market)
    else:
        name = TARGET
        market = json.loads((ROOT / "market.json").read_bytes())
        result = verify((ROOT / name).read_text(encoding="utf8"), market)
    print(json.dumps(dict(file=name, **result), ensure_ascii=False))
