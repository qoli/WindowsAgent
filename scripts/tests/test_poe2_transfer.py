"""Offline evidence and interruption tests, without a configured PC."""

import sys
from pathlib import Path
from datetime import timedelta
from unittest import TestCase
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_transfer as t  # noqa: E402

AT = "2026-01-01T00:02:01.2001234Z"
REF = "act_review"
NOW = t.utc(AT) + timedelta(seconds=30)
VERSION = {"generation": "b" * 64, "packageSha256": "a" * 64}


def evidence():
    return dict(
        invocationId=REF,
        ruleVersion=VERSION,
        runtime=t.stream.RUNTIME,
        ruleId=t.stream.RULE,
        state="COMPLETED",
    )


class Transfer(TestCase):
    def test_gem_rebind(self):
        gem = dict(kind="SUPPORT", level=2, inventoryRow=1, inventoryColumn=4)
        ask = dict(
            previewInvocationId=REF, confirmation="WITHDRAW_GEMS_ONLY", gems=[gem]
        )
        report = evidence()
        plan = dict(
            scope="PAGED",
            mode="PREVIEW",
            method="POSITIONED",
            source="resident-wgc",
            result="PLANNED",
            verified=0,
            verifiedAt=AT,
            tabIndex=8,
            tabCount=10,
            initialCount=85,
            remainingCount=85,
            modifier="CTRL",
            processId=7,
            groups=[40, 45],
            items=[dict(gem, sourceRow=17, sourceColumn=1)],
        )
        report.update(actionId=t.GEMS, output=plan)
        args = t.from_preview(ask, report, NOW)
        self.assertEqual(args["expectedGroups"], [40, 45])
        self.assertEqual(args["gems"], [gem])
        for change in [
            dict(confirmation=""),
            dict(gems=[dict(gem, inventoryColumn=3)]),
            dict(gems=[dict(gem, level=3)]),
            dict(previewInvocationId="act_other"),
        ]:
            with self.assertRaises(t.StateError):
                t.from_preview({**ask, **change}, report, NOW)
        with self.assertRaises(t.StateError):
            t.from_preview(ask, report, NOW + timedelta(minutes=10))
        capture = dict(
            rule=dict(
                id=t.stream.RULE,
                schemaVersion=7,
                status="matched",
                actions={"url": f"/v3/rules/{t.stream.RULE}/actions"},
                **VERSION,
            ),
            foreground=dict(executable_name=t.stream.RULE, process_id=7),
            created_at=AT,
            width=2560,
            height=1440,
            profile="native-png",
        )
        req = dict(mode="APPLY", inputs=ask, capture=capture)
        with (
            patch.object(t, "datetime") as clock,
            patch.object(t.stream, "result", return_value=report),
            patch.object(t, "check_catalog"),
            patch.object(t.stream, "invoke") as invoke,
        ):
            clock.now.return_value = NOW
            invoke.return_value = dict(
                invocationId="act_apply",
                output=dict(
                    plan, mode="APPLY", verified=1, result="VERIFIED", remainingCount=84
                ),
            )
            t.run("gems", req, t.Progress())
            self.assertEqual(invoke.call_args.args, (t.GEMS, args))
            self.assertEqual(invoke.call_args.kwargs["expected_version"], VERSION)
            capture["rule"]["generation"] = "d" * 64
            with self.assertRaises(t.StateError):
                t.run("gems", req, t.Progress())
            invoke.assert_called_once()

    def test_cut_support_exact_approval(self):
        gem = dict(kind="CUT_SUPPORT", name="元素武裝 II")
        ask = dict(
            previewInvocationId=REF, confirmation="WITHDRAW_GEMS_ONLY", gems=[gem]
        )
        report = evidence()
        report.update(
            actionId=t.GEMS,
            output=dict(
                scope="PAGED",
                mode="PREVIEW",
                method="QUICK",
                source="resident-wgc",
                result="PLANNED",
                verified=0,
                verifiedAt=AT,
                tabIndex=8,
                tabCount=10,
                initialCount=88,
                remainingCount=88,
                modifier="CTRL",
                processId=7,
                groups=[40, 48],
                items=[dict(gem, sourceRow=14, sourceColumn=3)],
            ),
        )
        self.assertEqual(t.from_preview(ask, report, NOW)["gems"], [gem])
        for gems in (
            [gem, gem],
            [dict(gem, name="元素武裝 I")],
            [dict(gem, name="延長持續時間 II")],
            [dict(kind="SUPPORT", level=2)],
        ):
            with self.assertRaises(t.StateError):
                t.from_preview(dict(ask, gems=gems), report, NOW)

    def test_progress(self):
        p = t.Progress()
        for phase in ("QUICK_CLICK", "ITEM_VERIFIED", "QUICK_CLICK", "BAG_PENDING"):
            p(
                dict(
                    type="action.poe2.stash-withdraw",
                    payload=dict(phase=phase, row=4, column=1),
                ),
                REF,
            )
        self.assertEqual(len(p.verified), 1)
        self.assertEqual(p.pending["phase"], "QUICK_CLICK")
        self.assertEqual(p.uncertain["row"], 4)


