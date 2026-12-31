"""Offline boundary and failed-refresh exercises. No network or writes outside a disposable test directory."""

import csv
import io
import json
import tempfile
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch

import update
from build import ROOT, plain_filter
from versions import FIRST, filename, target, version
from market import CAT, require
import neversink as ns
from policy import (
    FLOOR,
    GOLD_BORDER,
    GOLD_FONT,
    HIGHLIGHT,
    HIGHLIGHT_GROUP,
    PRICE_GROUP,
    PRICE_TABLE,
    price_kind,
)
from sources import check_snapshot, parse_mrw, parse_way
from update import INTERVAL, read_set, replace_set, run, validate_set
from verify import indexed, item, parse, protected_region, verify


def reject(fn):
    try:
        fn()
    except (ValueError, RuntimeError, KeyError, OSError, TypeError):
        return
    raise AssertionError("expected rejection")


def audit(folder=ROOT):
    initial = read_set(folder)
    if version(initial) == FIRST:
        initial = read_set(folder / "previous")
    m = validate_set(initial)
    original_name = target(initial)
    text = initial[original_name].decode()
    ts = m["ts"]

    firsthide = text.index(f"Hide # $type->{PRICE_GROUP}")
    first_uni = text.index("Show # %H4 $type->uniques")
    require(protected_region(text).count("Rarity Unique") == 18, "unique section not located")
    changed_unique = text[:first_uni] + text[first_uni:].replace(
        "SetFontSize 40", "SetFontSize 35", 1
    )
    require(
        protected_region(text) != protected_region(changed_unique), "unique change not detected"
    )
    malformed = [
        changed_unique,
        text.replace(f"SetBorderColor {GOLD_BORDER}", "SetBorderColor 255 127 127 255", 1),
        text.replace(f"Show # $type->{HIGHLIGHT_GROUP}", f"Hide # $type->{HIGHLIGHT_GROUP}", 1),
        "Hide\n" + text,
        text[: text.rfind("Show # $type->anyremaining")],
        text.replace("Class ==", 'Class == "Not A Real Class"', 1),
        text.replace("SetFontSize 42", "SetFontSize 99", 1),
        text.replace("SetFontSize", "InvalidCmd", 1),
        text.replace("SetFontSize 42", "SetFontSize 42\n\tPlayAlertSound 2 48", 1),
        text[:first_uni] + text[first_uni:].replace("Show #", "Hide #", 1),
        text.replace("Show # %H1 $type->currency", "Hide # %H1 $type->currency", 1),
        text.replace("Continue\n", "Continue\n\tRarity Rare\n", 1),
    ]
    for k, v in [
        ("Class ==", 'Class == "Stackable Currency"'),
        ("AreaLevel >= 65", "AreaLevel >= 1"),
        ("Rarity Normal Magic", "Rarity Normal Magic Rare"),
        ("Rarity Normal Magic", "Rarity Normal"),
        ("Rarity Normal Magic", "Rarity Magic"),
        ("BaseType ==", 'BaseType == "Exalted Orb"'),
        ("BaseType ==", 'BaseType == "Heavy Belt"'),
        ("BaseType ==", "BaseType"),
        ("Corrupted False", "Corrupted True"),
        ("AlwaysShow False", "AlwaysShow True"),
        ("Mirrored False", "Mirrored True"),
    ]:
        malformed.append(text[:firsthide] + text[firsthide:].replace(k, v, 1))
    for bad in malformed:
        require(text != bad, "no-op mutation")
        reject(lambda: verify(bad, m))
    require(
        (FLOOR, HIGHLIGHT, GOLD_FONT, GOLD_BORDER) == (12, 30, 42, "255 202 82 255"),
        "style contract",
    )
    below, at, above = 11.99, 12, 12.01
    for q, visible in [(below, False), (at, True), (above, True)]:
        require((price_kind({"ex": q, "n": 25}) != "hide") == visible, "12E comparison")
    reject(lambda: parse_way({"league": "other"}, ts))
    reject(lambda: parse_mrw("League: Other"))
    for k, v in [
        ("league", "wrong"),
        ("normal", {}),
        ("exceptional", {}),
        ("wayFX", 0),
        ("mrwFX", 0),
        ("asOf", "1998-01-01"),
    ]:
        reject(lambda: check_snapshot(dict(m, **{k: v})))
    cases = {}

    with tempfile.TemporaryDirectory(prefix="audit-", dir=folder) as tmp:
        root = Path(tmp)
        replace_set(root, initial, {})

        def nofetch():
            raise AssertionError("unexpected network access")

        require(
            run(root, fetch=nofetch, now=ts + INTERVAL - 1)["remainingSeconds"] == 1, "early query"
        )
        due = ts + INTERVAL
        changed = deepcopy(m)
        changed["ts"] = due
        for key in ("normal", "exceptional"):
            for b, quotes in changed[key].items():
                changed[key][b] = dict(reversed(list(quotes.items())))
        for name, level, x in [
            ("Greatsword", "80", below),
            ("Greatsword", "81", at),
            ("Warmonger Bow", "81", above),
            ("Gold Amulet", "82", below),
        ]:
            changed["normal"][name][level].update(ex=x, p10=x * 0.75, lo=x * 0.95, hi=x * 1.05)
        # Exercise the style boundary without relying on current market prices.
        bow = changed["normal"]["Warmonger Bow"]
        for band, value in (("80", 29.99), ("82", 30), ("83+", 30.01)):
            bow[band] = dict(bow["81"], ex=value)
        lower = deepcopy(changed)
        lower["normal"]["Warmonger Bow"]["82"]["ex"] = 29.99
        for source, dest, direction in [
            (lower, changed, "highlightUp"),
            (changed, lower, "highlightDown"),
        ]:
            counts, report = update.delta(source, dest)
            require(
                counts[direction] == 1
                and counts["crossedUp"] == counts["crossedDown"] == 0
                and report.decode("utf-8-sig").count("金框") == 2,
                "30E crossing",
            )
        changed["normal"]["Gold Ring"].pop("81", None)
        changed["normal"]["Heavy Belt"]["82"] = dict(
            ex=below, n=40, age=1, lo=below * 0.9, hi=below * 1.1, end=changed["asOf"]
        )
        changed["normal"]["Utility Belt"]["82"] = dict(changed["normal"]["Heavy Belt"]["82"])
        # A white-only NS chancing exemption must not spread to the matching blue item.
        chance_only = next(
            b
            for b in sorted(ns.CHANCE_SOCKET - ns.HIGH_SOCKET - ns.EXOTIC)
            if {"s79", "q79"} <= set(changed["exceptional"].get(b, {}))
        )
        for band in ("s79", "q79"):
            changed["exceptional"][chance_only][band]["ex"] = below
        changed["exceptional"]["Ancestral Tiara"]["s79"]["ex"] = below
        ordinary = next(
            b
            for b, rows in sorted(changed["exceptional"].items())
            if "q79" in rows
            and "s79" in rows
            and b not in ns.HIGH_SOCKET | ns.CHANCE_SOCKET | ns.EXOTIC
        )
        changed["exceptional"][ordinary]["s79"]["ex"] = below
        changed["exceptional"][ordinary]["q79"]["ex"] = below
        for band, value in (("s82", below), ("q82", at)):
            changed["exceptional"][ordinary][band] = dict(
                changed["exceptional"][ordinary][band[0] + "79"], ex=value
            )
        changed["exceptional"]["Ancestral Tiara"]["q79"]["ex"] = below

        tiara = changed["exceptional"]["Ancestral Tiara"]
        for key, value in (("s82", 30), ("q82", 29.99)):
            tiara[key] = dict(tiara[key[0] + "79"], ex=value)

        def broken():
            raise RuntimeError("offline")

        for fn in [
            broken,
            lambda: dict(changed, league="wrong"),
            lambda: dict(changed, exceptional={}),
            lambda: m,
        ]:
            reject(lambda: run(root, fetch=fn, now=due))
            require(
                read_set(root) == initial and not (root / "previous").exists(),
                "source failure wrote a file",
            )
        local = root / original_name
        local.write_bytes(initial[original_name] + b"# player change\n")
        reject(lambda: run(root, fetch=nofetch, now=due))
        require(local.read_bytes().endswith(b"# player change\n"), "overwrote manual change")
        local.write_bytes(initial[original_name])
        result = run(root, fetch=lambda: changed, now=due)
        require(
            result["status"] == "updated" and read_set(root / "previous") == initial,
            "four-hour refresh",
        )
        now = read_set(root)
        new_name = filename(version(initial) + 1)
        require(
            target(now) == new_name
            and result["version"] == version(initial) + 1
            and not local.exists()
            and result["previous"] == original_name,
            "release numbering",
        )
        require(validate_set(now) == changed, "incorrect refreshed market")
        stats = json.loads(now["Last-update.json"])["validation"]

        checks = verify(now[new_name].decode("utf8"), changed)
        require(checks == stats, "verification differs from receipt")
        same = update.render(
            validate_set(now), now[new_name].decode("utf8"), checks, new_name
        ).encode("utf8")
        require(same == now["Guide.html"], "unstable handbook source order")
        fast = indexed(parse(now[new_name].decode()))

        def csv_rows(name):
            return list(csv.reader(io.StringIO(now[name].decode("utf-8-sig"))))

        sheet = csv_rows(PRICE_TABLE)
        changes = csv_rows("Latest-changes.csv")
        guide = now["Guide.html"].decode()
        receipt = json.loads(now["Last-update.json"])
        require(
            receipt["thresholdE"] == FLOOR
            and receipt["highlightE"] == HIGHLIGHT
            and f"{HIGHLIGHT_GROUP}/" in guide
            and f"≥ {HIGHLIGHT} E" in guide
            and receipt["file"] == new_name
            and PRICE_TABLE in guide
            and f"≥ {FLOOR} E" in guide
            and f"{PRICE_GROUP}/" in guide
            and all(f"{FLOOR}E" in col for col in sheet[0][6:8]),
            "threshold mismatch between filter, guide, receipt and table",
        )
        require(
            all(len(row) == 16 for row in sheet)
            and all(len(row) == 8 for row in changes)
            and all(
                ("金框" in cell) == (float(row[5]) >= 30) for row in sheet[1:] for cell in row[6:8]
            )
            and any(
                row[1] == "Heavy Belt" and row[3] == "82" and row[6:8] == ["機會石白底保留", "隱藏"]
                for row in sheet
            ),
            "white and blue CSV split",
        )
        require(
            update.delta(m, m)[0]["crossedUp"] == 0
            and receipt["pricedRarities"] == ["Normal", "Magic"],
            "receipt scope",
        )
        for c, b, level, sockets, q, expect in [
            ("Two Hand Swords", "Greatsword", 80, 0, 0, False),
            ("Two Hand Swords", "Greatsword", 81, 0, 0, True),
            ("Bows", "Warmonger Bow", 81, 0, 0, True),
            ("Amulets", "Gold Amulet", 82, 0, 0, False),
            ("Rings", "Gold Ring", 81, 0, 0, True),
            ("Belts", "Heavy Belt", 82, 0, 0, True),
            ("Helmets", "Ancestral Tiara", 81, 2, 0, True),
            ("Helmets", "Ancestral Tiara", 81, 0, 21, False),
            ("Helmets", "Ancestral Tiara", 81, 2, 21, True),
            ("Stackable Currency", "Exalted Orb", 1, 0, 0, True),
            ("Stackable Currency", "New", 80, 0, 0, True),
        ]:
            require(
                fast(item(c, b, ItemLevel=level, Sockets=sockets, Quality=q)).show == expect,
                "round-trip " + b,
            )

        previous_style = indexed(parse(plain_filter(changed)))
        for rarity in ("Normal", "Magic"):
            for level, should_highlight in [(80, False), (82, True), (83, True)]:
                x = item("Bows", "Warmonger Bow", rarity, ItemLevel=level)
                hit = fast(x)
                expected = dict(previous_style(x).act)
                if should_highlight:
                    expected["SetBorderColor"] = GOLD_BORDER
                    expected["SetFontSize"] = str(max(GOLD_FONT, int(expected["SetFontSize"])))
                require(
                    hit.show
                    and (hit.group == HIGHLIGHT_GROUP) == should_highlight
                    and hit.act == expected,
                    "30E threshold or cues",
                )
                for state in ("Corrupted", "Mirrored", "AlwaysShow"):
                    require(
                        fast(dict(x, **{state: True})).group != HIGHLIGHT_GROUP, "30E status leak"
                    )
            for sockets, quality, marked in [
                (1, 21, False),
                (2, 0, True),
                (2, 21, True),
                (2, 27, True),
            ]:
                x = item(
                    "Helmets",
                    "Ancestral Tiara",
                    rarity,
                    ItemLevel=82,
                    Sockets=sockets,
                    Quality=quality,
                )
                require(
                    fast(x).show and (fast(x).group == HIGHLIGHT_GROUP) == marked, "30E exceptional"
                )
        reference = indexed(parse(ns.source(4)))
        for count in (1, 2, 4, 5, 8, 20):
            x = item("Stackable Currency", "Breach Splinter", StackSize=count)
            require(fast(x).show and fast(x).act == reference(x).act, "native stack icon")
        for name in ns.CHANCE_BASES:
            require(
                fast(item("Belts", name, ItemLevel=82)).kind == "chance", "chancing below threshold"
            )
            blue = fast(item("Belts", name, "Magic", ItemLevel=82))
            require(blue.group == PRICE_GROUP and not blue.show, "blue belt inherited chancing")
        unpriced = indexed(parse(ns.assemble("")))
        for b, level, expected in [
            ("Greatsword", 80, False),
            ("Greatsword", 81, True),
            ("Warmonger Bow", 81, True),
            ("Gold Amulet", 82, False),
        ]:
            for tier in (0, 2, 5):
                x = item(CAT["proof"][b][0], b, "Magic", ItemLevel=level, UnidentifiedItemTier=tier)
                hit = fast(x)
                require(hit.group == PRICE_GROUP and hit.show == expected, "blue threshold " + b)
                if expected:
                    require(
                        hit.act["MinimapIcon"] == "1 Yellow Diamond"
                        and "SetTextColor" not in hit.act,
                        "preserve Magic text colour",
                    )
                for state in ("Corrupted", "Mirrored", "AlwaysShow"):
                    y = dict(x, **{state: True})
                    require(fast(y).tag == unpriced(y).tag, "blue status exception")
        for tier in (0, 5):
            x = item("Rings", "Gold Ring", "Magic", ItemLevel=81, UnidentifiedItemTier=tier)
            require(fast(x).tag == unpriced(x).tag, "missing Magic price should keep NS4.5")
        c, max_sockets = CAT["proof"][chance_only][:2]
        for sockets, quality in [(max_sockets + 1, 0), (0, 24), (max_sockets + 1, 24)]:
            x = item(c, chance_only, ItemLevel=80, Sockets=sockets, Quality=quality)
            require(
                fast(x).kind == "chance" and not fast(dict(x, Rarity="Magic")).show,
                "blue exceptional inherited chancing",
            )
        cls, cap = CAT["proof"][ordinary][:2]
        for rarity in ("Normal", "Magic"):
            for n, q in [(cap, 21), (cap + 1, 0), (cap + 1, 21)]:
                x = item(cls, ordinary, rarity, ItemLevel=81, Sockets=n, Quality=q)
                require(not fast(x).show, "unprotected exceptional under threshold")
                require(
                    fast(dict(x, ItemLevel=82)).show == (q == 21),
                    "quality at the threshold should protect combined drops",
                )
        prior = indexed(parse(text))
        for b in CAT["study"]:
            cls = CAT["proof"][b][0]
            for rarity in ("Rare", "Unique"):
                for level in (80, 81, 82):
                    x = item(cls, b, rarity, ItemLevel=level)
                    require(fast(x).tag == prior(x).tag, "price affected Rare or Unique")
        style = fast(item("Two Hand Swords", "Greatsword", ItemLevel=81))
        require(
            style.act.get("SetBorderColor", "").startswith("255 127 127")
            and style.group == ns.ECONOMY,
            "native economy style",
        )

        require(run(root, fetch=nofetch, now=due)["remainingSeconds"] == INTERVAL, "not idempotent")
        original = update.atomic

        def injected(path, data):
            if path == root / original_name:
                raise OSError("injected write failure")
            original(path, data)

        with patch.object(update, "atomic", injected):
            reject(lambda: replace_set(root, initial, now))
        require(read_set(root) == now, "torn update")
        run(root, mode="rollback", fetch=nofetch, now=due)
        after = read_set(root)
        for k in [original_name, "Guide.html", PRICE_TABLE, "market.json"]:
            require(after[k] == initial[k], "rollback mismatch " + k)
        validate_set(after)
        require(after == initial and read_set(root / "previous") == now, "exact rollback")
        require(
            run(root, mode="status", now=due)["nextVersion"] == version(initial) + 2,
            "rollback must not reuse a release number",
        )
        # Roll back, then refresh twice. Issued numbers must be monotonic in both slots.
        future = deepcopy(changed)
        future["ts"] += INTERVAL
        before = read_set(root / "previous")
        newer_name = filename(version(initial) + 2)
        (root / newer_name).write_bytes(b"personal file")
        reject(lambda: run(root, mode="now", fetch=lambda: future, now=due))
        require(
            (root / newer_name).read_bytes() == b"personal file"
            and read_set(root) == after
            and read_set(root / "previous") == before,
            "version collision",
        )
        (root / newer_name).unlink()
        for step in (2, 3):
            future["ts"] = ts + INTERVAL * step
            result = run(root, mode="due", fetch=lambda: future, now=future["ts"])
            n = version(initial) + step
            require(
                result["version"] == n
                and target(read_set(root)) == filename(n)
                and target(read_set(root / "previous")) == filename(n - 1)
                and {p.name for p in root.rglob("*.filter")} == {filename(n - 1), filename(n)},
                "keep last two releases",
            )
        cases.update(
            localRetention=2,
            versionCollision=True,
            rollbackThenUpdate=True,
            rejected_filters=len(malformed),
            source_failures=12,
            boundary_values=6,
            highlightCases=14,
            highlightCrossings=2,
            replay_examples=11,
            stack_styles=6,
            rareUniquePriceIsolation=len(CAT["study"]) * 6,
            blueThresholdCases=12,
            normalOnlyChance=True,
            elapsed_seconds=[14399, 14400],
            idempotent=True,
            manual_edit_preserved=True,
            write_error_restored=True,
            rollback=True,
        )
    return cases


