"""Contract tests. No desktop, models, credentials or network needed."""

import json
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import Mock

from PIL import Image, ImageDraw

from .loop import Controller
from .models import ESCAPE, Models, tool_spec, validate
from .ppocr import Match, unique
from .runtime import Stop
from .view import SCREEN, View, check_poi, grid, markers, scale
from .windows import Frame, Windows


LABEL = dict(tool="click_text", text="Continue", poi=[7, 9, 9, 11], target="advance")
HIT = Match("Continue", View(1506, 1152, 1589, 1184), 0.94, 0.98)
FINISH = dict(tool="finish", target="visible proof")


def proposal(*options, turn=1):
    return dict(view=turn, observation="obs", candidates=list(options))


class Geometry(unittest.TestCase):
    def test_odd_display_partitions_exactly(self):
        for w, h in [(2560, 1440), (1365, 767), (3440, 1440), (1080, 1920)]:
            self.assertEqual(View.region((w, h), SCREEN).bounds(), (0, 0, w, h))
            area = 0
            for r in range(1, 13):
                for c in range(1, 13):
                    part = View.region((w, h), [c, r, c, r])
                    self.assertEqual(part.left, (c - 1) * w // 12)
                    self.assertEqual(part.top, (r - 1) * h // 12)
                    self.assertEqual(part.right, c * w // 12)
                    self.assertEqual(part.bottom, r * h // 12)
                    area += part.width * part.height
            self.assertEqual(area, w * h)

    def test_native_grid_and_icon_are_different_units(self):
        size = (2560, 1440)
        full = View.region(size, SCREEN)
        area = View.region(size, [7, 9, 9, 11])
        self.assertEqual(area.bounds(), (1280, 960, 1920, 1320))
        self.assertEqual(area.point(0, 0), (1280, 960))
        self.assertEqual(area.point(1000, 1000), (1919, 1319))
        self.assertEqual(area.project((1919, 1319), (1536, 864)), (1535, 863))
        self.assertNotEqual(full.point(500, 500), area.point(500, 500))
        with self.assertRaisesRegex(Stop, "OUTSIDE_VIEW"):
            area.project((1920, 1320), (1536, 864))

    def test_no_clamping_or_out_of_view(self):
        for poi in [
            [0, 1, 2, 3],
            [13, 2, 13, 3],
            [2, 1, 1, 5],
            [1, 9, 4, 5],
            [True, 1, 2, 2],
            [1, 1.5, 2, 2],
            [1, 2, 3],
            None,
            "abcd",
        ]:
            with self.subTest(poi=poi), self.assertRaisesRegex(Stop, "INVALID_POI"):
                check_poi(poi)
        with self.assertRaisesRegex(Stop, "INVALID_POI"):
            check_poi([1, 1, 4, 4], [2, 2, 6, 6])

    def test_wire_overlay_never_mutates_ocr_source(self):
        for w, h in ((1280, 720), (1536, 865)):
            im = Image.new("RGB", (w, h))
            marked = markers(im, {"C0": dict(tool="click", x=500, y=653), "C1": LABEL})
            self.assertEqual(
                marked.getpixel((scale(500, w), scale(653, h))), (255, 0, 255)
            )
            self.assertEqual(marked.getpixel((6 * w // 12, 8 * h // 12)), (255, 215, 0))
            self.assertEqual(grid(im).size, (w, h))
            self.assertIsNone(im.getbbox())
        for x in [-1, 1001, True, 0.1, "0"]:
            with self.assertRaises(ValueError):
                scale(x, 2560)


class Proposals(unittest.TestCase):
    def test_invalid_inputs(self):
        for c in [
            dict(tool="press", key="Enter"),
            dict(tool="click", x=-1, y=120),
            dict(tool="click", x=True, y=2),
            dict(tool="wait", x=50),
            dict(tool="shell"),
            dict(tool="inspect", poi=SCREEN),
            dict(LABEL, text=""),
            dict(LABEL, poi=None),
            dict(LABEL, x=10, y=50),
            dict(LABEL, provider="other"),
            dict(LABEL, text="wrong\nline"),
        ]:
            with self.subTest(c=c), self.assertRaises(Stop):
                validate(
                    proposal(dict(c, target="test")), 1, ["Escape"], text_enabled=True
                )
        with self.assertRaisesRegex(Stop, "INVALID_PROPOSAL_VIEW"):
            validate(proposal(LABEL), 2, [], text_enabled=True)

    def test_text_capability_and_crop(self):
        def allowed(flag):
            return tool_spec([], flag)["parameters"]["properties"]["candidates"][
                "items"
            ]["properties"]["tool"]["enum"]

        self.assertIn("click_text", allowed(True))
        self.assertNotIn("click_text", allowed(False))
        with self.assertRaisesRegex(Stop, "INVALID_TEXT_TARGET"):
            validate(proposal(LABEL), 1, [])
        with self.assertRaisesRegex(Stop, "INVALID_POI"):
            validate(proposal(LABEL), 1, [], [8, 9, 10, 11], True)
        self.assertEqual(
            validate(proposal(LABEL), 1, [], [6, 8, 11, 12], True), {"C0": LABEL}
        )

    def test_only_unique_exact_and_confident_match(self):
        roi = View.region((2560, 1440), LABEL["poi"])
        self.assertEqual(unique([HIT], HIT.text, roi).center, (1547, 1168))
        for lines, code in [
            ([], "TEXT_NOT_FOUND"),
            ([Match("Continue...", HIT.box, 1, 1)], "TEXT_NOT_FOUND"),
            ([HIT, HIT], "TEXT_AMBIGUOUS"),
            ([Match(HIT.text, HIT.box, 1, 0.8)], "TEXT_LOW_CONFIDENCE"),
            ([Match(HIT.text, View(1280, 1100, 1320, 1200), 1, 1)], "TEXT_CLIPPED"),
        ]:
            with self.subTest(code=code), self.assertRaisesRegex(Stop, code) as failure:
                unique(lines, HIT.text, roi)
            self.assertEqual(failure.exception.state, "ESCALATED")


class Loop(unittest.TestCase):
    def setUp(self):
        self.run, self.windows, self.models, self.ocr = Mock(), Mock(), Mock(), Mock()
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.run.path = Path(directory.name)
        self.frame = Frame(Image.new("RGB", (2560, 1440)), "start", time.monotonic())
        ImageDraw.Draw(self.frame.image).text((1508, 1156), "Continue", fill="white")
        self.after = Frame(self.frame.image, "after", time.monotonic())
        self.windows.capture.return_value = self.after
        self.models.verify.return_value = dict(scope=1, evidence=1)
        self.ocr.resolve.return_value = HIT
        self.ctrl = Controller(
            self.run, self.windows, self.models, "apply", 5, 2, ocr=self.ocr
        )

    def steps(self, *cs):
        self.models.propose.side_effect = [({"C0": c}, "obs") for c in cs]
        self.models.select.return_value = "C0"

    def test_handoff_no_input_no_ocr(self):
        self.steps(LABEL)
        self.models.select.return_value = ESCAPE
        with self.assertRaisesRegex(Stop, "MODEL_HANDOFF"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()
        self.ocr.resolve.assert_not_called()

    def test_harness_guidance_gets_fresh_view(self):
        self.steps(LABEL, LABEL)
        self.models.select.side_effect = [ESCAPE, "C0"]
        self.ctrl.handoff = Mock(return_value="check current screen")
        self.ctrl.mode = "preview"
        with self.assertRaisesRegex(Stop, "NO_INPUT"):
            self.ctrl.execute(self.frame)
        self.ocr.resolve.assert_called_once_with(self.after, LABEL, 2, "selected")
        self.assertEqual(
            self.models.propose.call_args.args[2]["guidance"], "check current screen"
        )
        self.windows.dispatch.assert_not_called()

    def test_only_selected_text_is_resolved_after_decision(self):
        order = Mock()
        order.attach_mock(self.models, "model")
        order.attach_mock(self.ocr, "ocr")
        self.ctrl.mode = "preview"
        self.models.propose.return_value = (
            {"C0": dict(LABEL, text="Cancel"), "C1": LABEL},
            "obs",
        )
        self.models.select.return_value = "C1"
        with self.assertRaisesRegex(Stop, "NO_INPUT"):
            self.ctrl.execute(self.frame)
        self.assertEqual(
            [m[0] for m in order.mock_calls],
            ["model.propose", "model.select", "ocr.resolve"],
        )
        self.ocr.resolve.assert_called_once_with(self.frame, LABEL, 1, "selected")
        self.assertTrue((self.run.path / "target-1.png").is_file())
        self.windows.dispatch.assert_not_called()
        self.windows.idle.assert_not_called()

    def test_an_icon_after_zoom_is_relative_to_view(self):
        self.steps(
            dict(tool="inspect", poi=LABEL["poi"], target="zoom"),
            dict(tool="click", x=500, y=500, target="icon"),
            FINISH,
        )
        self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_called_once_with(
            self.frame, "click", (1600, 1140), None, None
        )
        self.assertEqual(self.windows.capture.call_count, 2)
        self.assertEqual(self.models.verify.call_count, 2)
        self.ocr.resolve.assert_not_called()

    def test_text_after_zoom_is_still_absolute(self):
        self.steps(
            dict(tool="inspect", poi=[6, 8, 11, 12], target="zoom"), LABEL, FINISH
        )
        self.ctrl.execute(self.frame)
        args = self.windows.dispatch.call_args.args
        self.assertEqual(args[:4], (self.frame, "click", (1547, 1168), None))
        args[4](self.after)
        self.ocr.resolve.assert_called_with(self.after, LABEL, 2, "preflight")
        self.models.verify.assert_called_once()
        self.assertEqual(self.models.propose.call_args.args[2]["visible_cells"], SCREEN)

    def test_moved_text_does_not_retarget(self):
        self.steps(LABEL)
        self.ocr.resolve.side_effect = [
            HIT,
            Match(HIT.text, View(1606, 1152, 1689, 1184), 0.96, 0.99),
        ]
        self.windows.dispatch.side_effect = lambda *args: args[-1](self.after)
        with self.assertRaisesRegex(Stop, "TEXT_MOVED"):
            self.ctrl.execute(self.frame)
        self.windows.capture.assert_not_called()

    def test_preflight_distinguishes_lighting_from_replacement(self):
        _, verify = self.ctrl.text_target(self.frame, LABEL, 1)
        brighter = self.frame.image.copy()
        ImageDraw.Draw(brighter).rectangle((1490, 1140, 1610, 1190), fill=(40, 40, 90))
        ImageDraw.Draw(brighter).text((1508, 1156), "Continue", fill="white")
        verify(Frame(brighter, "lighting", time.monotonic()))
        # A stale OCR result by itself cannot approve a different visible label.
        ImageDraw.Draw(brighter).rectangle((1490, 1140, 1610, 1190), fill=(40, 40, 90))
        ImageDraw.Draw(brighter).text((1508, 1156), "Delete", fill="white")
        with self.assertRaisesRegex(Stop, "TEXT_CHANGED"):
            verify(Frame(brighter, "different", time.monotonic()))

    def test_icon_still_uses_local_pixel_veto(self):
        fresh = self.frame.image.copy()
        ImageDraw.Draw(fresh).rectangle((1490, 1140, 1610, 1190), fill=(40, 40, 90))
        self.windows.capture.return_value = Frame(fresh, "different", time.monotonic())
        self.windows.run = self.run
        with self.assertRaisesRegex(Stop, "STALE_PROPOSAL"):
            Windows.dispatch(self.windows, self.frame, "click", HIT.center, None)
        self.windows.invoke.assert_not_called()

    def test_no_coordinate_fallback_on_ocr_error(self):
        self.steps(LABEL, dict(tool="click", x=500, y=500, target="approximate"))
        self.ocr.resolve.side_effect = Stop("TEXT_NOT_FOUND", "ESCALATED")
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            self.ctrl.execute(self.frame)
        self.models.propose.assert_called_once()
        self.windows.dispatch.assert_not_called()

    def test_no_unapproved_input(self):
        self.steps(LABEL)
        self.ctrl.mode = "review"
        self.ctrl.review = Mock(return_value=False)
        with self.assertRaisesRegex(Stop, "REVIEW_DECLINED"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()

    def test_finish_requires_independent_evidence(self):
        self.steps(FINISH)
        with self.assertRaisesRegex(Stop, "MISSING_PROOF"):
            self.ctrl.execute(self.frame)
        self.steps(LABEL, FINISH)
        self.models.verify.return_value = dict(scope=1, evidence=0.4)
        with self.assertRaisesRegex(Stop, "UNVERIFIED_GOAL"):
            self.ctrl.execute(self.frame)
        self.assertEqual(self.windows.capture.call_count, 2)

    def test_preflight_veto_precedes_host_input(self):
        self.windows.capture.return_value = self.after
        self.windows.run = self.run
        veto = Mock(side_effect=Stop("TEXT_MOVED", "ESCALATED"))
        with self.assertRaisesRegex(Stop, "TEXT_MOVED"):
            Windows.dispatch(self.windows, self.frame, "click", HIT.center, None, veto)
        self.windows.invoke.assert_not_called()


class Protocol(unittest.TestCase):
    def test_send_goal_once_and_keep_bounded_frames(self):
        m = Models.__new__(Models)
        m.goal = "go"
        m.keys = []
        m.frames = []
        m.call = None
        m.text_enabled = True
        m.tokens = 0
        m.limit = 10000
        m.run = Mock()
        m.send = Mock()

        def answer(kind):
            if kind == "conversation.item.deleted":
                return dict(item_id="frame_2")
            call = dict(
                type="function_call",
                status="completed",
                name="propose",
                call_id="fn" + str(turn),
                arguments=json.dumps(proposal(LABEL, turn=turn)),
            )
            return dict(
                response=dict(
                    status="completed", output=[call], usage={"total_tokens": 100}
                )
            )

        m.receive = answer
        for turn in range(1, 5):
            m.propose(
                Image.new("RGB", (240, 144)), turn, dict(visible_cells=SCREEN), {}
            )
        messages = [
            call.kwargs["item"]
            for call in m.send.call_args_list
            if call.args[0] == "conversation.item.create"
            and call.kwargs["item"]["type"] == "message"
        ]
        self.assertEqual(
            [json.loads(x["content"][0]["text"]).get("goal") for x in messages],
            ["go", None, None, None],
        )
        self.assertEqual(m.frames, ["frame_1", "frame_3", "frame_4"])
        self.assertEqual(m.tokens, 400)

    def test_decisions_cannot_invent_a_choice(self):
        m = Models.__new__(Models)
        m.run = Mock()
        m.run.check.return_value = 1
        m.http = Mock()
        m.text_enabled = True
        m.goal = "goal"
        m.tokens = 0
        m.limit = 100
        m.http.post.return_value.status_code = 200
        m.http.post.return_value.json.return_value = dict(
            usage=dict(total_tokens=8),
            answers=[dict(type="choice", name="next", choice="C8")],
        )
        with tempfile.TemporaryDirectory() as path:
            m.run.path = Path(path)
            with self.assertRaisesRegex(Stop, "UNKNOWN_CHOICE"):
                m.select(
                    Image.new("RGB", (240, 144)),
                    1,
                    {"C0": LABEL},
                    dict(visible_cells=SCREEN),
                )
        self.assertEqual(
            m.http.post.call_args.kwargs["json"]["questions"][0]["choices"],
            [dict(value="C0"), dict(value=ESCAPE)],
        )


if __name__ == "__main__":
    unittest.main()
