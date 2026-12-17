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