def audit_log(folder=ROOT):
    import time

    from journal import HTML, KEEP, LOG, Journal, inspect_log
    from update import dispatch

    t = int(time.time())
    base = read_set(folder)
    m = validate_set(base)
    require(KEEP == 259200, "retention length")
    with tempfile.TemporaryDirectory(prefix="log-test-", dir=folder) as temp:
        root = Path(temp)
        replace_set(root, base, {})
        for when, key in [
            (t - KEEP - 60, "past-limit"),
            (t - KEEP, "at-limit"),
            (t - KEEP + 1, "keep-one"),
            (t, "keep-latest"),
        ]:
            j = Journal(root, "due", False, clock=lambda: when)
            j.event("stage", name=key)
            j.finish("not due")
        rows = inspect_log(root, t)
        require(len(rows) == 6 and min(r["time"] for r in rows) == t - KEEP + 1, "bad 72h boundary")
        for file in [LOG, HTML]:
            body = (root / file).read_text(encoding="utf8")
            require(
                "keep-one" in body
                and "keep-latest" in body
                and not any(n in body for n in ["past-limit", "at-limit"]),
                "retention not persisted",
            )

        def network_error():
            raise RuntimeError("curl: (28) secret-example-do-not-log")

        def pc_error(payload, previous):
            raise RuntimeError("SFTP secret-example-do-not-log")

        reject(lambda: dispatch(root, mode="now", fetch=network_error, now=m["ts"] + 1))
        reject(lambda: dispatch(root, pc=True, transport=pc_error, now=m["ts"] + 1))
        skip = dispatch(root, mode="due", now=m["ts"] + 1)
        result = dispatch(root, mode="log")
        final = [x for x in result if x["event"] == "finish"]
        require(
            final[-3]["code"] == "CURL_28" and final[-3]["stage"] == "sources",
            "no source fault log",
        )
        require(final[-2]["code"] == "PC_SFTP" and final[-2]["stage"] == "pc", "no sync fault log")
        require(final[-1]["status"] == skip["status"] == "not due", "no skip log")
        require(read_set(root) == base, "log wrote user version")
        require(
            not any(
                "secret-example-do-not-log" in (root / n).read_text(encoding="utf-8")
                for n in [LOG, HTML]
            ),
            "raw exception in journal",
        )
        require(
            inspect_log(root, t + 2 * KEEP) == [] and not (root / LOG).read_bytes(),
            "expiry not persistent",
        )
        require(
            "keep-latest" not in (root / HTML).read_text(encoding="utf8"), "HTML expiry missing"
        )
    return dict(
        retentionHours=72,
        exactCutoff=True,
        skips=True,
        sourceFailure=True,
        syncFailure=True,
        redacted=True,
        expiredFilesCleared=True,
    )


