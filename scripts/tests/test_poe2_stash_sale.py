"""Exercise the single-stream workflow without a PC or a network."""

import json
import subprocess
import sys
from io import BytesIO
from pathlib import Path
from unittest import TestCase
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
RULE = ROOT / "Rules/PathOfExileSteam.exe"
sys.path[:0] = [
    str(RULE / "Skills/poe2-items/scripts"),
    str(RULE / "Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import stash_sale as flow  # noqa: E402


def events(batches, completed=False):
    rows = []

    def emit(kind, **payload):
        n = len(rows) + 1
        rows.append(
            dict(
                type=kind,
                payload=payload,
                sequence=n,
                eventId=f"e{n}",
                causationId=f"e{n - 1}",
                sessionId="act_one",
                correlationId="act_one",
                source=dict(
                    instanceId="act_one",
                    moduleId=flow.ACTION,
                    runtime=flow.transfer.stream.RUNTIME,
                ),
            )
        )

    emit("action.started")
    emit("action.poe2.stash-sale", stage="WITHDRAW", completed=0)
    for batch in batches:
        origin = {k: batch[k] for k in flow.ORIGIN}
        base = dict(
            tabIndex=batch["tabIndex"],
            row=batch["sourceRow"],
            column=batch["sourceColumn"],
        )
        emit("action.poe2.stash-withdraw", phase="QUICK_CLICK", batch=origin, **base)
        emit(
            "action.poe2.stash-withdraw",
            phase="ITEM_VERIFIED",
            batch=batch,
            **base,
            inventoryRow=batch["inventoryRow"],
            inventoryColumn=batch["inventoryColumn"],
        )
    for i, batch in enumerate(batches):
        emit("action.poe2.stash-sale", stage="SELL", completed=i)
        emit("action.poe2.vendor-sale", phase="SALE_PENDING", batch=batch)
        if not completed and i == 1:
            emit("action.failed", state="FAILED")
            return rows
        emit("action.poe2.vendor-sale", phase="SOLD", batch=batch)
    emit("action.completed", state="COMPLETED")
    return rows


class StashSale(TestCase):
    def setUp(self):
        self.frame = dict(foreground=dict(process_id=7), rule=dict(generation="b" * 64))
        self.req = dict(
            capture=self.frame,
            modifier="WIN_AS_CTRL",
            confirmation="SELL_SELECTED_FOR_GOLD",
            items=[dict(tabIndex=2, itemName="宿敵 利眼", quantity=1)],
        )
        self.item = dict(
            inventoryRow=1, inventoryColumn=1, width=2, height=4, fingerprint="a" * 64
        )
        self.progress = flow.Progress(quiet=True)
        bind = patch.object(
            flow.ui,
            "bind_capture",
            return_value=(
                flow.ACTION,
                {"expectedProcessId": 7},
                self.frame["rule"],
                None,
            ),
        )
        catalog = patch.object(flow.ui, "check_catalog")
        self.original_invoke = flow.transfer.stream.invoke
        invoke = patch.object(flow.transfer.stream, "invoke")
        for mock in (bind, catalog, invoke):
            mock.start()
            self.addCleanup(mock.stop)
        self.bind = flow.ui.bind_capture
        self.invoke = flow.transfer.stream.invoke
        self.batch = dict(
            saleIndex=1,
            itemIndex=1,
            unitIndex=1,
            tabIndex=2,
            sourceRow=2,
            sourceColumn=1,
            inventoryRow=1,
            inventoryColumn=1,
        )
        self.sale = dict(
            batch=dict(self.batch),
            name="宿敵 利眼",
            item=self.item,
            processId=7,
            source="resident-wgc",
            modifier="WIN_AS_CTRL",
            verifiedAt="2026-01-01T00:00:01Z",
            result="SOLD",
            mode="DIRECT",
        )
        self.invoke.return_value = dict(
            invocationId="act_one",
            output=dict(
                processId=7,
                source="resident-wgc",
                result="VERIFIED",
                state="HUD",
                verifiedAt="2026-01-01T00:00:02Z",
                sold=[self.sale],
            ),
        )

        self.invoke.side_effect = self.complete

    def complete(self, action, args, *, on_accepted, on_terminal, on_event, **kwargs):
        on_accepted("act_one", 0, self.frame["rule"])
        for e in events([self.batch], completed=True):
            on_event(e, "act_one")
        on_terminal("act_one", "COMPLETED")
        return self.invoke.return_value

    def prepare_trips(self, sizes=(1, 1)):
        from copy import deepcopy

        groups, receipts, stream = [], [], []
        for index, count in enumerate(sizes, 1):
            entries, sold = [], []
            for pos in range(count):
                origin = dict(row=1, column=pos + 1, width=1, height=2)
                entries.append(dict(self.req["items"][0], tabIndex=index,
                                    fingerprint="a" * 64, origin=origin))
                sale = deepcopy(self.sale)
                sale["batch"].update(roundIndex=index, tabIndex=index, sourceRow=1,
                                     sourceColumn=pos + 1, inventoryColumn=pos + 1,
                                     itemIndex=pos + 1, saleIndex=pos + 1)
                sale["item"].update(width=1, height=2, inventoryColumn=pos + 1)
                sold.append(sale)
            groups.append(entries)
            receipts.append(dict(self.invoke.return_value["output"], sold=sold))
            for event in events([s["batch"] for s in sold], completed=True)[1:-1]:
                payload = event["payload"]
                if "stage" in payload:
                    payload["roundIndex"] = index
                else:
                    payload["batch"]["roundIndex"] = index
                stream.append(event)
            stream.append(dict(type="action.poe2.stash-sale",
                               payload=dict(roundIndex=index, stage="VERIFIED", completed=count)))
        for i, event in enumerate(stream, 1):
            event.update(sequence=i, eventId=f"e{i}")
        self.req["items"] = groups
        out = self.invoke.return_value["output"]
        del out["sold"]
        out["rounds"] = receipts

        def run(action, args, *, on_accepted, on_terminal, on_event, **kwargs):
            on_accepted("act_one", 0, self.frame["rule"])
            for e in stream:
                on_event(e, "act_one")
            on_terminal("act_one", "COMPLETED")
            return self.invoke.return_value

        self.invoke.side_effect = run
        return stream

    def test_four_backpacks_one_invocation(self):
        self.prepare_trips((6, 10, 6, 8))
        flow.run(self.req, self.progress)
        self.invoke.assert_called_once()
        self.assertEqual(self.invoke.call_args.args[0], flow.MULTI)
        self.assertEqual(self.bind.call_args.args[1]["items"], self.req["items"])
        self.assertNotIn("requireBatchEvidence", self.bind.call_args.args[1])
        summary = self.progress.summary()
        self.assertEqual(summary["verifiedRounds"], 4)
        self.assertEqual([u["sale"] for u in summary["units"]], ["SOLD"] * 30)

    def test_nested_sale_requires_exact_origins(self):
        for groups in ([self.req["items"]], [[]], [self.req["items"]] * 9):
            with self.assertRaises(flow.StateError):
                flow.run(dict(self.req, items=groups), self.progress)
        self.bind.assert_not_called()
        self.invoke.assert_not_called()

    def test_cross_round_receipt_rejected(self):
        self.prepare_trips()
        self.invoke.return_value["output"]["rounds"].reverse()
        with self.assertRaises(flow.StateError):
            flow.run(self.req, self.progress)
        self.invoke.assert_called_once()

    def test_incomplete_second_trip_preserves_first(self):
        stream = self.prepare_trips((1, 1, 1))
        def lost(action, args, *, on_accepted, **kwargs):
            on_accepted("act_one", 0, self.frame["rule"])
            raise flow.transfer.agent.ClientError("lost")

        def history(action, ref, cursor, version, observe):
            self.assertEqual(action, flow.MULTI)
            for e in stream:
                observe(e, ref)
                if e["payload"].get("phase") == "SALE_PENDING" and e["payload"]["batch"]["roundIndex"] == 2:
                    break
            return dict(state="FAILED")

        self.invoke.side_effect = lost
        with patch.object(flow.transfer.stream, "read_history", side_effect=history):
            with self.assertRaises(flow.transfer.agent.ClientError):
                flow.run(self.req, self.progress)
        self.invoke.assert_called_once()
        summary = self.progress.summary()
        self.assertEqual(summary["verifiedRounds"], 1)
        self.assertEqual([u["sale"] for u in summary["units"]], ["SOLD", "PENDING", "NOT_ATTEMPTED"])

    def test_unverified_close_blocks_next_trip(self):
        stream = self.prepare_trips()
        stream[:] = [e for e in stream if e["payload"].get("stage") != "VERIFIED"]
        with patch.object(flow.transfer.stream, "read_history", side_effect=OSError):
            with self.assertRaises(flow.StateError):
                flow.run(self.req, self.progress)
        self.assertEqual(self.progress.units[0]["sale"], "SOLD")
        self.assertEqual(self.progress.units[1]["withdrawal"], "UNKNOWN")
        self.invoke.assert_called_once()

    def test_one_invocation(self):
        report = flow.run(self.req, self.progress)
        self.assertEqual(report["invocationId"], "act_one")
        self.assertIs(self.bind.call_args.args[1]["requireBatchEvidence"], True)
        self.invoke.assert_called_once_with(
            "poe2/stash-sale",
            {"expectedProcessId": 7},
            reviewed_rule=self.frame["rule"],
            on_event=self.progress,
            on_accepted=self.progress.accepted,
            on_terminal=self.progress.confirmed,
        )

    def stream_http(self, *, interrupt=False, conflicting=False):
        # Exercise production acceptance, NDJSON watch, stop and receipt checks.
        # Mock only the connection and transport below the stream client.
        stream = flow.transfer.stream
        self.invoke.side_effect = self.original_invoke
        path = "/v1/action-invocations/act_one"
        watch = path + "/events?after=7"
        version = self.frame["rule"]
        meta = dict(
            invocationId="act_one",
            actionId=flow.ACTION,
            ruleId=stream.RULE,
            runtime=stream.RUNTIME,
            ruleVersion=version,
        )

        def response(record):
            return BytesIO(json.dumps(record).encode())

        def journal(rows):
            return BytesIO(b"".join(json.dumps(e).encode() + b"\n" for e in rows))

        installed = response(
            dict(
                ruleId=stream.RULE,
                schemaVersion=7,
                supportsExpectedRule=True,
                **version,
            )
        )
        accepted = response(
            dict(
                meta,
                watch=dict(url=watch, afterCursor=7),
                stop=dict(method="POST", url=path + "/stop"),
            )
        )
        accepted.status = 202
        accepted.headers = {"Location": path}
        rows = events([self.batch], completed=True)
        for event in rows:
            event["sequence"] += 7
        out = self.invoke.return_value["output"]
        if conflicting:
            out["sold"][0]["batch"]["sourceColumn"] = 8
        rows[-1]["payload"]["output"] = out
        report = dict(meta, state="COMPLETED", output=out)
        replies = [installed, accepted]
        calls = [
            ("GET", "/v1/rules/" + stream.RULE + "/status"),
            ("POST", "/v1/actions/invoke"),
            ("GET", watch),
        ]
        if interrupt:
            replies.extend(
                [journal(rows[:-2]), BytesIO(), response(report), journal(rows)]
            )
            calls.extend([("POST", path + "/stop"), ("GET", path), ("GET", watch)])
        else:
            replies.extend([journal(rows), response(report)])
            calls.append(("GET", path))
        with (
            patch.object(stream, "connection", return_value=(None, "fixture")),
            patch.object(stream.agent, "request", side_effect=replies) as http,
        ):
            if interrupt:
                with self.assertRaisesRegex(flow.StateError, "MISSING_TERMINAL"):
                    flow.run(self.req, self.progress)
            else:
                self.assertEqual(flow.run(self.req, self.progress), report)
            self.assertEqual(
                [(c.args[1], c.args[2]) for c in http.call_args_list],
                [(method, "fixture" + url) for method, url in calls],
            )
        self.invoke.assert_called_once()
        return self.progress.summary()

    def test_watch_and_terminal_use_same_receipt(self):
        result = self.stream_http()
        self.assertEqual(result["afterCursor"], 7)
        self.assertEqual(result["terminal"], "COMPLETED")
        self.assertEqual(result["units"][0]["sale"], "SOLD")

    def test_lost_watch_recovers_late_completion_without_resubmission(self):
        result = self.stream_http(interrupt=True)
        self.assertEqual(result["recovery"], "VERIFIED_HISTORY")
        self.assertEqual(result["terminal"], "COMPLETED")
        self.assertEqual(result["units"][0]["sale"], "SOLD")

    def test_lost_watch_rejects_conflicting_late_receipt(self):
        result = self.stream_http(interrupt=True, conflicting=True)
        self.assertEqual(result["recovery"], "SALE_RECEIPT")
        self.assertIsNone(result["terminal"])
        self.assertEqual(result["units"][0]["sale"], "PENDING")

    def test_name_limit_matches_copy(self):
        self.req["items"][0]["itemName"] = "宿" * 80
        flow.batches(self.req)
        self.req["items"][0]["itemName"] += "敵"
        with self.assertRaises(flow.StateError):
            flow.run(self.req, self.progress)
        self.invoke.assert_not_called()

    def test_missing_approval(self):
        self.req["confirmation"] = "WITHDRAW_TO_BACKPACK_ONLY"
        with self.assertRaises(flow.StateError):
            flow.run(self.req, self.progress)
        self.invoke.assert_not_called()

    def test_lost_does_not_replay(self):
        self.invoke.side_effect = OSError("interrupted")
        with self.assertRaises(OSError):
            flow.run(self.req, self.progress)
        self.invoke.assert_called_once()

    def test_invalid_receipts(self):
        for bad in [
            dict(mode="PREVIEW"),
            dict(name="other"),
            dict(result="QUOTED"),
            dict(processId=8),
            dict(modifier="CTRL"),
            dict(source="other"),
            dict(batch=dict(self.batch, sourceRow=5)),
            dict(batch=dict(self.batch, unitIndex=2)),
            dict(batch=dict(self.batch, inventoryColumn=4)),
        ]:
            with patch.dict(self.sale, bad), self.assertRaises(flow.StateError):
                flow.run(self.req, self.progress)

    def test_stage_sources_current(self):
        subprocess.run(
            [sys.executable, str(RULE / "Tools/stash_sale/build.py"), "--check"],
            check=True,
        )

    def test_full_bag_limits(self):
        self.req.update(
            requireFullBag=True,
            items=[
                dict(
                    tabIndex=1,
                    itemName=str(i),
                    quantity=1,
                    fingerprint="a" * 64,
                    origin=dict(
                        row=1 if i < 6 else 4,
                        column=1 + 2 * (i % 6),
                        width=2,
                        height=3 if i < 6 else 2,
                    ),
                )
                for i in range(12)
            ],
        )
        self.assertEqual(len(flow.batches(self.req)[1]), 12)
        self.req["items"].pop()
        with self.assertRaises(flow.StateError):
            flow.batches(self.req)

    def test_private_stages_are_shared_verbatim(self):
        import runpy

        builder = runpy.run_path(str(RULE / "Tools/stash_sale/build.py"))
        generated = builder["build"]()["main.star"]
        names = set()
        for stage in ("stash-withdraw", "backpack-audit", "vendor-sale"):
            path = RULE / "Actions" / stage / "main.star"
            definitions = builder["definitions"](path, names)
            self.assertTrue(path.read_text().startswith(definitions))
            self.assertIn(definitions, generated)
            with self.assertRaisesRegex(ValueError, "duplicate definition"):
                builder["definitions"](path, names)
        for stage in ("open-stash", "select-stash-tab", "close-panel", "vendor-trade"):
            self.assertIn(f'action.call(id="poe2/{stage}"', generated)
        self.assertEqual(generated.count("def main(ctx):"), 1)

    def interrupt(self, case):
        self.req["items"] = [
            dict(tabIndex=2, itemName="甲", quantity=1),
            dict(tabIndex=3, itemName="乙", quantity=1),
            dict(tabIndex=2, itemName="丙", quantity=2),
        ]
        batches = [
            self.batch,
            dict(
                self.batch, saleIndex=2, itemIndex=3, sourceColumn=2, inventoryColumn=4
            ),
            dict(
                self.batch,
                saleIndex=3,
                itemIndex=3,
                unitIndex=2,
                sourceColumn=3,
                inventoryColumn=2,
            ),
            dict(self.batch, saleIndex=4, itemIndex=2, tabIndex=3, inventoryColumn=3),
        ]
        rows = events(batches)
        version = self.frame["rule"]

        def fail(action, args, *, on_accepted, on_terminal, on_event, **kwargs):
            on_accepted("act_one", 0, version)
            if case != "before-watch":
                for row in rows[:-1]:
                    on_event(row, "act_one")
            if case == "confirmed":
                on_event(rows[-1], "act_one")
                on_terminal("act_one", "FAILED")
            raise OSError("lost contact")

        self.invoke.side_effect = fail
        stream = flow.transfer.stream
        report = dict(
            invocationId="act_one",
            ruleId=stream.RULE,
            actionId=flow.ACTION,
            ruleVersion=version,
            runtime=stream.RUNTIME,
            state="FAILED",
        )
        if case == "changed":
            report["ruleVersion"] = {"generation": "c" * 64}
        if case == "active":
            report["state"] = "RUNNING"
        history = [dict(row) for row in rows]
        if case == "conflict":
            history[-2]["eventId"] = "other"
            history[-1]["causationId"] = "other"
        if case == "gap":
            del history[-2]
        if case == "wrong-terminal":
            history[-1]["type"] = "action.completed"
        if case == "truncated":
            history.pop()
        with (
            patch.object(stream, "connection", return_value=(None, "fixture")),
            patch.object(stream.agent, "request") as http,
            patch.object(stream.agent, "read_json", return_value=report),
        ):
            http.return_value.__enter__.return_value = [json.dumps(e) for e in history]
            if case in ("unavailable", "before-watch"):
                http.side_effect = OSError("history unavailable")
            with self.assertRaisesRegex(OSError, "lost contact"):
                flow.run(self.req, self.progress)
            self.invoke.assert_called_once()
            for call in http.call_args_list:
                self.assertEqual(call.args[1], "GET")
                self.assertTrue(
                    call.args[2].startswith("fixture/v1/action-invocations/act_one")
                )
            if case == "confirmed":
                http.assert_not_called()
            if case == "recovered":
                self.assertEqual(http.call_count, 2)
                self.assertTrue(http.call_args.args[2].endswith("/events?after=0"))
        return self.progress.summary()

    def test_burst_progress_preserves_all_pending_and_checks_order(self):
        ref = "act_one"
        group = [dict(self.batch, saleIndex=i, itemIndex=i, sourceColumn=i, inventoryColumn=i)
                 for i in range(1, 4)]
        p = self.progress
        p.plan(group)
        p.accepted(ref, 0, {"generation": "b"*64})
        rows = events(group,completed=True)

        def send(phase, i):
            row = next(e for e in rows if e["payload"].get("phase")==phase
                       and e["payload"]["batch"]["saleIndex"]==i)
            p(dict(row, sequence=p.cursor+1),ref)

        for begin, end in (("QUICK_CLICK", "ITEM_VERIFIED"), ("SALE_PENDING", "SOLD")):
            with self.assertRaises(flow.StateError):
                send(begin, 2)
            for i in range(1, 4):
                send(begin, i)
            self.assertEqual(len(p.summary()["pendingItems"]), 3)
            with self.assertRaises(flow.StateError):
                send(end, 2)
            for i in range(1, 4):
                send(end, i)
                self.assertEqual(len(p.summary()["pendingItems"]), 3-i)
        p.confirmed(ref, "COMPLETED")
        self.assertIsNone(p.summary()["pending"])

    def test_verified_history_after_interruption(self):
        for case in ("confirmed", "recovered"):
            with self.subTest(case=case):
                self.invoke.reset_mock()
                self.progress = flow.Progress(quiet=True)
                data = self.interrupt(case)
                self.assertEqual(data["terminal"], "FAILED")
                self.assertEqual(data["invocationId"], "act_one")
                units = data["units"]
                self.assertEqual(
                    [u["sale"] for u in units],
                    ["SOLD", "PENDING", "NOT_ATTEMPTED", "NOT_ATTEMPTED"],
                )
                self.assertTrue(all(u["withdrawal"] == "VERIFIED" for u in units))
                self.assertEqual([u["batch"]["itemIndex"] for u in units], [1, 3, 3, 2])
                self.assertEqual([u["batch"]["unitIndex"] for u in units], [1, 1, 2, 1])
                self.assertEqual(data["pending"]["batch"], units[1]["batch"])
                self.assertNotIn("itemName", json.dumps(data))
                self.assertNotIn("fingerprint", json.dumps(data))

    def test_unknown_after_loss_or_conflicting_history(self):
        for case in (
            "unavailable",
            "changed",
            "active",
            "gap",
            "truncated",
            "conflict",
            "wrong-terminal",
        ):
            with self.subTest(case=case):
                self.invoke.reset_mock()
                self.progress = flow.Progress(quiet=True)
                data = self.interrupt(case)
                self.assertIsNone(data["terminal"])
                self.assertTrue(data["recovery"])
                self.assertEqual(
                    [u["sale"] for u in data["units"]],
                    ["SOLD", "PENDING", "UNKNOWN", "UNKNOWN"],
                )

    def test_lost_before_watch_keeps_identity(self):
        data = self.interrupt("before-watch")
        self.assertEqual(data["invocationId"], "act_one")
        self.assertEqual(data["cursor"], 0)
        self.assertTrue(
            all(u["withdrawal"] == u["sale"] == "UNKNOWN" for u in data["units"])
        )

    def test_cancelled_mid_withdrawal(self):
        self.progress.plan([self.batch, dict(self.batch, saleIndex=2, itemIndex=2)])
        self.progress.accepted("act_one", 0, self.frame["rule"])
        for event in events([self.batch])[:3]:
            self.progress(event, "act_one")
        self.progress.confirmed("act_one", "CANCELLED")
        first, second = self.progress.summary()["units"]
        self.assertEqual(first["withdrawal"], "PENDING")
        self.assertEqual(second["withdrawal"], "NOT_ATTEMPTED")
        self.assertEqual(first["sale"], "NOT_ATTEMPTED")

    def test_reject_wrong_unit_missing_intent_and_mismatched_destination(self):
        for fault in ("wrong-unit", "missing-intent", "wrong-cell", "wrong-origin"):
            with self.subTest(fault=fault):
                progress = flow.Progress(quiet=True)
                progress.plan([dict(self.batch, origin=dict(row=2, column=1))])
                progress.accepted("act_one", 0, self.frame["rule"])
                rows = events([self.batch], completed=True)
                if fault == "missing-intent":
                    del rows[-3]
                else:
                    payload = rows[-2]["payload"]
                    overrides = {
                        "wrong-unit": {"unitIndex": 2},
                        "wrong-cell": {"inventoryColumn": 2},
                        "wrong-origin": {"sourceRow": 3},
                    }
                    payload["batch"] = dict(self.batch, **overrides[fault])
                with self.assertRaises(flow.StateError):
                    for row in rows:
                        progress(row, "act_one")
                self.assertNotEqual(progress.summary()["units"][0]["sale"], "SOLD")