class BatchWithdrawal(TestCase):
    def setUp(self):
        self.shape = dict(row=2, column=4, width=2, height=1)
        self.args = dict(
            modifier="CTRL", confirmation="WITHDRAW_TO_BACKPACK_ONLY",
            items=[dict(tabIndex=2, **self.shape, fingerprint="b"*64)],
        )

    def test_order_and_selectors(self):
        self.args["items"].extend([
            dict(tabIndex=3, itemName="乙", quantity=2),
            dict(tabIndex=2, itemName="丙", quantity=1,
                 origin=dict(self.shape, row=8), fingerprint="c"*64),
        ])
        self.assertEqual([(i, j) for i, j, _ in t.batch_plan(self.args)],
                         [(1, 1), (3, 1), (2, 1), (2, 2)])

    def test_invalid(self):
        for change in (
            dict(items=[]), dict(confirmation="SELL_SELECTED_FOR_GOLD"),
            dict(tabCount=1), dict(items=[dict(tabIndex=2, itemName=" ", quantity=1)]),
            dict(items=self.args["items"]*13),
            dict(items=[dict(tabIndex=2, itemName="甲", quantity=1, origin=self.shape)]),
            dict(items=[dict(self.args["items"][0], quantity=2)]),
        ):
            with self.assertRaises(t.StateError):
                t.batch_plan(dict(self.args, **change))

    def test_single_invoke_and_lost_click(self):
        req = dict(mode="BATCH", capture={}, inputs=self.args)
        for outcome in ("lost", "ok", "mismatch"):
            progress = t.Progress()

            def invoke(action, args, **kw):
                self.assertEqual(action, t.BATCH)
                self.assertEqual(kw["reviewed_rule"], VERSION)
                kw["on_accepted"](REF, 19, VERSION)
                batch = dict(itemIndex=1, transferIndex=1, unitIndex=1, tabIndex=2,
                             sourceRow=2, sourceColumn=4, width=2, height=1, fingerprint="b"*64)
                def emit(seq, phase, data):
                    kw["on_event"](dict(type="action.poe2.stash-withdraw", sequence=seq,
                                        payload=dict(phase=phase, batch=data)), REF)
                emit(20, "QUICK_CLICK", batch)
                if outcome == "lost":
                    raise OSError("lost")
                dst = dict(inventoryRow=2, inventoryColumn=1)
                delivered = dict(batch, **dst)
                emit(21, "ITEM_VERIFIED", delivered)
                moved = dict(self.shape, **dst, fingerprint="b"*64, batch=delivered)
                if outcome == "mismatch":
                    moved["inventoryRow"] = 3
                return dict(invocationId=REF, output=dict(processId=7, source="resident-wgc",
                            modifier="CTRL", result="VERIFIED", selected=2, tabCount=3,
                            panel="STASH", verified=1, items=[moved]))

            with patch.object(t, "bind_capture", return_value=(
                t.BATCH, dict(self.args, expectedProcessId=7), VERSION, NOW
            )), patch.object(t, "check_catalog"), patch.object(t.stream, "invoke", side_effect=invoke) as call:
                if outcome == "ok":
                    self.assertEqual(t.run("items", req, progress)["output"]["verified"], 1)
                else:
                    with self.assertRaises(OSError if outcome == "lost" else t.StateError):
                        t.run("items", req, progress)
                call.assert_called_once()
                if outcome == "lost":
                    self.assertEqual(progress.summary()["cursor"], 20)
                    self.assertEqual(progress.pending["phase"], "QUICK_CLICK")
                    self.assertFalse(progress.verified)


