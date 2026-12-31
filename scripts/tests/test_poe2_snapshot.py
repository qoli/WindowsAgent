"""Synthetic images and a deterministic action event stream, with no PC access."""

import hashlib
import io
import json
import os
import sys
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import Mock, patch

from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Skills/poe2-snapshot/scripts"),
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / "Rules/PathOfExileSteam.exe/Skills/poe2-player-profile/scripts"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_snapshot as snapshot  # noqa: E402


def stamp(seconds):
    return f"2026-01-01T00:00:{seconds:02d}Z"


class Waystones(unittest.TestCase):
    def test_selected_maps(self):
        import poe2_waystones as stones

        maps = [dict(tier=t, page=1, row=r, column=1, fingerprint=fp * 64)
                for t, r, fp in [(15, 3, "a"), (15, 4, "a"), (14, 1, "b")]]
        tab = dict(index=8, layout="WAYSTONES",
                   items=[dict(m, group=m["tier"], itemClass="換界石") for m in maps])
        data = dict(tabCount=18, tabs=[tab])
        self.assertEqual(stones.plan(data, maps), dict(tab=8, tabCount=18, maps=maps,
                                                     confirmation="WITHDRAW_WAYSTONES"))
        for bad in ([], maps * 2, [dict(maps[0], row=True)], [dict(maps[0], fingerprint="b"*64)]):
            with self.assertRaises(stones.StateError):
                stones.plan(data, bad)
        with self.assertRaises(stones.StateError):
            stones.plan(dict(data, stashKind="GUILD"), maps)


