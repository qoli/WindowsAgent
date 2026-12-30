"""Synthetic personal stash boards and stream history. No Windows or player data."""

import hashlib
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
RULE = ROOT / "Rules/PathOfExileSteam.exe"
sys.path[:0] = [
    str(RULE / "Skills/poe2-stash-swap/scripts"),
    str(RULE / "Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]

import poe2_swap as live  # noqa: E402
import stash_plan as sp  # noqa: E402


def piece(name, x, y, w=1, h=1):
    return dict(
        name=name,
        column=x,
        row=y,
        width=w,
        height=h,
        fingerprint=hashlib.sha256(name.encode()).hexdigest(),
    )


GEN = "b" * 64
VERSION = dict(generation=GEN, packageSha256="a" * 64)
AT = "2026-01-01T00:00:01Z"


def review(items, layout="NORMAL", ref="act_source", stamp=AT):
    return dict(
        state="COMPLETED",
        actionId="poe2/stash-withdraw",
        ruleId=RULE.name,
        runtime=live.stream.RUNTIME,
        ruleVersion=VERSION.copy(),
        invocationId=ref,
        output=dict(
            items=items,
            unresolved=[],
            result="COMPLETE",
            mode="REVIEW",
            layout=layout,
            processId=5,
            tabIndex=2,
            tabCount=9,
            verifiedAt=stamp,
            schemaVersion=1,
            source="resident-wgc",
        ),
    )


def example():
    return dict(
        snapshot=review([piece("舊 腰帶", 1, 1, 2), piece("B", 3, 1, 2)]),
        tabIndex=2,
        moves=["舊 腰帶@1,1 to 3,1"],
    )


def submit():
    req = example()
    req.update(
        planId=sp.plan(req)[0]["planId"],
        confirmation="MOVE_WITHIN_STASH",
        modifier="CTRL",
        capture=dict(
            foreground=dict(process_id=5, executable_name=RULE.name),
            rule=dict(
                id=RULE.name,
                status="matched",
                generation=GEN,
                schemaVersion=7,
                actions={"url": f"/v3/rules/{RULE.name}/actions"},
            ),
            profile="native-png",
            width=2560,
            height=1440,
            created_at="2026-01-01T00:00:02Z",
        ),
    )
    return req


class Layout(unittest.TestCase):
    def test_swap_and_recheck(self):
        req = example()
        p = sp.run("plan", req)
        self.assertEqual(len(p["steps"]), 3)
        self.assertEqual(p["steps"][0]["toColumn"], 5)
        self.assertEqual(p["before"], p["after"])
        self.assertEqual(p["changes"][1]["to"], [1, 1])
        good = review(
            [piece("舊 腰帶", 3, 1, 2), piece("B", 1, 1, 2)],
            ref="act_review",
            stamp="2026-01-01T00:01:01Z",
        )
        req.update(planId=p["planId"], review=good)
        self.assertEqual(sp.run("verify", req)["result"], "MATCHED")
        good["output"]["items"] = example()["snapshot"]["output"]["items"]
        with self.assertRaisesRegex(sp.StateError, "MISMATCH"):
            sp.run("verify", req)
        with self.assertRaisesRegex(sp.StateError, "IDENTITY"):
            sp.run("verify", dict(req, review=example()["snapshot"]))

    def test_quads_and_chain(self):
        items = [piece("B", 23, 21, 2, 4), piece("B", 1, 2, 2, 4)]
        p = sp.run(
            "plan",
            dict(
                snapshot=review(items, "QUAD"),
                tabIndex=2,
                moves=["B@23,21 to 1,2", "B@1,2 to 21,20"],
            ),
        )
        self.assertEqual(len(p["after"]), 576)
        self.assertEqual(
            [(s["row"], s["column"]) for s in p["steps"]], [(2, 1), (21, 23)]
        )
        self.assertEqual(p["freeCells"], 560)
        self.assertEqual(p["after"][(20 - 1) * 24 + 20 : 19 * 24 + 22], "OO")

    def test_stage_self_overlap_cycle_and_noop(self):
        p = sp.run("plan", dict(example(), moves=["舊 腰帶@1,1 to 1,1"]))
        self.assertEqual((p["result"], p["steps"]), ("UNCHANGED", []))
        self.assertEqual(
            len(sp.run("plan", dict(example(), moves=["B@3,1 to 4,1"]))["steps"]), 2
        )
        many = [piece("a", 1, 1), piece("b", 2, 1), piece("c", 3, 1)]
        p = sp.run(
            "plan",
            dict(
                snapshot=review(many),
                tabIndex=2,
                moves=["c@3,1 to 1,1", "a@1,1 to 2,1", "b@2,1 to 3,1"],
            ),
        )
        self.assertEqual(len(p["steps"]), 4)

    def test_full_and_unequal(self):
        all_cells = [piece(str(i), i % 12 + 1, i // 12 + 1) for i in range(144)]
        with self.assertRaisesRegex(sp.StateError, "NO_ROUTE"):
            sp.run(
                "plan",
                dict(example(), snapshot=review(all_cells), moves=["0@1,1 to 2,1"]),
            )
        m = [piece("a", 1, 1, 2, 4), piece("b", 5, 1)]
        p = sp.run("plan", dict(example(), snapshot=review(m), moves=["a@1,1 to 5,1"]))
        self.assertEqual(len(p["steps"]), 3)
        with self.assertRaisesRegex(sp.StateError, "OVERLAP"):
            sp.run(
                "plan",
                dict(
                    example(),
                    snapshot=review(m + [piece("c", 6, 2)]),
                    moves=["a@1,1 to 5,1"],
                ),
            )

    def test_clear(self):
        zone = dict(x=7, y=1, width=6, height=12)
        items = [piece("A", x, y, 2) for y in range(1, 13) for x in (1, 3, 7)]
        req = dict(snapshot=review(items), tabIndex=2, clear=zone)
        p = sp.run("plan", req)
        self.assertEqual((len(p["steps"]), p["after"]), (12, "OOOOOOEEEEEE" * 12))
        items.append(piece("c", 10, 1))
        with self.assertRaisesRegex(sp.StateError, "CAPACITY") as caught:
            sp.run("plan", req)
        self.assertEqual(caught.exception.detail["shortfall"], 1)
        self.assertEqual(caught.exception.detail["availableFreeCells"], 24)
        self.assertEqual(caught.exception.detail["requiredFreeCells"], 25)

    def test_clear_uses_vacated_edge_only_after_release(self):
        # B straddles the zone. The only safe solution is to place the belt
        # first, then move the small item into B's freed left-hand cell.
        fixed = [
            piece("fixed", x, y)
            for y in range(1, 13)
            for x in range(1, 7)
            if (x, y) not in ((1, 1), (2, 1), (6, 12))
        ]
        items = fixed + [piece("B", 6, 12, 2), piece("C", 9, 1)]
        req = dict(
            snapshot=review(items), tabIndex=2, clear=dict(x=7, y=1, width=6, height=12)
        )
        p = sp.run("plan", req)
        self.assertEqual(
            [(s["toColumn"], s["toRow"]) for s in p["steps"]], [(1, 1), (6, 12)]
        )
        self.assertEqual(p["after"], "OOOOOOEEEEEE" * 12)

    def test_clear_self_overlap_needs_a_vacancy(self):
        items = [piece("B", 6, 1, 2)] + [
            piece("fixed", x, y)
            for y in range(1, 13)
            for x in range(1, 7)
            if (x, y) not in ((5, 1), (6, 1))
        ]
        req = dict(
            snapshot=review(items), tabIndex=2, clear=dict(x=7, y=1, width=6, height=12)
        )
        plan = sp.run("plan", req)
        self.assertEqual(len(plan["steps"]), 2)
        self.assertEqual(plan["changes"], [{"name": "B", "from": [6, 1], "to": [5, 1]}])
        self.assertEqual(plan["after"], "OOOOOOEEEEEE" * 12)

    def test_source_validation(self):
        for command in [
            "B@0,1 to 1,2",
            "A@3,1 to 1,2",
            "B@4,1 to 4,2",
            "B@3,1 to 12,5",
            "B@3,1 to 2,1",
            "B@3,1 to 1,1\n",
            "B@3,1 to 1,1;",
        ]:
            with self.subTest(command=command), self.assertRaises(sp.StateError):
                sp.run("plan", dict(example(), moves=[command]))
        for change in [
            dict(unresolved=[{}]),
            dict(result="PARTIAL"),
            dict(layout="CURRENCY"),
            dict(stashKind="GUILD"),
            dict(tabIndex=4),
            dict(mode="WITHDRAW"),
            dict(items=[piece("A", 1, 1, 2), piece("B", 2, 1)]),
            dict(items=[piece("B", True, 1)]),
        ]:
            req = example()
            req["snapshot"]["output"].update(change)
            with self.assertRaises(sp.StateError):
                sp.run("plan", req)

    def test_snapshot_and_checkpoint(self):
        req = example()
        page = dict(
            index=2,
            slotsChecked=144,
            items=req["snapshot"]["output"]["items"],
            verifiedAt=AT,
            layout="NORMAL",
            result="COMPLETE",
            unresolved=[],
        )
        proof = dict(
            verifiedAt=AT,
            generation=GEN,
            invocationId="act_source",
            sha256=sp.digest(page),
        )
        cp = dict(
            format=1,
            pid=5,
            count=9,
            generation=GEN,
            invocationId="act_source",
            states={"2": "COMPLETE"},
            pages={"2": page},
            provenance={"2": proof},
        )
        snapshot = dict(
            tabs=[dict(index=1), page] + [dict(index=i) for i in range(3, 10)],
            tabCount=9,
            ruleVersion=VERSION,
            source="resident-wgc",
            processId=5,
            result="PARTIAL",
            schemaVersion=1,
            invocationId="act_source",
            pageProvenance={"2": proof},
        )
        expected = sp.run("plan", req)
        for source in (dict(checkpoint=cp), snapshot):
            self.assertEqual(sp.run("plan", dict(req, snapshot=source)), expected)
        proof["sha256"] = "a" * 64
        with self.assertRaisesRegex(sp.StateError, "PROVENANCE"):
            sp.run("plan", dict(req, snapshot=snapshot))

    def test_cli_offline(self):
        for data, ok in [
            (json.dumps(example()), True),
            ('{"tabIndex":1,"tabIndex":2}', False),
        ]:
            cmd = subprocess.run(
                [str(RULE / "Tools/harness.sh"), "stash-swap", "plan"],
                input=data,
                env={**os.environ, "WINDOWS_AGENT_PC_ENV": "/does/not/exist"},
                capture_output=True,
                text=True,
                timeout=10,
            )
            self.assertEqual(cmd.returncode == 0, ok, cmd.stderr)
            self.assertEqual(
                json.loads(cmd.stdout)["result"]
                if ok
                else json.loads(cmd.stderr)["code"],
                "PLANNED" if ok else "DUPLICATE_FIELD",
            )


class Streaming(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        patcher = patch.object(live, "state_root", return_value=Path(tmp.name))
        patcher.start()
        self.addCleanup(patcher.stop)
        self.req = submit()
        self.preview, _, self.grids = sp.plan(self.req)
        self.path = live.receipt(self.preview["page"])
        self.ref = "act_swap"

    def feed(self, progress, count=15, change=None):
        for j in range(count):
            i, k = divmod(j, 5)
            done = i + int(k == 4)
            p = dict(
                step=i + 1,
                phase=live.PHASES[k],
                completed=done,
                cursor=live.HAND[k],
                occupancy=self.grids[done],
                move=self.preview["steps"][i],
                tabIndex=2,
                capturedAt=f"2026-01-01T00:00:{3 + j:02d}Z",
            )
            if j == count - 1 and change:
                p.update(change)
            progress(
                dict(sequence=12 + j, type="action.poe2.stash-swap", payload=p),
                self.ref,
            )

    def invoke(self, action, inputs, *, reviewed_rule, on_accepted, on_event):
        self.assertEqual(action, "poe2/stash-swap")
        self.assertEqual(inputs["expectedProcessId"], 5)
        self.assertEqual(inputs["steps"], self.preview["steps"])
        self.assertNotIn("snapshot", inputs)
        self.assertEqual(reviewed_rule["generation"], GEN)
        on_accepted(self.ref, 10, VERSION)
        return self.history(action, self.ref, 10, VERSION, on_event)

    def history(self, action, ref, cursor, version, on_event):
        self.assertEqual((ref, cursor, version), (self.ref, 10, VERSION))
        on_event(dict(sequence=11, type="action.started"), self.ref)
        self.feed(on_event)
        on_event(dict(sequence=27, type="action.completed"), self.ref)
        return dict(
            invocationId=self.ref,
            state="COMPLETED",
            ruleVersion=version,
            output=dict(
                result="VERIFIED",
                completed=3,
                processId=5,
                tabIndex=2,
                occupancy=self.grids[-1],
                verifiedAt="2026-01-01T00:00:17Z",
            ),
        )

    def test_apply_once_and_history(self):
        with (
            patch.object(live, "check_catalog"),
            patch.object(live.stream, "invoke", side_effect=self.invoke) as invoke,
        ):
            report = sp.run("apply", self.req)
            self.assertEqual(report["progress"]["completed"], 3)
            self.assertEqual(self.path.stat().st_mode & 0o777, 0o600)
            with self.assertRaisesRegex(sp.StateError, "EVIDENCE_SPENT"):
                sp.run("apply", self.req)
            other = dict(self.req, moves=["B@3,1 to 5,1"])
            other["planId"] = sp.plan(other)[0]["planId"]
            with self.assertRaisesRegex(sp.StateError, "EVIDENCE_SPENT"):
                sp.run("apply", other)
            with patch.object(live.stream, "read_history", side_effect=self.history):
                rec = sp.run("recover", dict(example(), planId=self.req["planId"]))
                self.assertEqual(rec, report)
            invoke.assert_called_once()

    def test_lost_contact_keeps_verified_prefix_and_pending(self):
        def interrupt(action, inputs, *, reviewed_rule, on_accepted, on_event):
            on_accepted(self.ref, 10, VERSION)
            self.feed(on_event, count=8)
            raise OSError("watch closed")

        with (
            patch.object(live, "check_catalog"),
            patch.object(live.stream, "invoke", side_effect=interrupt) as invoke,
        ):
            with self.assertRaisesRegex(sp.StateError, "SWAP_INTERRUPTED") as err:
                sp.run("apply", self.req)
            s = err.exception.detail["progress"]
            self.assertEqual(
                (s["completed"], s["pending"]["step"], s["hand"]), (1, 2, "HELD")
            )
            self.assertEqual((s["cursor"], s["initialCursor"]), (19, 10))
            self.assertEqual(
                json.loads(self.path.read_text().splitlines()[-1])["payload"],
                s["pending"],
            )
            with self.assertRaisesRegex(sp.StateError, "EVIDENCE_SPENT"):
                sp.run("apply", self.req)
            invoke.assert_called_once()

    def test_verify_ties_newer_review_to_completed_stream(self):
        prog = live.Progress(self.preview, self.grids)
        prog.accepted(self.ref, 10, VERSION)
        report = prog.finish(
            self.history(live.ACTION, self.ref, 10, VERSION, prog.event)
        )
        report.update(
            actionId=live.ACTION, runtime=live.stream.RUNTIME, ruleId=RULE.name
        )
        observed = review(
            [piece("舊 腰帶", 3, 1, 2), piece("B", 1, 1, 2)],
            ref="act_review",
            stamp="2026-01-01T00:01:00Z",
        )
        verify = dict(
            example(), planId=self.preview["planId"], execution=report, review=observed
        )
        self.assertEqual(sp.run("verify", verify)["verifiedInvocationId"], self.ref)
        for replacement in [
            None,
            dict(report, state="FAILED"),
            dict(report, invocationId="act_other"),
            dict(report, progress=dict(report["progress"], planId="c" * 64)),
        ]:
            with self.assertRaisesRegex(sp.StateError, "SWAP_EXECUTION_MISMATCH"):
                sp.run("verify", dict(verify, execution=replacement))
        observed["output"]["verifiedAt"] = report["output"]["verifiedAt"]
        with self.assertRaisesRegex(sp.StateError, "SWAP_EXECUTION_MISMATCH"):
            sp.run("verify", verify)

    def test_malformed_progress_cannot_advance_cursor(self):
        for change in [
            dict(step=True),
            dict(completed=False),
            dict(capturedAt=AT),
            dict(move=dict(self.preview["steps"][0], row=True)),
        ]:
            p = live.Progress(self.preview, self.grids)
            p.accepted(self.ref, 10, VERSION)
            with self.assertRaisesRegex(sp.StateError, "SWAP_PHASE"):
                self.feed(p.event, 1, change)
            self.assertEqual((p.summary["cursor"], p.phases), (10, 0))

    def test_contradictions(self):
        for change in [
            dict(occupancy="E" * 144),
            dict(move={}),
            dict(step=8),
            dict(tabIndex=3),
            dict(completed=0),
            dict(cursor="HELD"),
            dict(phase="PICK_PENDING"),
        ]:
            p = live.Progress(self.preview, self.grids)
            p.accepted(self.ref, 10, VERSION)
            with self.assertRaisesRegex(sp.StateError, "SWAP_PHASE"):
                self.feed(p.event, 5, change)
            self.assertEqual(p.summary["completed"], 0)
        p = live.Progress(self.preview, self.grids)
        p.accepted(self.ref, 10, VERSION)
        out = self.history(live.ACTION, self.ref, 10, VERSION, p.event)
        out["output"]["occupancy"] = "E" * 144
        with self.assertRaisesRegex(sp.StateError, "SWAP_RESULT"):
            p.finish(out)

    def test_never_submit_changed_plan_or_stale_context(self):
        with (
            patch.object(live, "check_catalog") as catalog,
            patch.object(live.stream, "invoke") as invoke,
        ):
            for change in [
                dict(confirmation="NO"),
                dict(modifier="ALT"),
                dict(moves=["B@3,1 to 9,1"]),
                dict(steps=[]),
                dict(planId="f" * 64),
            ]:
                with self.assertRaises(sp.StateError):
                    sp.run("apply", dict(self.req, **change))
            for section, key, value in [
                ("rule", "generation", "f" * 64),
                ("foreground", "process_id", 8),
            ]:
                req = submit()
                req["capture"][section][key] = value
                with self.assertRaisesRegex(sp.StateError, "SWAP_CAPTURE_CHANGED"):
                    sp.run("apply", req)
            with self.assertRaisesRegex(sp.StateError, "SWAP_CAPTURE_CHANGED"):
                sp.run(
                    "apply",
                    dict(self.req, capture=dict(self.req["capture"], created_at=AT)),
                )
            catalog.assert_not_called()
            invoke.assert_not_called()
            self.assertFalse(self.path.exists())