def audit_versions():
    from pc_transfer import selected, sync
    from versions import number_of, sha

    v5, v6, v7, v8, v9 = (filename(i) for i in range(5, 10))
    for invalid in (
        "Ange-T15-v5.filter",
        "Ange-T15-v0006.filter",
        "../" + v6,
        "other.filter",
        "Ange-T15-v006.filter.bak",
    ):
        reject(lambda: number_of(invalid))
    for encoding in ("utf-16", "utf-8-sig"):
        ini = f"item_filter={v6}\nitem_filter_loaded_successfully={v5[:-7]}\n"
        require(
            selected(ini.encode(encoding)) == {v6.casefold(), v5.casefold()}, "selection decoder"
        )
    reject(lambda: selected(b"item_filter=unknown"))
    reject(lambda: selected(b"item_filter=a\nitem_filter=b\nitem_filter_loaded_successfully=a"))

    class Folder:
        def __init__(self):
            self.data = {"personal.filter": b"manual", "Ange-T15-test.filter": b"manual"}
            self.active = set()
            self.bad_upload = False
            self.calls = []

        def selection(self):
            return {n.casefold() for n in self.active}

        def read(self, name):
            return self.data[name]

        def names(self):
            return set(self.data)

        def add(self, name, body):
            require(name not in self.data, "overwriting a filter")
            self.calls.append(("add", name))
            self.data[name] = b"damaged" if self.bad_upload else body

        def retire(self, name, expected):
            require(name not in self.active and self.data[name] == expected, "unsafe cleanup")
            self.calls.append(("retire", name))
            del self.data[name]

    pc = Folder()
    other = dict(pc.data)
    a = {v6: b"six", v5: b"five"}
    result, known = sync(pc, a, {})
    require(result["verified"] and pc.data == {**a, **other}, "initial pair")
    pc.calls.clear()
    sync(pc, a, known)
    require(not pc.calls, "resend should not rewrite")
    pc.active = {v6}
    b = {v7: b"seven", v6: b"six"}
    result, known = sync(pc, b, known)
    require(
        result["removed"] == [v5]
        and pc.data == {**b, **other}
        and pc.calls == [("add", v7), ("retire", v5)],
        "third release",
    )
    c = {v8: b"eight", v7: b"seven"}
    result, known = sync(pc, c, known)
    require(result["protected"] and set(known) == {v6, v8}, "selected filter was not protected")
    pc.active = {v8}
    result, known = sync(pc, c, known)
    require(not result["protected"] and pc.data == {**c, **other}, "pending rotation")
    d = {v9: b"nine", v8: b"eight"}
    pc.data[v7] = b"manual"
    before = dict(pc.data)
    reject(lambda: sync(pc, d, known))
    require(pc.data == before, "manual edit was lost")
    pc.data[v7] = b"seven"
    reject(lambda: sync(pc, b, known))
    reject(lambda: sync(pc, d, {"personal.filter": sha(b"manual")}))
    pc.bad_upload = True
    reject(lambda: sync(pc, d, known))
    require(pc.data[v7] == b"seven" and pc.data[v8] == b"eight", "pruned before read-back")
    return dict(
        numbered=True,
        twoSlots=True,
        activeProtected=True,
        manualEditProtected=True,
        staleKitRejected=True,
        resendIdempotent=True,
        verifiedBeforeCleanup=True,
    )


def run_tests(folder):
    return dict(audit(folder), journal=audit_log(folder), delivery=audit_versions())


if __name__ == "__main__":
    if (ROOT / "make_kit.py").is_file():
        from make_kit import export

        with tempfile.TemporaryDirectory(prefix="ange-audit-") as temp:
            kit = Path(temp) / "kit"
            export(kit)
            result = run_tests(kit)
    else:
        result = run_tests(ROOT)
    print(json.dumps(result, ensure_ascii=False))
