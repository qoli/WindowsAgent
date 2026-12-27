"""Scanner transfer and recovery tests. All paths and items are synthetic."""

from pathlib import Path
from tempfile import TemporaryDirectory
from io import BytesIO
from types import SimpleNamespace
from unittest.mock import patch
import json
import re
import unittest

from history import Journals, recent, recent_quotes, records
from ledger import clipboard_key, micros
from market_bridge import Channel as BridgeChannel
from portfolio import inspect, totals

TIME = "2026-11-10T18:25:10.123456789+08:00"
RAW = "物品種類: 通貨\r\n稀有度: 通貨\r\n混沌石\r\n--------\r\n堆疊數量: 2/20\r\n"


def item(n, scan=False):
    row = dict(
        id=f"{n:032x}", copiedAt=TIME, source="clipboard", league="Test", raw=RAW
    )
    if scan:
        row.update(
            invocationId="act_" + "a" * 32, source="poe2/snapshot", outcome="copy_only"
        )
    return row


class Channel:
    """Exercise the same listing, get, and post-commit ACK interface as SFTP."""

    root = "/fixture"

    def __init__(self, scratch):
        self.scratch = scratch
        self.files = {}
        self.drop_ack = False

    def put(self, row, directory="scan-pending"):
        key = f"{self.root}/{directory}/20261110T102510.123456789Z-{row['id']}.json"
        self.files[key] = json.dumps(row, ensure_ascii=False).encode()
        return key

    def send(self, cmd):
        path = re.search('"([^"]+)"', cmd)[1]
        if cmd.startswith("-@ls"):
            return "\n".join(
                f"-rw------- 1 1 1 {len(body)} Jan 1 2026 {key}"
                for key, body in self.files.items()
                if key.startswith(path)
            )
        if cmd.startswith("-@get"):
            (self.scratch / "event").write_bytes(self.files[path])
        elif cmd.startswith("@rm"):
            if self.drop_ack:
                raise OSError("disconnected before ACK")
            del self.files[path]
        else:
            raise AssertionError("unexpected operation")
        return ""


