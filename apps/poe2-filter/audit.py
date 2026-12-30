"""Offline boundary and failed-refresh exercises. No network or writes outside a disposable test directory."""

import json
import tempfile
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch

import update
from build import ROOT, TARGET
from market import require
from policy import price_kind, unique_groups
from sources import check_snapshot, parse_mrw, parse_scout, parse_way
from update import INTERVAL, read_set, replace_set, run, validate_set
from verify import check_blocks, indexed, item, parse


def reject(fn):
    try:
        fn()
    except (ValueError, RuntimeError, KeyError, OSError, TypeError):
        return
    raise AssertionError("expected rejection")


def audit(folder=ROOT):
    initial = read_set(folder)
    m = validate_set(initial)
    text = initial[TARGET].decode()
    ts = m["ts"]
    firsthide = text.index("\nHide\n")
    malformed = [
        "Hide\n" + text,
        text.rsplit("\nShow\n", 1)[0],
        text.replace("Class ==", 'Class == "Not A Real Class"', 1),
        text.replace("SetFontSize 36", "SetFontSize 99", 1),
        text.replace("SetFontSize", "HasExplicitMod", 1),
        text.replace("SetFontSize", "Continue", 1),
        text.replace("SetFontSize", "InvalidCmd", 1),
    ]
    for k, v in [
        ("Class ==", 'Class == "Stackable Currency"'),
        ("AreaLevel >= 65", "AreaLevel >= 1"),
        ("Rarity Normal Magic Rare", "Rarity Normal Magic Rare Unique"),
        ("BaseType ==", 'BaseType == "Exalted Orb"'),
        ("BaseType ==", "BaseType"),
    ]:
        malformed.append(text[:firsthide] + text[firsthide:].replace(k, v, 1))
    for bad in malformed:
        require(text != bad, "no-op mutation")
        reject(lambda: check_blocks(parse(bad)))
    for q, visible in [(25.99, False), (26, True), (26.01, True)]:
        for key in ["81", "q79", "s82"]:
            r = dict(n=90, lo=q, age=1, ex=q, week=1, hrs=1)
            require((price_kind(r, key) != "hide") == visible, "threshold")
    for fn in [
        lambda: parse_way({"league": "other"}, ts),
        lambda: parse_mrw("League: Other"),
        lambda: parse_scout(["Other"], ts),
    ]:
        reject(fn)
    for key, change in [
        ("league", "wrong"),
        ("latest", ts + 1),
        ("latest", ts - 86401),
        ("prices", {}),
        ("uniques", {}),
        ("normal", {}),
        ("exceptional", {}),
        ("asOf", "1998-01-01"),
    ]:
        reject(lambda: check_snapshot(dict(m, **{key: change})))
    cases = {}
    candidates = unique_groups(m)["shard"]
    if candidates:
        b = candidates[0]
        for k, value in [
            ("multi", None),
            ("scout", None),
            ("price", None),
            ("unknown", None),
            (2, 0),
            (3, 10),
            (4, 0.1),
            (5, ts - 86401),
            (6, True),
            (7, False),
        ]:
            v = deepcopy(m)
            z = v["uniques"][b]
            if k == "multi":
                z.append(["new", "", 0.0001, 3000, 1, ts, False, True])
            elif k == "scout":
                v["scout"][b] = []
            elif k == "price":
                z[0][2] = 1
            elif k == "unknown":
                z.clear()
            else:
                z[0][k] = value
            require(b not in unique_groups(v)["shard"], "unsafe shard classification")
        cases["low_unique_degradation"] = 10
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
        changed["prices"] = dict(reversed(list(changed["prices"].items())))
        changed["latest"] = due - 60
        for name, level, x in [
            ("Greatsword", "80", 25.99),
            ("Greatsword", "81", 26),
            ("Warmonger Bow", "81", 26.01),
            ("Gold Amulet", "82", 25.99),
        ]:
            changed["normal"][name][level].update(ex=x, p10=x * 0.75, lo=x * 0.95, hi=x * 1.05)
        changed["normal"]["Gold Ring"].pop("81", None)
        changed["prices"].pop("Exalted Orb", None)
        changed["exceptional"]["Ancestral Tiara"]["s79"]["ex"] = 26
        changed["exceptional"]["Ancestral Tiara"]["q79"]["ex"] = 25.99

        def broken():
            raise RuntimeError("offline")

        for fn in [
            broken,
            lambda: dict(changed, league="wrong"),
            lambda: dict(changed, prices={}),
            lambda: m,
        ]:
            reject(lambda: run(root, fetch=fn, now=due))
            require(
                read_set(root) == initial and not (root / "previous").exists(),
                "source failure wrote a file",
            )
        local = root / TARGET
        local.write_bytes(initial[TARGET] + b"# player change\n")
        reject(lambda: run(root, fetch=nofetch, now=due))
        require(local.read_bytes().endswith(b"# player change\n"), "overwrote manual change")
        local.write_bytes(initial[TARGET])
        result = run(root, fetch=lambda: changed, now=due)
        require(
            result["status"] == "updated" and read_set(root / "previous") == initial,
            "four-hour refresh",
        )
        now = read_set(root)
        require(validate_set(now) == changed, "incorrect refreshed market")
        stats = json.loads(now["Last-update.json"])["validation"]
        from verify import verify

        checks = verify(now[TARGET].decode("utf8"), changed)
        require(checks == stats, "verification differs from receipt")
        same = update.render(validate_set(now), now[TARGET].decode("utf8"), checks).encode("utf8")
        require(same == now["Guide.html"], "unstable handbook source order")
        fast = indexed(parse(now[TARGET].decode()))
        for c, b, level, ns, q, expect in [
            ("Two Hand Swords", "Greatsword", 80, 0, 0, False),
            ("Two Hand Swords", "Greatsword", 81, 0, 0, True),
            ("Bows", "Warmonger Bow", 81, 0, 0, True),
            ("Amulets", "Gold Amulet", 82, 0, 0, False),
            ("Rings", "Gold Ring", 81, 0, 0, True),
            ("Helmets", "Ancestral Tiara", 81, 2, 0, True),
            ("Helmets", "Ancestral Tiara", 81, 0, 21, False),
            ("Helmets", "Ancestral Tiara", 81, 2, 21, True),
            ("Stackable Currency", "Exalted Orb", 1, 0, 0, True),
            ("Stackable Currency", "New", 80, 0, 0, True),
        ]:
            require(
                fast(item(c, b, ItemLevel=level, Sockets=ns, Quality=q)).show == expect,
                "round-trip " + b,
            )
        require(run(root, fetch=nofetch, now=due)["remainingSeconds"] == INTERVAL, "not idempotent")
        original = update.atomic

        def injected(path, data):
            if path == root / TARGET:
                raise OSError("injected write failure")
            original(path, data)

        with patch.object(update, "atomic", injected):
            reject(lambda: replace_set(root, initial, now))
        require(read_set(root) == now, "torn update")
        run(root, mode="rollback", fetch=nofetch, now=due)
        after = read_set(root)
        for k in [TARGET, "Guide.html", "Thresholds-26E.csv", "market.json"]:
            require(after[k] == initial[k], "rollback mismatch " + k)
        validate_set(after)
        cases.update(
            rejected_filters=len(malformed),
            source_failures=11,
            boundary_values=9,
            replay_examples=10,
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


def run_tests(folder):
    return dict(audit(folder), journal=audit_log(folder))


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