class MemoryBatchTransfer(TestCase):
    def setUp(self):
        import tempfile
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.path = Path(folder.name) / "stash.json"
        self.loc = dict(tabIndex=1, row=3, column=4)
        self.item = dict(row=3, column=4, height=2, width=2, metadataKey="Example/Test",
                         baseName="測試", identification="IDENTIFIED", rarity="MAGIC",
                         nameSource="POE2WAY_ZH_HANT_EXPLICIT", name="組合名",
                         affixes=[dict(group="explicit", id="Example", rolls=[2])])
        self.tab = dict(index=1, result="COMPLETE", layout="QUAD", verifiedAt=AT,
                        source="process-memory", occupied=4, unresolved=[], items=[self.item])
        self.snapshot = dict(tabCount=18, tabs=[self.tab], source="VISIBLE_CONTENT",
                             processId=7, ruleVersion=VERSION)
        self.args = dict(modifier="WIN_AS_CTRL", confirmation="WITHDRAW_TO_BACKPACK_ONLY",
                         stash=str(self.path), items=[self.loc])

    def save(self):
        import json
        self.path.write_text(json.dumps(self.snapshot))

    def test_reject_before_connection(self):
        from copy import deepcopy
        for change in ("pid", "guild", "source", "partial", "overlap", "mixed", "duplicate",
                       "stack", "identity", "occupied", "layout", "missing"):
            data, args = deepcopy(self.snapshot), deepcopy(self.args)
            tab = data["tabs"][0]
            item = tab["items"][0]
            if change == "pid":
                data["processId"] = 8
            elif change == "guild":
                data["stashKind"] = "GUILD"
            elif change == "source":
                tab["source"] = "resident-wgc"
            elif change == "partial":
                tab["result"] = "PARTIAL"
            elif change == "overlap":
                tab["items"].append(dict(item, row=4))
            elif change == "mixed":
                args["items"][0]["fingerprint"] = "a" * 64
            elif change == "duplicate":
                args["items"].append(self.loc)
            elif change == "stack":
                item["stackCount"] = 1
            elif change == "identity":
                item["identification"] = "UNKNOWN"
            elif change == "occupied":
                tab["occupied"] = 5
            elif change == "layout":
                tab["layout"] = "SPECIAL"
            else:
                args["items"][0]["row"] = 4
            with patch.object(self, "snapshot", data), self.subTest(change=change):
                self.save()
                with self.assertRaises(t.StateError):
                    t.memory_batch(args, 7)

    def test_memory_receipt_and_interruption(self):
        self.save()
        args, plan = t.memory_batch(self.args, 7)
        self.assertNotIn("stash", args)
        self.assertNotIn("fingerprint", args["items"][0])
        self.assertNotIn("name", args["items"][0]["memoryIdentity"])
        self.assertEqual(args["items"][0]["memoryIdentity"]["affixes"], self.item["affixes"])
        for outcome in ("ok", "wrong-slot", "lost"):
            progress = t.Progress()

            def invoke(action, inputs, **kw):
                self.assertEqual(action, t.BATCH)
                self.assertEqual(inputs, dict(args, expectedProcessId=7))
                kw["on_accepted"](REF, 1, VERSION)
                origin = dict(source="process-memory", itemIndex=1, transferIndex=1, unitIndex=1,
                              sourceRow=3, sourceColumn=4, tabIndex=1, width=2, height=2)
                dst = dict(inventoryRow=2, inventoryColumn=1)
                for n, phase in enumerate(("QUICK_CLICK", "ITEM_VERIFIED"), 2):
                    batch = origin if n == 2 else dict(origin, **dst)
                    payload = dict(self.loc, phase=phase, batch=batch, **dst)
                    kw["on_event"](dict(type="action.poe2.stash-withdraw", sequence=n, payload=payload), REF)
                    if outcome == "lost":
                        raise OSError("disconnected")
                moved = dict(row=3, column=4, width=2, height=2, batch=batch, **dst)
                if outcome == "wrong-slot":
                    moved["inventoryColumn"] = 3
                return dict(invocationId=REF, output=dict(processId=7, source="process-memory",
                            modifier="WIN_AS_CTRL", result="VERIFIED", selected=1, tabCount=18,
                            panel="STASH", verified=1, items=[moved]))

            req = dict(mode="BATCH", capture=dict(foreground=dict(process_id=7)), inputs=self.args)
            with patch.object(t, "bind_capture", return_value=(
                t.BATCH, dict(args, expectedProcessId=7), VERSION, NOW
            )), patch.object(t, "check_catalog"), patch.object(t.stream, "invoke", side_effect=invoke) as call:
                if outcome == "ok":
                    self.assertEqual(t.run("items", req, progress)["output"]["verified"], 1)
                else:
                    with self.assertRaises(OSError if outcome == "lost" else t.StateError):
                        t.run("items", req, progress)
                call.assert_called_once()
                if outcome == "lost":
                    self.assertEqual(progress.pending["batch"]["itemIndex"], 1)
                    self.assertEqual(progress.summary()["withoutIntent"], [])