class SnapshotCopies(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.c = Channel(self.root)
        self.j = Journals(self.root, "Test")
        self.addCleanup(lambda: self.j.store.close())

    def reopen(self):
        self.j.store.close()
        self.j = Journals(self.root, "Test")

    def count(self, name):
        return self.j.store.db.execute(f"SELECT count(*) FROM {name}").fetchone()[0]

    def test_full_queue_listing_does_not_disconnect_the_bridge(self):
        channel = object.__new__(BridgeChannel)
        channel.root = "/C:/" + "x" * 165 + "/PoE2Price"
        channel.master = 1
        channel.child = SimpleNamespace(stdin=BytesIO())
        line = f"-rw------- 1 0 0 256 Jan 1 2026 {channel.root}/scan-pending/"
        listing = "".join(
            f"{line}20261110T102510.123456789Z-{i:032x}.json\n" for i in range(1024)
        )
        self.assertGreater(len(listing), 256 * 1024)

        def deliver(path):
            channel.buf = b""
            wire = BytesIO((listing + "Remote working directory: /\n").encode())
            with (
                patch("market_bridge.select.select", return_value=([1], [], [])),
                patch(
                    "market_bridge.os.read",
                    side_effect=lambda _, length: wire.read(length),
                ),
            ):
                return channel.send(f'-@ls -ln "{channel.root}/{path}"')

        self.assertEqual(len(deliver("scan-pending/").splitlines()), 1024)
        with self.assertRaises(TimeoutError):
            deliver("query.json")

    def test_scan_only_never_becomes_a_lookup(self):
        for i in range(1, 1025):
            row = item(i, True)
            self.j.append_scan(row, row["id"])
        self.reopen()
        self.assertEqual(self.count("scan_copies"), 1024)
        self.assertEqual(recent(self.root, 5), [])
        self.assertEqual(recent_quotes(self.root, 5, True), [])
        self.assertEqual(inspect(self.j.store.db, "Test"), [])
        self.assertEqual(totals(self.j.store.db, "Test"), [])
        for view in (
            "records",
            "copies",
            "snapshots",
            "modifiers",
            "price_queries",
            "responses",
            "offers",
            "price_cache",
            "latest_items",
            "stash_slots",
        ):
            self.assertEqual(self.count(view), 0, view)
        for name in ("items.jsonl", "quotes.jsonl"):
            self.assertEqual(list(records(self.root / name)), [])
        self.assertFalse(
            self.j.store.cached(
                "Test", "clipboard", clipboard_key(RAW), micros(TIME), ""
            )["hit"]
        )
        manual = item(1025)
        self.j.append(manual, manual["id"])
        self.assertEqual(recent(self.root, 5)[0]["id"], manual["id"])
        self.assertEqual(self.count("snapshots"), 1)

    def test_mixed_backlog_and_reconnect(self):
        for n in range(1, 15):
            self.c.put(item(n, True))
        manual = item(100)
        self.c.put(manual, "pending")
        self.assertEqual(self.j.drain(self.c), 1)
        self.assertEqual(self.count("scan_copies"), 0)
        self.assertEqual(self.j.drain(self.c, scans=False), 0)
        self.c.drop_ack = True
        with self.assertRaises(OSError):
            self.j.drain(self.c)
        self.assertEqual(self.count("scan_copies"), 1)
        self.reopen()
        self.c.drop_ack = False
        while self.c.files:
            self.assertGreater(self.j.drain(self.c), 0)
        self.assertEqual(self.count("scan_copies"), 14)
        self.assertEqual(self.count("records"), 1)
        self.assertEqual(list(records(self.root / "items.jsonl")), [manual])
        got = self.j.store.db.execute(
            "SELECT invocation_id,source,outcome,raw_text,copied_at,item_key FROM scan_copies LIMIT 1"
        ).fetchone()
        self.assertEqual(
            tuple(got),
            (
                "act_" + "a" * 32,
                "poe2/snapshot",
                "copy_only",
                RAW,
                TIME,
                clipboard_key(RAW),
            ),
        )
        self.assertEqual([r["id"] for r in recent(self.root, 5, True)], [manual["id"]])

    def test_mismatched_envelopes_and_id_collisions(self):
        valid = item(1, True)
        self.j.append_scan(valid, valid["id"])
        self.j.append_scan(valid, valid["id"])
        for change in (
            dict(outcome="priced"),
            dict(league="Other"),
            dict(raw="unrelated clipboard"),
            dict(source="clipboard"),
            dict(source="poe2/snapshot-copy"),
            dict(id="x" * 32),
            dict(invocationId="act_../bad"),
            dict(copiedAt="stale"),
            dict(event="query"),
            dict(raw=RAW.replace("2/20", "3/20")),
        ):
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.j.append_scan(dict(valid, **change), valid["id"])
        with self.assertRaises(ValueError):
            self.j.append(valid, valid["id"])
        with self.assertRaises(ValueError):
            self.j.append_scan(item(2), item(2)["id"])
        self.assertEqual(self.count("records"), 0)
        self.assertEqual(self.count("scan_copies"), 1)

    def test_v2_upgrade_preserves_manual_checks(self):
        manual = item(50)
        self.j.append(manual, manual["id"])
        db = self.j.store.db
        # Recreate the previous schema in the temporary fixture.
        db.executescript("DROP TABLE scan_copies; PRAGMA user_version=2;")
        self.reopen()
        self.assertEqual(
            self.j.store.db.execute("PRAGMA user_version").fetchone()[0], 4
        )
        self.assertEqual(self.count("scan_copies"), 0)
        self.assertEqual(self.count("records"), 1)
        self.assertEqual(recent(self.root, 1)[0]["raw"], RAW)
        self.assertEqual(
            self.j.store.db.execute("PRAGMA integrity_check").fetchone()[0], "ok"
        )
        self.assertEqual(
            self.j.store.db.execute("PRAGMA foreign_key_check").fetchall(), []
        )