class Snapshot(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.folder = Path(work.name)
        self.frame = {
            "source": "resident-wgc",
            "processId": 7,
            "openedAt": stamp(1),
            "crop": {"left": 0, "top": 0, "width": 888, "height": 1148},
        }
        slots = [
            {"name": str(i), "x": 62 + 81 * (i % 9), "y": 70 + 90 * (i // 9)}
            for i in range(33)
        ]
        slots += [{"name": str(33 + i), "x": 287 + 90 * i, "y": 601} for i in range(4)]
        self.stash = {
            "schemaVersion": 1,
            "source": "resident-wgc",
            "processId": 7,
            "verifiedAt": stamp(12),
            "result": "COMPLETE",
            "tabCount": 2,
            "tabs": [
                {
                    "index": 1,
                    "layout": "QUAD",
                    "result": "COMPLETE",
                    "items": [{"name": "Example"}],
                },
                {"index": 2, "layout": "CURRENCY", "result": "IMAGE"},
            ],
            "currencyTab": 2,
            "currencyImage": {
                "schemaVersion": 1,
                "source": "resident-wgc",
                "processId": 7,
                "hud": "KEYBOARD",
                "capturedAt": stamp(11),
                "slots": slots,
                "crop": {"left": 22, "top": 169, "width": 840, "height": 648},
            },
        }
        self.ref = "act_test"
        self.count = 0
        self.inputs = {"modifier": "CTRL"}
        self.bad = None

    def capture(self, folder):
        self.count += 1
        panel = self.count == 1
        pic = Image.new("RGB", (2560, 1440), "red")
        if panel and self.bad != "title":
            pic.paste((255, 224, 125), (396, 76, 492, 78))
            for y in [90, 102]:
                pic.paste("black", (418, y, 439, y + 1))
        if not panel and self.bad != "currency-art":
            for x in (62, 143, 224, 512):
                pic.paste((30, 40, 120), (22+x-12, 236, 22+x, 240))
                pic.paste((30, 80, 120), (22+x, 236, 22+x+12, 240))
        path = Path(folder) / "capture.png"
        pic.save(path)
        at = 3 if panel else 13
        if self.bad == "late" and panel:
            at = 8
        if self.bad == "stale" and not panel:
            at = 9
        return {
            "id": f"cap_{self.count}",
            "foreground": {
                "executable_name": snapshot.RULE,
                "process_id": 8 if self.bad == "pid" else 7,
            },
            "rule": {
                "status": "matched",
                "id": snapshot.RULE,
                "generation": "a" * 64,
                "schemaVersion": 7,
            },
            "profile": "native-png",
            "include_cursor": False,
            "width": 2560,
            "height": 1440,
            "created_at": stamp(at),
            "image_path": str(path),
            "sha256": "bad"
            if self.bad == "digest"
            else hashlib.sha256(path.read_bytes()).hexdigest(),
        }

    def run_action(self, inputs, on_character):
        self.assertEqual(inputs, self.inputs)
        if self.bad != "missing":
            on_character(self.frame, self.ref)
        if self.bad == "duplicate":
            on_character(self.frame, self.ref)
        return {
            "invocationId": self.ref,
            "ruleVersion": {"generation": "a" * 64},
            "output": {
                "characterImage": {**self.frame, "verifiedAt": stamp(5)},
                "stash": self.stash,
            },
        }

    def run_snapshot(self):
        with patch.object(tempfile, "tempdir", str(self.folder)):
            return snapshot.clipboard_snapshot(
                self.inputs, run=self.run_action, capture=self.capture
            )

    def checkpoint_scan(self, args, fault=None, version=None):
        original = snapshot.clipboard_snapshot
        self.count = 0
        frame = self.fresh_capture()
        self.count = 0
        version = version or {"generation": "a" * 64}
        frame["rule"]["generation"] = version["generation"]

        def capture(folder):
            meta = self.capture(folder)
            meta["rule"]["generation"] = version["generation"]
            path = Path(meta["image_path"])
            image = Image.open(path).convert("RGB")
            image.paste("gold", (330, 145, 370 if fault != "character" else 390, 155))
            if self.count == 2 or (
                fault in ("order", "blink", "late-index", "pid-index")
                and self.count in (3, 4)
            ):
                meta["created_at"] = stamp(7).replace("Z", f".{self.count}Z")
                if self.count == 3 and fault == "late-index":
                    meta["created_at"] = stamp(9)
                if self.count == 3 and fault == "pid-index":
                    meta["foreground"]["process_id"] += 1
                swapped = fault == "order" or (
                    fault in ("blink", "late-index", "pid-index") and self.count == 2
                )
                for i in range(2):
                    x, y = 945 + 30 * (i ^ int(swapped)), 140 + i * 31
                    image.paste("white", (x, y, x + 16, y + 6))
            image.save(path)
            meta["sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
            return meta

        def invoke(action, inputs, *, reviewed_rule, on_event, on_accepted):
            plan = inputs["checkpoint"]
            pages = plan.get("pages", [1, 2])
            self.plan = plan
            on_accepted(self.ref, 0, version)

            def emit(kind, **p):
                on_event(
                    dict(
                        type="action.poe2." + kind,
                        payload=p,
                        eventId="id",
                        sequence=123,
                    ),
                    self.ref,
                )

            emit("character-frame", **self.frame)
            emit(
                "snapshot-index", count=2, selected=1, at=stamp(6), characterAt=stamp(5)
            )
            emit("snapshot-index-end", at=stamp(6 if fault == "stale" else 8))
            for i in pages:
                emit("snapshot", phase="SCAN", index=i)
                if i == 2 and fault == "interrupt":
                    raise KeyboardInterrupt
                tab = dict(
                    self.stash["tabs"][i - 1],
                    items=[] if i == 1 else None,
                    capturedAt=stamp(9),
                    verifiedAt=stamp(10),
                )
                if fault == "partial":
                    tab.update(result="PARTIAL", unresolved=[])

                def chunk(part, field, data):
                    emit("snapshot-page", index=i, part=part, field=field, data=data)

                chunk(0, "header", tab)
                if i == 1:
                    chunk(2 if fault == "missing" else 1, "items", [{"name": "A"}] * 8)
                    chunk(1 if fault == "duplicate" else 2, "items", [{"name": "A"}])
                    if fault == "unsealed":
                        break
                    if fault == "partial":
                        chunk(3, "unresolved", [{"reason": "UNKNOWN"}])
                        chunk(4, "commit", dict(items=9, unresolved=1))
                    else:
                        chunk(3, "commit", dict(items=8 if fault == "short" else 9))
                else:
                    chunk(1, "commit", {})
            result = dict(self.stash, delivered=pages, result="DELIVERED")
            result.pop("tabs")
            return dict(
                invocationId=self.ref,
                ruleVersion=version,
                output=dict(
                    characterImage=dict(self.frame, verifiedAt=stamp(5)),
                    checkpoint=result,
                ),
            )

        with (
            patch.object(snapshot, "capture_native", capture),
            patch.object(
                snapshot,
                "clipboard_snapshot",
                wraps=lambda inputs, checkpoint: original(
                    inputs, checkpoint=checkpoint, capture=capture
                ),
            ),
            patch.object(snapshot, "check_catalog"),
            patch.object(snapshot, "copy_modifier", return_value="CTRL"),
            patch.object(snapshot.stream, "invoke", side_effect=invoke),
            patch.object(tempfile, "tempdir", str(self.folder)),
        ):
            return snapshot.cli(["--clipboard", *args], io.BytesIO(json.dumps(frame).encode()))

    def checkpoint_setup(self):
        env = patch.dict(os.environ, XDG_STATE_HOME=str(self.folder))
        env.start()
        self.addCleanup(env.stop)

    def test_checkpoint_resume_refresh(self):
        self.checkpoint_setup()
        first = self.checkpoint_scan(["--pages", "1"], "partial")["checkpoint"]
        key = first["id"]
        status = snapshot.cli(["--status", key], None)["checkpoint"]
        self.assertEqual(first["state"], "PENDING")
        self.assertEqual(status["states"], {"1": "PARTIAL", "2": "PENDING"})
        self.assertEqual(len(status["pages"]["1"]["items"]), 9)
        second = self.checkpoint_scan(["--resume", key])
        self.assertEqual(self.plan, dict(pages=[2], tabCount=2))
        self.assertEqual(second["stash"]["result"], "PARTIAL")
        self.assertEqual(second["stash"]["pageProvenance"]["1"]["checkpoint"], key)
        third = self.checkpoint_scan(
            ["--refresh", second["checkpoint"]["id"], "--pages", "1"]
        )
        self.assertEqual(self.plan, dict(pages=[1], tabCount=2, currencyTab=2))
        self.assertEqual(third["stash"]["result"], "COMPLETE")
        self.assertEqual(snapshot.checkpoints.load(key), status)

    def test_checkpoint_termination(self):
        self.checkpoint_setup()
        with self.assertRaises(KeyboardInterrupt):
            self.checkpoint_scan([], "interrupt")
        key = next(self.folder.rglob("snapshot_checkpoints/*.json")).stem
        record = snapshot.checkpoints.load(key)
        self.assertEqual(record["state"], "FAILED")
        self.assertEqual(record["states"], {"1": "COMPLETE", "2": "FAILED"})
        self.assertEqual(
            self.checkpoint_scan(["--resume", key])["stash"]["result"], "COMPLETE"
        )
        self.assertEqual(self.plan["pages"], [2])

    def test_checkpoint_bad_chunks_and_scope(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        for fault in ["missing", "duplicate", "unsealed", "short", "stale"]:
            with self.subTest(fault=fault), self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(["--pages", "1"], fault)
        for path in self.folder.rglob("snapshot_checkpoints/*.json"):
            self.assertFalse(cp.load(path.stem)["pages"])
        key = self.checkpoint_scan(["--pages", "1"])["checkpoint"]["id"]
        for fault in ["character", "order"]:
            with self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(["--resume", key], fault)
        with self.assertRaises(snapshot.StateError):
            cp.Checkpoint(None, parent=key).prepare(
                7, dict(generation="b" * 64), None, 128
            )
        for value in ("0", "25", "1,1", "-1", "1,", "1.0"):
            with self.assertRaises(snapshot.StateError):
                cp.parse_pages(value)
        path = cp.location(key)
        path.write_bytes(path.read_bytes().replace(b'"name":"A"', b'"name":"B"'))
        with self.assertRaises(snapshot.StateError):
            cp.load(key)

    def test_checkpoint_reviewed_generation(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        old = dict(generation=cp.GEM_GRID_V13, packageSha256=cp.SNAPSHOT_V33)
        new = dict(generation=cp.GEM_GRID_V14, packageSha256=cp.SNAPSHOT_V33)
        key = self.checkpoint_scan(["--pages", "1"], version=old)["checkpoint"]["id"]
        args = ["--resume", key]
        for bad in [dict(new, packageSha256="e" * 64), dict(new, generation="d" * 64)]:
            with self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(args, version=bad)
        for fault in ["character", "order"]:
            with self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(args, fault, version=new)
        result = self.checkpoint_scan(args, version=new)
        self.assertEqual(self.plan["pages"], [2])
        proof = result["stash"]["pageProvenance"]
        self.assertEqual(proof["1"], cp.load(key)["provenance"]["1"])
        self.assertEqual(proof["2"]["generation"], new["generation"])
        with self.assertRaises(snapshot.StateError):
            cp.verify_parent(cp.load(result["checkpoint"]["id"]), old["generation"])
        seek = dict(generation=cp.GEM_SEEK, packageSha256=cp.SNAPSHOT_V34)
        direct = self.checkpoint_scan(args, version=seek)
        self.assertEqual(direct["stash"]["pageProvenance"]["1"], proof["1"])
        self.assertEqual(self.plan["pages"], [2])
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
            self.checkpoint_scan(
                args, version=dict(seek, packageSha256=cp.SNAPSHOT_V33)
            )
        cp.verify_parent(cp.load(result["checkpoint"]["id"]), cp.GEM_SEEK)
        with self.assertRaises(snapshot.StateError):
            cp.verify_parent(cp.load(direct["checkpoint"]["id"]), cp.GEM_GRID_V14)
        measured = dict(generation=cp.GEM_MEASURED, packageSha256=cp.SNAPSHOT_V35)
        latest = self.checkpoint_scan(args, version=measured)
        self.assertEqual(latest["stash"]["pageProvenance"]["1"], proof["1"])
        self.assertEqual(self.plan["pages"], [2])
        cp.verify_parent(cp.load(direct["checkpoint"]["id"]), cp.GEM_MEASURED)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
            self.checkpoint_scan(
                args, version=dict(measured, packageSha256=cp.SNAPSHOT_V34)
            )
        restored = dict(generation=cp.GEM_RETURN, packageSha256=cp.SNAPSHOT_V36)
        persisted = self.checkpoint_scan(args, version=restored)
        self.assertEqual(persisted["stash"]["pageProvenance"]["1"], proof["1"])
        self.assertEqual(self.plan["pages"], [2])
        for field in ("generation", "sha256"):
            record = cp.load(key)
            record["provenance"]["1"][field] = "0" * 64
            with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_SEAL"):
                cp.verify_parent(record, new["generation"])

    def test_checkpoint_v36_rail(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        source = dict(generation=cp.GEM_RETURN, packageSha256=cp.SNAPSHOT_V36)
        target = dict(generation=cp.GEM_RAIL, packageSha256=cp.SNAPSHOT_V36)
        first = self.checkpoint_scan(["--pages", "1"], version=source)["checkpoint"]
        args = ["--resume", first["id"]]
        for fault in ("character", "order"):
            with self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(args, fault, version=target)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
            self.checkpoint_scan(args, version=dict(target, packageSha256="0"*64))
        result = self.checkpoint_scan(args, version=target)
        self.assertEqual(self.plan["pages"], [2])
        pages = result["stash"]["pageProvenance"]
        self.assertEqual(pages["1"], first["provenance"]["1"])
        self.assertEqual(pages["2"]["generation"], cp.GEM_RAIL)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_VERSION_OR_SCOPE"):
            cp.verify_parent(cp.load(result["checkpoint"]["id"]), cp.GEM_RETURN)

    def test_checkpoint_v36_dividers(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        source = dict(generation=cp.GEM_RAIL, packageSha256=cp.SNAPSHOT_V36)
        target = dict(generation=cp.GEM_DIVIDERS, packageSha256=cp.SNAPSHOT_V36)
        first = self.checkpoint_scan(["--pages", "1"], version=source)["checkpoint"]
        args = ["--resume", first["id"]]
        for fault in ("character", "order"):
            with self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(args, fault, version=target)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
            self.checkpoint_scan(args, version=dict(target, packageSha256="0"*64))
        result = self.checkpoint_scan(args, version=target)
        self.assertEqual(self.plan["pages"], [2])
        pages = result["stash"]["pageProvenance"]
        self.assertEqual(pages["1"], first["provenance"]["1"])
        self.assertEqual(pages["2"]["generation"], cp.GEM_DIVIDERS)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_VERSION_OR_SCOPE"):
            cp.verify_parent(cp.load(result["checkpoint"]["id"]), cp.GEM_RAIL)

    def test_checkpoint_v36_shoulder(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        target = dict(generation=cp.GEM_SHOULDER, packageSha256=cp.SNAPSHOT_V36)
        for generation in (cp.GEM_RAIL, cp.GEM_DIVIDERS):
            source = dict(target, generation=generation)
            first = self.checkpoint_scan([], version=source)["checkpoint"]
            args = ["--refresh", first["id"], "--pages", "2"]
            with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
                self.checkpoint_scan(args, version=dict(target, packageSha256="0"*64))
            for fault in ("character", "order"):
                with self.assertRaises(snapshot.StateError):
                    self.checkpoint_scan(args, fault, version=target)
            result = self.checkpoint_scan(args, version=target)
            self.assertEqual(self.plan["pages"], [2])
            pages = result["stash"]["pageProvenance"]
            self.assertEqual(pages["1"], first["provenance"]["1"])
            self.assertEqual(pages["2"]["generation"], cp.GEM_SHOULDER)
            with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_VERSION_OR_SCOPE"):
                cp.verify_parent(cp.load(result["checkpoint"]["id"]), generation)
            with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
                cp.verify_parent(dict(first, ruleVersion=dict(source, packageSha256="0"*64)), cp.GEM_SHOULDER)

    def test_checkpoint_gem_bevel_resume(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        source = dict(generation=cp.GEM_SHOULDER, packageSha256=cp.SNAPSHOT_V36)
        target = dict(source, generation=cp.GEM_BEVEL)
        first = self.checkpoint_scan(["--pages", "1"], version=source)["checkpoint"]
        args = ["--resume", first["id"]]
        for fault in ("character", "order"):
            with self.assertRaises(snapshot.StateError):
                self.checkpoint_scan(args, fault, version=target)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_PACKAGE"):
            self.checkpoint_scan(args, version=dict(target, packageSha256="0"*64))
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_VERSION_OR_SCOPE"):
            cp.verify_parent(dict(first, generation=cp.GEM_RAIL, ruleVersion=dict(source, generation=cp.GEM_RAIL)), cp.GEM_BEVEL)
        result = self.checkpoint_scan(args, version=target)
        pages = result["stash"]["pageProvenance"]
        self.assertEqual(pages["1"], first["provenance"]["1"])
        self.assertEqual(pages["2"]["generation"], cp.GEM_BEVEL)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_VERSION_OR_SCOPE"):
            cp.verify_parent(cp.load(result["checkpoint"]["id"]), cp.GEM_SHOULDER)

    def test_checkpoint_gem_return(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints

        def bottom():
            scan = cp.Checkpoint(None)
            scan.started = True
            scan.expected = {1}
            scan.record.update(
                identity={},
                count=1,
                active=1,
                generation=cp.GEM_RETURN,
                invocationId=self.ref,
                indexAt=stamp(1),
                state="RUNNING",
            )
            header = dict(
                index=1,
                layout="GEMS_VISIBLE",
                result="COMPLETE",
                capturedAt=stamp(2),
                verifiedAt=stamp(3),
                items=[],
                returnPending=True,
                reportedCount=1,
            )
            for n, (field, data) in enumerate(
                [
                    ("header", header),
                    ("items", [dict(row=1, column=1)]),
                    ("commit", dict(items=1)),
                ]
            ):
                scan.event(
                    dict(
                        type="action.poe2.snapshot-page",
                        sequence=n + 1,
                        eventId=str(n),
                        payload=dict(index=1, part=n, field=field, data=data),
                    ),
                    self.ref,
                )
            return scan

        scan = bottom()
        scan.finish()
        key = scan.record["id"]
        saved = cp.load(key)
        self.assertEqual(saved["state"], "FAILED")
        self.assertEqual(saved["provenance"]["1"]["returnStatus"], "UNVERIFIED")
        self.assertEqual(cp.Checkpoint(None, parent=key).request, [])
        cp.verify_parent(saved, cp.GEM_RETURN)
        for reason in ("RETURN_CONTENT", "RETURN_COUNT"):
            scan = bottom()
            scan.event(
                dict(
                    type="action.poe2.snapshot",
                    payload=dict(phase="GEM_VIEW", reason=reason, index=1),
                ),
                self.ref,
            )
            scan.finish()
            self.assertEqual(scan.record["pages"], {})
            self.assertEqual(len(scan.record["conflicts"]["1"]["page"]["items"]), 1)
        scan = bottom()
        data = dict(
            verifiedAt=stamp(6),
            gemOverflow=dict(
                bottomVerifiedAt=stamp(3), restoredAt=stamp(4), recountedAt=stamp(5)
            ),
        )
        e = dict(
            type="action.poe2.snapshot-page",
            sequence=8,
            eventId="end",
            payload=dict(index=1, part=0, field="restored", data=data),
        )
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_RETURN_ORDER"):
            scan.event(dict(e, sequence=2), self.ref)
        scan.event(e, self.ref)
        self.assertEqual(scan.record["provenance"]["1"]["returnStatus"], "VERIFIED")
        cp.verify_parent(cp.load(scan.record["id"]), cp.GEM_RETURN)
        with self.assertRaisesRegex(snapshot.StateError, "CHECKPOINT_RETURN_ORDER"):
            scan.event(e, self.ref)

    def test_checkpoint_window(self):
        self.checkpoint_setup()
        cp = snapshot.checkpoints
        key = self.checkpoint_scan(["--pages", "1"])["checkpoint"]["id"]
        args = ["--refresh", key, "--pages", "1"]
        before = cp.load(key)
        with patch.object(cp.time, "sleep"):
            result = self.checkpoint_scan(args, "blink")["checkpoint"]
            first, second = result["indexAttempts"]
            self.assertEqual([g["index"] for g in first["gaps"]], [1, 2])
            self.assertEqual(second["gaps"], [])
            for fault, code in (
                ("late-index", "CHECKPOINT_INDEX_WINDOW"),
                ("pid-index", "CHECKPOINT_SOURCE"),
                ("order", "CHECKPOINT_TABS"),
            ):
                with self.assertRaisesRegex(snapshot.StateError, code):
                    self.checkpoint_scan(args, fault)
            self.assertEqual(self.count, 4)
            self.assertEqual(before, cp.load(key))

    def test_checkpoint_contrast(self):
        cp = snapshot.checkpoints

        def identity(color, ink, offset):
            pic = Image.new("RGB", (2560, 1440), color)
            pic.paste(ink, (950 + offset, 135, 980 + offset, 146))
            return dict(rail=cp.rail(pic, 1))

        first = identity((255, 0, 220), (231, 206, 205), 0)
        self.assertTrue(cp.matches(first, identity((231, 3, 176), (224, 207, 200), 0)))
        self.assertFalse(cp.matches(first, identity((231, 3, 176), (224, 207, 200), 4)))

        for pos, valid in ((27, True), (100, False)):
            other = identity((255, 0, 220), (231, 206, 205), 0)
            row = other["rail"][0]
            data = bytearray.fromhex(row["contrast"])
            for y in range(7, 11):
                data[y * 141 + pos] = 0 if valid else 235
            row["contrast"] = data.hex()
            self.assertEqual(cp.matches(first, other), valid)

    def test_checkpoint_translucent_labels(self):
        cp = snapshot.checkpoints

        def label(count, strength, offset=0, tint=0):
            data = bytearray([22] * 3102)
            data[:1700] = bytes([135]) * 1700
            for i in range(count):
                data[2000 + 13 * i + offset] = strength
            return dict(
                rail=[dict(background=[82 + tint, 40, 158], contrast=data.hex())]
            )

        base = label(0, 0)
        for count, tint in ((3, 1), (8, 3)):
            self.assertTrue(cp.matches(base, label(count, 72, tint=tint)))
        self.assertFalse(cp.matches(base, label(9, 72)))
        first, second = label(3, 160), label(8, 160, offset=4)
        self.assertFalse(cp.matches(base, first))
        self.assertTrue(cp.rail_gaps(base, first, first))
        self.assertFalse(cp.rail_gaps(base, second, first))
        self.assertTrue(cp.rail_gaps(base, second, label(8, 160, offset=4)))
        self.assertTrue(cp.rail_gaps(base, second, label(9, 160)))

    def guild_fixture(self):
        self.stash.update(
            stashKind="GUILD",
            label=None,
            currencyImage=None,
            currencyTab=None,
        )
        self.stash["tabs"][0]["items"][0].update(
            sections=[["sample"], ["+5 life"]],
            fingerprint="a" * 64,
        )
        self.stash["tabs"][1] = dict(index=2, layout="NORMAL", result="COMPLETE", items=[])
        self.inputs = self.capture(self.folder)
        return dict(invocationId=self.ref, ruleVersion=self.inputs["rule"],
                    output={"stash": self.stash})

    def test_guild_archive(self):
        report = self.guild_fixture()
        with patch.dict(os.environ, XDG_STATE_HOME=str(self.folder)):
            for partial in (False, True):
                if partial:
                    self.stash.update(result="PARTIAL")
                    self.stash["tabs"][1].update(layout="UNSUPPORTED", result="UNSUPPORTED", items=None)
                runner = Mock(return_value=report)
                result = snapshot.guild_snapshot(self.inputs, run=runner)
                self.assertTrue(runner.call_args.kwargs["guild"])
                self.assertEqual(set(result), {"stash"})
                path = Path(result["stash"]["json_path"])
                self.assertEqual(path.parent.name, "guild_stash_scans")
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                data = json.loads(path.read_text())
                self.assertEqual(data["stashKind"], "GUILD")
                self.assertEqual(data["itemCoverage"][0]["detailed"], 1)
                self.assertEqual(data["tabs"], self.stash["tabs"])
                self.assertEqual(data["result"], self.stash["result"])
            self.assertEqual(len(list(path.parent.glob("*.json"))), 2)
            self.assertFalse((path.parent.parent / "userProfile").exists())

    def test_guild_changed_page_is_a_gap(self):
        report = self.guild_fixture()
        self.stash.update(result="PARTIAL")
        self.stash["tabs"][1].update(
            result="PARTIAL", reason="OCCUPANCY_CHANGED", items=None,
        )
        with patch.dict(os.environ, XDG_STATE_HOME=str(self.folder)):
            result = snapshot.guild_snapshot(self.inputs, run=Mock(return_value=report))
            data = json.loads(Path(result["stash"]["json_path"]).read_text())
            self.assertEqual(data["tabs"][1]["reason"], "OCCUPANCY_CHANGED")
            self.assertIsNone(data["tabs"][1]["items"])
            self.assertEqual([row["index"] for row in data["itemCoverage"]], [1])

    def test_guild_rejects_false_complete_pages(self):
        report = self.guild_fixture()
        with patch.dict(os.environ, XDG_STATE_HOME=str(self.folder)):
            for layout in ("CURRENCY", "UNSUPPORTED", "QUAD"):
                self.stash["tabs"][1].update(layout=layout, items=None)
                with self.assertRaises(snapshot.StateError):
                    snapshot.guild_snapshot(self.inputs, run=Mock(return_value=report))
            self.assertFalse(list(self.folder.rglob("*.json")))

    def test_guild_rejects_wrong_source_and_gaps(self):
        report = self.guild_fixture()
        with patch.dict(os.environ, XDG_STATE_HOME=str(self.folder)):
            for changes in (dict(stashKind="PERSONAL"), dict(processId=8),
                            dict(currencyTab=1), dict(verifiedAt=stamp(1)),
                            dict(tabCount=3), dict(result="PARTIAL")):
                with self.subTest(changes=changes), patch.dict(self.stash, changes):
                    with self.assertRaises(snapshot.StateError):
                        snapshot.guild_snapshot(self.inputs, run=Mock(return_value=report))
            def unexpected(inputs, callback, *, guild):
                callback(self.frame, self.ref)
            with self.assertRaises(snapshot.StateError):
                snapshot.guild_snapshot(self.inputs, run=unexpected)
            self.assertFalse(list(self.folder.rglob("*.json")))

    def test_personal_rejects_guild(self):
        self.stash["stashKind"] = "GUILD"
        with self.assertRaises(snapshot.StateError):
            self.run_snapshot()

    def test_visible_character_survives_stash_failure(self):
        import poe2_visible as visible
        self.checkpoint_setup()
        frame = self.fresh_capture()

        def invoke(action, args, *, reviewed_rule, on_event, on_accepted):
            on_accepted(self.ref, 1, {"generation": ("b" if fault == "version" else "a")*64})
            opened = dict(self.frame, processId=8 if fault == "pid" else 7)
            on_event(dict(type="action.poe2.character-frame", payload=opened), self.ref)
            if fault != "unverified":
                on_event(dict(type="action.poe2.snapshot", payload=dict(phase="CHARACTER", reason="TITLE_VERIFIED")),
                         self.ref if fault != "ref" else "other")
            raise RuntimeError("PAGE_FIXED_PANEL")

        with (patch.object(snapshot, "capture_native", self.capture),
              patch.object(visible, "check_catalog"), patch.object(visible, "load_index", return_value=None),
              patch.object(snapshot.stream, "invoke", side_effect=invoke)):
            for fault in ("version", "pid", "ref", "unverified", "page"):
                self.count = 0
                with self.subTest(fault=fault):
                    if fault in ("page", "unverified"):
                        with self.assertRaisesRegex(RuntimeError, "PAGE_FIXED_PANEL"):
                            snapshot.snapshot(frame)
                    else:
                        with self.assertRaises(snapshot.StateError):
                            snapshot.snapshot(frame)
                    proofs = list(self.folder.rglob("character.json"))
                    self.assertEqual(len(proofs), int(fault == "page"))
                    self.assertFalse(list(self.folder.rglob("stash.json")))
            info = json.loads(proofs[0].read_text())
            self.assertEqual((info["invocationId"], info["processId"], info["status"]), (self.ref, 7, "TITLE_VERIFIED"))
            self.assertEqual(info["sha256"], hashlib.sha256(Path(info["image_path"]).read_bytes()).hexdigest())
            self.assertEqual(self.count, 1)

    def test_invalid_memory_requests_stop_before_catalog_or_capture(self):
        import poe2_visible as visible
        partial = {"created_at": stamp(1), "foreground": {"process_id": 7,
                   "executable_name": snapshot.RULE}, "rule": {}}
        with (patch.object(visible, "check_catalog", side_effect=AssertionError),
              patch.object(snapshot, "capture_bytes", side_effect=AssertionError),
              patch.object(snapshot.stream, "invoke", side_effect=AssertionError)):
            for args in ([], ["--visible", "stash"], ["--resume-visible", "stash-example"]):
                for data in ({}, None, [], partial, dict(partial, foreground=None)):
                    with self.subTest(args=args, data=data):
                        with self.assertRaises(snapshot.StateError) as failure:
                            snapshot.cli(args, io.BytesIO(json.dumps(data).encode()))
                        self.assertEqual(failure.exception.detail, {"code": "INVALID_STATE_INPUT"})

    def test_full_default_visible_handoff(self):
        import poe2_visible as visible
        import poe2_offline
        self.checkpoint_setup()
        frame = self.fresh_capture()
        self.count = 0

        def invoke(action, args, *, reviewed_rule, on_event, on_accepted):
            self.assertEqual(action, "poe2/snapshot")
            self.assertEqual(args, dict(expectedProcessId=7, visibleContent=True, includeCharacter=True))
            version = {"generation": "a"*64}
            on_accepted(self.ref, 1, version)
            on_event(dict(type="action.poe2.character-frame", payload=self.frame), self.ref)
            for i in [2, 1]:
                header = dict(index=i, source="process-memory", layout="NORMAL", result="COMPLETE",
                              items=[], unresolved=[], verifiedAt=stamp(11-i))
                items = [dict(row=1, column=1, width=2, height=4, metadataKey="Test", missing=["baseName"])]
                for part, (field, data) in enumerate([("header", header), ("items", items),
                                                       ("commit", dict(items=1, unresolved=0))]):
                    on_event(dict(type="action.poe2.snapshot-page",
                                  payload=dict(index=i, part=part, field=field, data=data)), self.ref)
            return dict(invocationId=self.ref, ruleVersion=version,
                        output=dict(characterImage=dict(self.frame, verifiedAt=stamp(5)), processId=7,
                                    source="VISIBLE_CONTENT", result="DELIVERED", delivered=[1, 2], tabCount=2))

        with (patch.object(tempfile, "tempdir", str(self.folder)),
              patch.object(snapshot, "capture_native", self.capture),
              patch.object(visible, "check_catalog"), patch.object(visible, "load_index", return_value=None),
              patch.object(snapshot, "copy_modifier", side_effect=AssertionError),
              patch.object(snapshot, "clipboard_snapshot", side_effect=AssertionError),
              patch.object(snapshot.stream, "invoke", side_effect=invoke) as call):
            result = snapshot.cli([], io.BytesIO(json.dumps(frame).encode()))
            call.assert_called_once()
            self.assertEqual(self.count, 1)
            stash = result["stash"]
            self.assertEqual((stash["verifiedAt"], stash["fieldCoverage"]), (stamp(10), "PARTIAL"))
            saved = poe2_offline.save_snapshot("Example", result["characterImage"])
            self.assertEqual(saved["character"]["name"], "Example")
            self.assertEqual(saved["stash"]["itemCount"], 2)
            self.assertEqual(saved["stash"]["fieldCoverage"], "PARTIAL")
            self.assertNotIn("itemCoverage", saved["stash"])
            self.assertEqual(json.loads(Path(saved["stash"]["json_path"]).read_text())["source"], "VISIBLE_CONTENT")
            for argv, inp in [(["--pages","1"], frame), ([], dict(capture=frame, tiers=[1]))]:
                with self.assertRaises(snapshot.StateError):
                    snapshot.cli(argv, io.BytesIO(json.dumps(inp).encode()))
            call.assert_called_once()

    def test_only_guild_invocation_selects_guild(self):
        frame = self.capture(self.folder)
        with patch.object(snapshot, "age", return_value="recent"), patch.object(
            snapshot, "copy_modifier", return_value="CTRL"
        ), patch.object(snapshot, "check_catalog") as catalog, patch.object(snapshot.stream, "invoke") as call:
            for guild in (False, True):
                snapshot.invoke_clipboard(frame, Mock(), guild=guild)
                expected = dict(expectedProcessId=7, modifier="CTRL")
                if guild:
                    catalog.assert_called_once_with("poe2/snapshot", frame["rule"], snapshot.utc(frame["created_at"]))
                    expected["stashKind"] = "GUILD"
                else:
                    expected["clipboard"] = True
                self.assertEqual(call.call_args.args, ("poe2/snapshot", expected))

    def test_daily_waystone_tiers(self):
        tiers = [11, 12, 13, 14, 15]
        data = tier_data()
        page = self.stash["tabs"][0]
        page.update(layout="WAYSTONES", sections=[dict(section=1, counts=data["counts"])],
                    tierGroups=data["groups"], items=data["items"], unresolved=[])

        def run(frame, callback, **args):
            self.assertEqual(args, dict(tiers=tiers, max_probes=128))
            return self.run_action(frame, callback)

        with patch.object(tempfile, "tempdir", str(self.folder)):
            result = snapshot.clipboard_snapshot(dict(capture=self.inputs, tiers=tiers), run=run, capture=self.capture)
        stash = result["stash"]
        persisted = json.loads(Path(stash["json_path"]).read_text())
        summary = persisted["waystoneCoverage"][0]
        self.assertEqual(summary, stash["waystoneCoverage"][0])
        self.assertEqual((summary["expected"], summary["identified"], summary["result"]), (27, 27, "COMPLETE"))
        self.assertEqual([g["identified"] for g in summary["tiers"]], [8, 3, 0, 15, 1])
        self.assertTrue(summary["tiers"][2]["empty"])
        maps = persisted["tabs"][0]["items"]
        self.assertEqual(len(maps), 27)
        self.assertEqual(maps[0]["fingerprint"], maps[1]["fingerprint"])
        self.assertNotEqual(maps[0]["column"], maps[1]["column"])
        self.assertEqual(maps[0]["modifiers"], [maps[0]["sections"][2]])
        self.assertEqual(maps[0]["tier"], 11)
        self.assertTrue(maps[0]["corruptedMarker"])
        self.assertEqual(maps[-1]["rarity"], "稀有")
        import poe2_offline
        with patch.object(tempfile, "tempdir", str(self.folder)), patch.object(
            poe2_offline, "state_root", return_value=self.folder
        ):
            saved = poe2_offline.save_snapshot("Example", result["characterImage"])
            self.assertEqual(saved["stash"]["waystoneCoverage"], [summary])
            private = json.loads(Path(saved["stash"]["json_path"]).read_text())
            self.assertEqual(private["tabs"][0]["items"], maps)

    def test_daily_tier_wire(self):
        frame = self.capture(self.folder)
        with patch.object(snapshot, "age", return_value="recent"), patch.object(
            snapshot, "copy_modifier", return_value="CTRL"
        ), patch.object(snapshot, "check_catalog"), patch.object(snapshot.stream, "invoke") as call:
            snapshot.invoke_clipboard(frame, Mock(), tiers=[15, 11], max_probes=12)
            call.assert_called_once()
            self.assertEqual(call.call_args.args[1], dict(expectedProcessId=7, modifier="CTRL",
                                                         clipboard=True, tiers=[15, 11], maxProbes=12))

    def test_daily_tiers_invalid(self):
        run = Mock()
        for tiers in ([], [11, 11], [1, 17], [0], [True], [11.0], ["11"], None, "11"):
            with self.assertRaises(snapshot.StateError):
                snapshot.clipboard_snapshot(dict(capture={}, tiers=tiers), run=run)
        for extra in (dict(maxProbes=0), dict(maxProbes=129), dict(maxProbes=True),
                      dict(tab=1), dict(tabCount=2), dict(groups=[1]), dict(stashKind="GUILD")):
            with self.assertRaises(snapshot.StateError):
                snapshot.clipboard_snapshot(dict(capture={}, tiers=[11], **extra), run=run)
        run.assert_not_called()

    def test_pinned_tier_request(self):
        import poe2_endgame as endgame
        frame = self.capture(self.folder)
        data = tier_data([15, 11])
        report = dict(invocationId="example", output=dict(processId=7, source="resident-wgc", endgame=data))
        with patch.object(endgame, "state_root", return_value=self.folder), patch.object(
            endgame, "check_catalog"
        ), patch.object(snapshot, "copy_modifier", return_value="CTRL"), patch.object(
            endgame.stream, "invoke", return_value=report
        ) as call:
            saved = snapshot.clipboard_snapshot(dict(capture=frame, tiers=[15, 11], tab=8, tabCount=18, maxProbes=9))
            call.assert_called_once()
            self.assertEqual(call.call_args.args[1]["endgame"],
                             dict(layout="WAYSTONES", groups=[15, 11], tab=8, tabCount=18, maxProbes=9))
            self.assertEqual(saved["waystoneCoverage"][0]["identified"], 9)
            self.assertEqual(json.loads(Path(saved["json_path"]).read_text()), saved)

    def test_two_crops_and_only_stash_json(self):
        self.stash["tabs"][0]["items"][0].update(
            sections=[["皮革手套"], ["品質: +10%"], ["+50 最大生命"]],
            fingerprint="a" * 64,
        )
        result = self.run_snapshot()
        self.assertEqual(self.count, 2)
        char, stash = result["characterImage"], result["stash"]
        self.assertNotIn("level", char)
        report = Path(stash["json_path"])
        self.assertEqual(
            {p.name for p in report.parent.iterdir()},
            {"stash.json", "character.png", "currency.png"},
        )
        self.assertEqual(json.loads(report.read_text())["tabs"], self.stash["tabs"])
        for meta, size in [(char, (888, 1148)), (stash["currencyImage"], (840, 648))]:
            path = Path(meta["image_path"])
            self.assertEqual(
                meta["sha256"], hashlib.sha256(path.read_bytes()).hexdigest()
            )
            with Image.open(path) as pic:
                self.assertEqual(pic.size, size)
                if path.name == "currency.png":
                    self.assertEqual(pic.getpixel((422, 480)), (0, 0, 0))
        self.assertFalse(list(self.folder.rglob("capture.png")))

    def test_missing_currency_is_an_explicit_partial_with_no_second_capture(self):
        self.stash.update(
            result="PARTIAL",
            tabs=self.stash["tabs"][:1],
            tabCount=1,
            currencyTab=None,
            currencyImage=None,
        )
        result = self.run_snapshot()
        self.assertEqual(self.count, 1)
        self.assertIsNone(result["stash"]["currencyImage"])
        folder = Path(result["stash"]["json_path"]).parent
        self.assertEqual(
            {p.name for p in folder.iterdir()}, {"character.png", "stash.json"}
        )

    def test_contradictory_coverage_does_not_publish(self):
        self.stash["tabs"][0]["result"] = "PARTIAL"
        with self.assertRaisesRegex(snapshot.StateError, "SNAPSHOT_TAB_RESULTS"):
            self.run_snapshot()
        self.assertEqual(self.count, 1)
        self.assertFalse(list(self.folder.iterdir()))

    def fresh_capture(self):
        frame = self.capture(self.folder)
        frame["created_at"] = (
            datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
        )
        return frame

    def test_capture_pins_the_pid_generation_and_pc_binding_in_one_stream(self):
        frame = self.fresh_capture()
        config = self.folder / "windowsagent" / "poe2" / "config" / "controls.json"
        config.parent.mkdir(parents=True)
        config.write_text('{"pc-one":"WIN_AS_CTRL","pc-two":"CTRL"}')
        for host, binding in [
            ("pc-one", "WIN_AS_CTRL"),
            ("pc-two", "CTRL"),
            ("pc-new", "CTRL"),
        ]:
            with (
                self.subTest(host=host),
                patch.dict(
                    os.environ,
                    XDG_STATE_HOME=str(self.folder),
                    WINDOWS_AGENT_HTTP_ORIGIN=f"http://{host}:8787",
                ),
                patch.object(snapshot.stream, "invoke") as run,
            ):
                snapshot.invoke_clipboard(frame, Mock())
                run.assert_called_once()
                self.assertEqual(
                    run.call_args.args,
                    (snapshot.ACTION, {"expectedProcessId": 7, "modifier": binding, "clipboard": True}),
                )
                self.assertEqual(run.call_args.kwargs["reviewed_rule"], frame["rule"])
        config.write_text('{"pc-one":"UNVERIFIED"}')
        with (
            patch.dict(
                os.environ,
                XDG_STATE_HOME=str(self.folder),
                WINDOWS_AGENT_HTTP_ORIGIN="http://pc-one:8787",
            ),
            patch.object(snapshot.stream, "invoke") as run,
            self.assertRaisesRegex(snapshot.StateError, "SNAPSHOT_BINDING"),
        ):
            snapshot.invoke_clipboard(frame, Mock())
        run.assert_not_called()

    def test_bad_or_old_capture_never_starts_input(self):
        frame = self.fresh_capture()
        with patch.object(snapshot.stream, "invoke") as run:
            for bad in [
                dict(frame, created_at="2000-01-01T00:00:00Z"),
                dict(frame, foreground=dict(frame["foreground"], process_id=0)),
                dict(frame, rule=dict(frame["rule"], status="unmatched")),
                dict(frame, sha256="wrong"),
            ]:
                with self.assertRaises(snapshot.StateError):
                    snapshot.invoke_clipboard(bad, Mock())
            run.assert_not_called()

    def test_changed_generation_never_submits(self):
        frame = self.fresh_capture()
        status = dict(
            ruleId=snapshot.RULE,
            schemaVersion=7,
            generation="b" * 64,
            supportsExpectedRule=True,
        )
        with (
            patch.dict(
                os.environ,
                XDG_STATE_HOME=str(self.folder),
                WINDOWS_AGENT_HTTP_ORIGIN="http://localhost",
            ),
            patch.object(snapshot.agent, "health"),
            patch.object(
                snapshot.agent,
                "request",
                return_value=io.BytesIO(json.dumps(status).encode()),
            ) as request,
            self.assertRaisesRegex(snapshot.StateError, "RULE_GENERATION_CONFLICT"),
        ):
            snapshot.invoke_clipboard(frame, Mock())
        request.assert_called_once()
        self.assertEqual(request.call_args.args[1], "GET")

    def test_watch_failure_stops_once_and_keeps_the_original_error(self):
        path = "/v1/action-invocations/" + self.ref
        accepted = io.BytesIO(
            json.dumps(
                {
                    "invocationId": self.ref,
                    "actionId": snapshot.ACTION,
                    "ruleId": snapshot.RULE,
                    "ruleVersion": {"generation": "a" * 64},
                    "runtime": snapshot.RUNTIME,
                    "watch": {"afterCursor": 0, "url": path + "/events?after=0"},
                    "stop": {"method": "POST", "url": path + "/stop"},
                }
            ).encode()
        )
        accepted.headers = {"Location": path}
        accepted.status = 202
        origin = "http://localhost"
        with (
            patch.dict(
                os.environ,
                WINDOWS_AGENT_HTTP_ORIGIN=origin,
                XDG_STATE_HOME=str(self.folder),
            ),
            patch.object(snapshot.agent, "health"),
            patch.object(
                snapshot.agent,
                "request",
                side_effect=[
                    io.BytesIO(
                        json.dumps(
                            dict(
                                ruleId=snapshot.RULE,
                                schemaVersion=7,
                                generation="a" * 64,
                                supportsExpectedRule=True,
                            )
                        ).encode()
                    ),
                    accepted,
                    io.BytesIO(),
                    snapshot.agent.ClientError("connection lost"),
                ],
            ) as request,
            patch("sys.stderr", new_callable=io.StringIO) as error,
            self.assertRaisesRegex(snapshot.StateError, "SNAPSHOT_MISSING_TERMINAL"),
        ):
            snapshot.invoke_clipboard(self.fresh_capture(), Mock())
        payload = request.call_args_list[1].args[-1]
        self.assertEqual(
            payload["inputs"], {"expectedProcessId": 7, "modifier": "CTRL", "clipboard": True}
        )
        self.assertEqual(
            payload["expectedRule"], {"id": snapshot.RULE, "generation": "a" * 64}
        )
        self.assertIn(self.ref, error.getvalue())
        self.assertEqual(
            [c.args[1:3] for c in request.call_args_list],
            [
                ("GET", origin + "/v1/rules/" + snapshot.RULE + "/status"),
                ("POST", origin + "/v1/actions/invoke"),
                ("GET", origin + path + "/events?after=0"),
                ("POST", origin + path + "/stop"),
            ],
        )

    def test_must_match_window_title_pid_and_layout(self):
        for bad in (
            "late",
            "stale",
            "missing",
            "duplicate",
            "title",
            "pid",
            "digest",
            "currency-art",
        ):
            with self.subTest(bad=bad), self.assertRaises(snapshot.StateError):
                self.bad = bad
                self.count = 0
                self.run_snapshot()
        self.assertFalse(list(self.folder.iterdir()))

    def test_watch_is_bound_to_invocation(self):
        def line(n, typ, ref=self.ref):
            return json.dumps(
                {
                    "sessionId": ref,
                    "correlationId": ref,
                    "source": {
                        "instanceId": ref,
                        "moduleId": snapshot.ACTION,
                        "runtime": snapshot.RUNTIME,
                    },
                    "sequence": n,
                    "eventId": str(n),
                    "causationId": str(n - 1) if n > 1 else None,
                    "type": typ,
                    "payload": self.frame,
                }
            ).encode()

        start = line(1, "action.started")
        ready = line(2, "action.poe2.character-frame")
        done = line(3, "action.completed")
        fn = Mock()
        snapshot.watch([start, ready, done], self.ref, 0, fn)
        fn.assert_called_once_with(self.frame, self.ref)
        for rows in [
            [ready, done],
            [start, ready],
            [start, ready, done, done],
            [start, ready, ready, done],
            [start, line(2, "action.completed", "foreign")],
        ]:
            with self.assertRaises(snapshot.StateError):
                snapshot.watch(rows, self.ref, 0, fn)

    def test_no_invocation_from_a_bare_key_choice(self):
        with patch.object(snapshot.agent, "request") as request:
            for v in [
                {},
                {"modifier": "CTRL"},
                {"modifier": "other"},
                {"modifier": "CTRL", "click": True},
            ]:
                with self.assertRaises(snapshot.StateError):
                    snapshot.invoke_clipboard(v, Mock())
            request.assert_not_called()


def tier_data(tiers=(11, 12, 13, 14, 15)):
    counts = [0] * 10 + [8, 3, 0, 15, 1, 0]
    groups, items = [], []
    for tier in tiers:
        count = counts[tier-1]
        groups.append(dict(group=tier, pages=[1] if count else [], count=count, identified=count, status="COMPLETE"))
        for i in range(count):
            items.append(dict(itemClass="換界石", name="Example", rarity="稀有", fingerprint="b"*64,
                              section=1, group=tier, page=1, row=i//12+1, column=i%12+1, width=1, height=1,
                              sections=[[f"換界石（階級 {tier}）"], ["品質: 10%"], ["{ 前綴 }", "Example"], ["已汙染"]]))
    return dict(tab=8, layout="WAYSTONES", groups=groups, counts=counts, items=items,
                unresolved=[], result="COMPLETE")


class Endgame(unittest.TestCase):
    def test_inconsistent_tier_reports(self):
        from poe2_endgame import waystones
        for fault in ("duplicate", "tier", "outside", "count", "missing", "gap", "budget", "false-complete"):
            data = tier_data([11])
            if fault == "duplicate":
                data["items"][1]["column"] = 1
            elif fault == "tier":
                data["items"][0]["sections"][0] = ["換界石（階級 12）"]
            elif fault == "outside":
                data["items"][0]["page"] = 2
            elif fault == "count":
                data["counts"][10] = 9
            elif fault == "missing":
                data["items"].pop()
            elif fault == "gap":
                data["unresolved"].append(dict(group=11, page=1, section=1, row=2, column=1, reason="UNKNOWN"))
            elif fault == "false-complete":
                data["items"].pop()
                data["groups"][0].update(identified=7, status="PARTIAL")
            with self.subTest(fault=fault), self.assertRaises(snapshot.StateError):
                waystones(data, [11], 7 if fault == "budget" else 8, "example")

    def test_tier_gaps(self):
        from poe2_endgame import waystones
        data = tier_data([11, 12, 13, 15])
        data.update(items=[], result="PARTIAL",
                    unresolved=[dict(group=15, page=1, section=1, row=1, column=1, reason="NO_UPDATE")])
        data["counts"][11] = None
        data["groups"][0].update(status="BUDGET", identified=0, pages=[])
        data["groups"][1].update(status="UNREADABLE", count=None, identified=0, pages=[])
        data["groups"][3].update(status="PARTIAL", identified=0)
        result = waystones(data, [11, 12, 13, 15], 1, "example")
        self.assertEqual([g["missing"] for g in result["tiers"]], [8, None, 0, 1])
        self.assertIsNone(result["expected"])
        self.assertEqual(result["probes"], 1)
        self.assertEqual(result["result"], "PARTIAL")


    def test_private_details(self):
        import poe2_endgame as endgame

        item = dict(group=2, page=1, row=2, column=3, name="Example", itemClass="換界石",
                    sections=[["換界石（階級 2）"], ["怪物等級: 66"], ["{ 前綴 }", "Example"]])
        data = dict(layout="WAYSTONES", counts=[0, 1] + [0] * 14,
                    groups=[dict(group=2, count=1, identified=1, status="COMPLETE")],
                    items=[item])
        report = dict(invocationId="example", output=dict(endgame=data))
        with tempfile.TemporaryDirectory() as root, patch.object(endgame, "state_root", return_value=Path(root)):
            result = endgame.archive(report)
            path = Path(result["json_path"])
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(json.loads(path.read_text()), result)
            self.assertEqual(result["itemDetails"][0]["tier"], 2)
            self.assertEqual(result["itemDetails"][0]["modifiers"], [item["sections"][2]])
            data["items"].append(item)
            with self.assertRaises(endgame.StateError):
                endgame.archive(report)
            item["group"] = 3
            with self.assertRaises(endgame.StateError):
                endgame.details(item, data["layout"])

    def test_tablet(self):
        import poe2_endgame as endgame

        item = dict(name="Example", itemClass="碑牌", sections=[[], ["{ 固定詞綴 }", "剩餘1次使用"]])
        self.assertEqual(endgame.details(item, "FRAGMENTS")["remainingUses"], 1)
        item["sections"][1].pop()
        self.assertIsNone(endgame.details(item, "FRAGMENTS")["remainingUses"])
        with self.assertRaises(endgame.StateError):
            endgame.run(dict(capture={}, endgame=dict(layout="FRAGMENTS", tab=1, tabCount=2,
                                                     groups=[10], maxProbes=1)))
