"""Contract tests. No desktop, models, credentials or network needed."""

import json
from pathlib import Path
import string
import tempfile
import time
import unittest
from unittest.mock import Mock, call

from PIL import Image, ImageDraw

from .__main__ import parse_step
from .elements import MODEL
from .keys import literal_key
from .loop import Controller
from .models import ESCAPE, Models, part, tool_spec, validate
from .ppocr import Match, PPOCR, unique
from .runtime import Stop
from .view import View, markers
from .windows import Binding, Frame, Windows


ACTIVATE = dict(tool="activate", target="Continue", poi=[8, 10])
LABEL = dict(tool="click_text", text="Continue", poi=[8, 10], target="advance")
HIT = Match("Continue", View(1506, 1152, 1589, 1184), 0.94, 0.98)
FINISH = dict(tool="finish", target="visible proof")
WAIT = dict(tool="wait", target="loading in progress")
KEY = dict(tool="press_key", key="Escape", target="dismiss")


def proposal(*options, turn=1):
    return dict(view=turn, observation="obs", steps=list(options))


class Geometry(unittest.TestCase):
    def test_search_covers_one_ring_for_every_cell(self):
        for w, h in [(2560, 1440), (1365, 767), (3440, 1440), (1080, 1920)]:
            self.assertEqual(View.full((w, h)).bounds(), (0, 0, w, h))
            for r in range(1, 13):
                for c in range(1, 13):
                    region = View.ocr_region((w, h), [c, r])
                    self.assertEqual(region.left, max(0, (c - 2) * w // 12))
                    self.assertEqual(region.right, min(w, (c + 1) * w // 12))
                    self.assertEqual(region.top, max(0, (r - 2) * h // 12))
                    self.assertEqual(region.bottom, min(h, (r + 1) * h // 12))

    def test_label_across_four_cells_is_resolved_from_any_one(self):
        hit = Match("Continue", View(1226, 714, 1332, 744), 0.97, 0.99)
        for poi in ([6, 6], [6, 7], [7, 6], [7, 7]):
            region = View.ocr_region((2560, 1440), poi)
            self.assertEqual(unique([hit], hit.text, region).center, (1279, 729))
        self.assertEqual(
            View.ocr_region((2560, 1440), [6, 7]).bounds(), (853, 600, 1493, 960)
        )

    def test_native_grid_and_projection(self):
        size = (2560, 1440)
        area = View.ocr_region(size, [8, 10])
        self.assertEqual(area.bounds(), (1280, 960, 1920, 1320))
        self.assertEqual(area.project((1919, 1319), (1536, 864)), (1535, 863))
        with self.assertRaisesRegex(Stop, "OUTSIDE_VIEW"):
            area.project((1920, 1320), (1536, 864))

    def test_invalid_cell_and_old_rectangles_are_rejected(self):
        for poi in [
            [0, 1],
            [13, 2],
            [2, 0],
            [1, 13],
            [True, 1],
            [1, 1.5],
            [],
            [1],
            [1, 2, 3],
            [1, 1, 1, 1],
            [7, 9, 9, 11],
            None,
            "67",
        ]:
            with self.subTest(poi=poi), self.assertRaisesRegex(Stop, "INVALID_POI"):
                View.ocr_region((1200, 1200), poi)

    def test_wire_overlay_never_mutates_ocr_source(self):
        for w, h in ((1280, 720), (1536, 865)):
            im = Image.new("RGB", (w, h))
            marked = markers(im, {"1": LABEL})
            self.assertEqual(marked.getpixel((6 * w // 12, 8 * h // 12)), (255, 215, 0))
            self.assertIsNone(im.getbbox())


class Proposals(unittest.TestCase):
    def test_invalid_inputs(self):
        for c in [
            dict(tool="press", key="Enter"),
            dict(tool="click", x=-1, y=120),
            dict(tool="click", x=True, y=2),
            dict(tool="wait", x=50),
            dict(tool="shell"),
            dict(tool="inspect", poi=[1, 1]),
            dict(LABEL, text=""),
            dict(LABEL, poi=None),
            dict(LABEL, x=10, y=50),
            dict(LABEL, provider="other"),
            dict(LABEL, text="wrong\nline"),
        ]:
            with self.subTest(c=c), self.assertRaises(Stop):
                validate(proposal(dict(c, target="test")), 1)
        with self.assertRaisesRegex(Stop, "INVALID_PROPOSAL_VIEW"):
            validate(proposal(LABEL), 2)

    def test_ordered_steps_without_model_coordinates(self):
        fields = tool_spec(map_enabled=True)["parameters"]["properties"]["steps"]
        self.assertNotIn("maxItems", fields)
        self.assertEqual(
            set(fields["items"]["properties"]),
            {"tool", "key", "target", "map_refresh", "poi"},
        )
        c = dict(tool="activate", target="second blue icon", poi=[6, 7])
        self.assertEqual(validate(proposal(c), 1), [c])
        for data in (
            proposal(c, FINISH),
            proposal(WAIT, KEY),
            proposal(KEY, dict(c, poi=[9, 20])),
            proposal(LABEL),
            proposal(dict(tool="activate", target="icon")),
            proposal(dict(c, poi=[6, 7, 8, 9])),
            proposal(dict(c, poi=[0, 1])),
            proposal(dict(c, type="Image")),
            proposal(dict(c, x=12)),
        ):
            with self.assertRaises(Stop):
                validate(data, 1)

    def test_each_letter_and_digit_is_a_single_key(self):
        for key in string.ascii_letters + string.digits:
            candidate = dict(KEY, key=key)
            self.assertEqual(validate(proposal(candidate), 1), [candidate])
            self.assertEqual(literal_key(key), "Key_" + key.upper())

    def test_keyboard_event_key_contract(self):
        spec = tool_spec()
        field = spec["parameters"]["properties"]["steps"]["items"]["properties"]["key"]
        for description in (field["description"], spec["description"]):
            self.assertIn("W3C KeyboardEvent.key", description)
        names = field["enum"]
        self.assertEqual(len(names), len(set(names)))
        for value in names:
            candidate = dict(KEY, key=value)
            self.assertEqual(validate(proposal(candidate), 1), [candidate])
            self.assertTrue(literal_key(value).startswith("Key_"))
        for key, name in [
            ("Meta", "Win"),
            ("Alt", "LeftAlt"),
            ("Control", "LeftControl"),
            ("Shift", "LeftShift"),
            (" ", "Space"),
            ("-", "Minus"),
            ("Escape", "Escape"),
            ("Enter", "Enter"),
            ("Q", "Q"),
            ("0", "0"),
            ("F24", "F24"),
            ("ArrowDown", "Down"),
            ("PageUp", "PageUp"),
        ]:
            self.assertIn(key, names)
            candidate = dict(KEY, key=key)
            self.assertEqual(validate(proposal(candidate), 1), [candidate])
            self.assertEqual(literal_key(key), "Key_" + name)
        for key in [
            None,
            True,
            "",
            "F25",
            "Win",
            "Windows",
            "Ctrl",
            "LeftAlt",
            "AltLeft",
            "Key_Win",
            "KeyA",
            "esc",
            "enter",
            "Space",
            "f1",
            "Meta+i",
            "Key_",
            "ctrl+c",
            "Win+I",
            "a b",
            "x\n",
            "esc,enter",
            ["esc"],
        ]:
            with self.subTest(key=key), self.assertRaisesRegex(Stop, "INVALID_KEY"):
                validate(proposal(dict(KEY, key=key)), 1)
        for c in (
            dict(KEY, poi=LABEL["poi"]),
            dict(KEY, holdMs=500),
            dict(WAIT, key="enter"),
        ):
            with self.assertRaisesRegex(Stop, "INVALID_ARGUMENTS"):
                validate(proposal(c), 1)

    def test_legacy_tools_and_coordinates_fail_closed(self):
        for tool in (
            "click",
            "hover",
            "inspect",
            "press",
            "overview",
            "map_refresh",
            "ESCALATE",
        ):
            with (
                self.subTest(tool=tool),
                self.assertRaisesRegex(Stop, "INVALID_CANDIDATE"),
            ):
                validate(
                    proposal(dict(tool=tool, target="example")),
                    1,
                    map_enabled=True,
                )
        for c in [
            dict(tool="activate", target="Continue", poi=[8, 10]),
            FINISH,
            WAIT,
            dict(tool="map_select", target="A"),
        ]:
            with self.assertRaisesRegex(Stop, "INVALID_ARGUMENTS"):
                validate(proposal(dict(c, x=5, y=10)), 1, map_enabled=True)

    def test_wait_is_always_available_without_extra_arguments(self):
        self.assertEqual(validate(proposal(WAIT), 1), [WAIT])
        for extra in (dict(seconds=30), dict(poi=LABEL["poi"]), dict(map_refresh=True)):
            with self.assertRaisesRegex(Stop, "INVALID_ARGUMENTS"):
                validate(
                    proposal(dict(WAIT, **extra)),
                    1,
                    map_enabled=True,
                )

    def test_only_unique_and_confident_match(self):
        roi = View.ocr_region((2560, 1440), LABEL["poi"])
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

    def test_only_confident_candidates_compete_for_a_digit(self):
        roi = View.full((712, 537))
        key = Match("7", View(175, 225, 187, 240), 0.878, 0.9998)
        weak = [
            Match("7", View(96, 329, 107, 341), 0.903, 0.827),
            Match("7", View(96, 103, 106, 115), 0.798, 0.8271),
        ]
        for lines in ([key, *weak], [*weak, key]):
            self.assertEqual(unique(lines, "7", roi), key)
        with self.assertRaisesRegex(Stop, "TEXT_LOW_CONFIDENCE"):
            unique(weak, "7", roi)
        with self.assertRaisesRegex(Stop, "TEXT_AMBIGUOUS"):
            unique([key, *weak, Match("7", weak[0].box, 0.9, 0.99)], "7", roi)

    def test_fuzzy_matching_and_guardrails(self):
        roi = View.full((2560, 1440))
        for observed, request in [
            ("Apps, settings, and documents", "Apps, settings and documents"),
            ("Settings", "Setings"),
            ("Continue", " CONTINUE "),
        ]:
            result = Match(observed, HIT.box, 0.95, 0.98)
            self.assertEqual(unique([result], request, roi), result)
        for observed, request in [
            ("Take 12 items", "Take 11 items"),
            ("Delete all documents", "Delete documents"),
            ("Turn on notifications", "Turn off notifications"),
            ("Open", "Oven"),
            ("Deactivate account", "Activate account"),
        ]:
            with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
                unique([Match(observed, HIT.box, 1, 1)], request, roi)

    def test_fuzzy_score_and_margin(self):
        roi = View.full((2560, 1440))
        with self.assertRaisesRegex(Stop, "TEXT_LOW_CONFIDENCE"):
            unique([Match("Settings", HIT.box, 0.6, 0.86)], "Setings", roi)
        labels = [
            Match(s, HIT.box, 0.96, 0.98)
            for s in ("Open settings, and documents", "Open settings and documents")
        ]
        for order in (labels, labels[::-1]):
            with self.assertRaisesRegex(Stop, "TEXT_AMBIGUOUS"):
                unique(order, "Open settings and documents", roi)


class Expansion(unittest.TestCase):
    def setUp(self):
        self.reader = PPOCR(Mock(), None)
        self.reader.read = Mock()
        self.frame = Mock()
        self.frame.image.size = (1200, 1200)
        self.c = dict(LABEL, poi=[6, 6])
        self.original = View(400, 400, 700, 700)
        self.cut = Match(LABEL["text"], View(400, 450, 700, 470), 1, 1)

    def resolve(self):
        return self.reader.resolve(self.frame, self.c, 1, "selected")

    def test_locate_jitters_once_on_missing_or_weak_text(self):
        hit = Match("7", View(175, 225, 187, 240), 0.88, 0.999)
        weak = Match("7", View(202, 250, 212, 262), 0.9, 0.82)
        original = View(181, 225, 437, 376)
        for first in ([], [weak]):
            self.reader.read.reset_mock()
            self.reader.read.side_effect = [first, [hit]]
            result = self.reader.resolve(
                self.frame, dict(text="7", poi=[2, 3]), 1, "locate", region=original
            )
            self.assertEqual(result.center, (181, 232))
            self.assertEqual(self.reader.read.call_args_list, [
                call(self.frame.image, original),
                call(self.frame.image, View(117, 188, 501, 413)),
            ])

    def test_locate_keeps_wide_search_and_stops_on_ambiguity(self):
        original = View(0, 0, 200, 100)
        self.reader.read.return_value = []
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            self.reader.resolve(self.frame, self.c, 1, "locate", region=original)
        self.assertEqual(self.reader.read.call_args_list, [
            call(self.frame.image, original),
            call(self.frame.image, View(0, 0, 250, 125)),
            call(self.frame.image, View(0, 0, 400, 300)),
            call(self.frame.image, View(0, 0, 1200, 1200)),
        ])
        self.reader.read.reset_mock()
        self.reader.read.return_value = [HIT, HIT]
        with self.assertRaisesRegex(Stop, "TEXT_AMBIGUOUS"):
            self.reader.resolve(self.frame, self.c, 1, "locate", region=original)
        self.reader.read.assert_called_once_with(self.frame.image, original)

    def test_resolver_miss_keeps_last_local_evidence_without_full_screen(self):
        self.reader.read.side_effect = [[], []]
        hit, lines, region = self.reader.search(
            self.frame, self.c, 1, "selected", local=True
        )
        self.assertIsNone(hit)
        self.assertEqual(lines, [])
        self.assertEqual(region, View(200, 200, 900, 900))
        self.assertEqual(
            self.reader.read.call_args_list,
            [call(self.frame.image, self.original), call(self.frame.image, region)],
        )

    def test_preflight_miss_cannot_widen_to_another_control(self):
        self.reader.read.return_value = []
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            self.reader.resolve(
                self.frame, self.c, 1, "preflight", region=self.original
            )
        self.reader.read.assert_called_once_with(self.frame.image, self.original)

    def test_miss_widens_same_frame_then_stops_on_full_screen(self):
        self.reader.read.return_value = []
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            self.resolve()
        self.assertEqual(
            self.reader.read.call_args_list,
            [
                call(self.frame.image, self.original),
                call(self.frame.image, View(200, 200, 900, 900)),
                call(self.frame.image, View(0, 0, 1200, 1200)),
            ],
        )

    def test_corner_miss_and_preflight_reuse(self):
        self.c["poi"] = [1, 1]
        hit = Match("Continue", View(1050, 1080, 1150, 1110), 1, 1)
        self.reader.read.side_effect = [[], [], [hit], []]
        match = self.resolve()
        self.assertEqual(match.region, View.full(self.frame.image.size))
        self.assertEqual(match.center, hit.center)
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            self.reader.resolve(self.frame, self.c, 1, "preflight", region=match.region)
        self.assertEqual(self.reader.read.call_count, 4)

    def test_miss_then_clip_keeps_anchor_and_separate_budget(self):
        cut = Match("Continue", View(200, 420, 300, 450), 1, 1)
        shifted = Match("Continue", View(1040, 420, 1100, 450), 1, 1)
        self.reader.read.side_effect = [[], [cut], [], [shifted]]
        with self.assertRaisesRegex(Stop, "TEXT_MOVED"):
            self.resolve()

    def test_stop_at_first_unique_match_or_ambiguity(self):
        hit = Match("Continue", View(250, 420, 300, 450), 1, 1)
        self.reader.read.side_effect = [[], [hit]]
        self.assertEqual(self.resolve().region, View(200, 200, 900, 900))
        self.reader.read.side_effect = [[], [hit, hit]]
        with self.assertRaisesRegex(Stop, "TEXT_AMBIGUOUS"):
            self.resolve()

    def test_fuzzy_hit_can_expand(self):
        self.c["text"] = "Contnue"
        self.reader.read.side_effect = [
            [self.cut],
            [Match("Continue", View(390, 450, 710, 470), 1, 1)],
        ]
        self.assertEqual(self.resolve().region, View(300, 400, 800, 700))

    def test_grow_only_touched_edges(self):
        hit = Match(self.cut.text, View(390, 450, 710, 470), 1, 1)
        self.reader.read.side_effect = [[self.cut], [hit]]
        self.assertEqual(self.resolve().region, View(300, 400, 800, 700))
        self.assertEqual(
            self.reader.read.call_args_list,
            [
                call(self.frame.image, self.original),
                call(self.frame.image, View(300, 400, 800, 700)),
            ],
        )

    def test_expansion_cannot_retarget_or_accept_duplicates(self):
        shifted = Match(self.cut.text, View(320, 450, 380, 470), 1, 1)
        for lines, code in [
            ([shifted], "TEXT_MOVED"),
            ([self.cut, shifted], "TEXT_AMBIGUOUS"),
            ([], "TEXT_NOT_FOUND"),
        ]:
            self.reader.read.side_effect = [[self.cut], lines, [], []]
            with self.assertRaisesRegex(Stop, code):
                self.resolve()

    def test_limit_and_screen_edge(self):
        self.reader.read.side_effect = lambda im, r: [Match(self.cut.text, r, 1, 1)]
        with self.assertRaisesRegex(Stop, "TEXT_CLIPPED"):
            self.resolve()
        self.assertEqual(self.reader.read.call_count, 3)
        self.c["poi"] = [1, 1]
        self.reader.read.side_effect = [
            [Match(self.cut.text, View(0, 20, 30, 50), 1, 1)]
        ]
        with self.assertRaisesRegex(Stop, "TEXT_CLIPPED"):
            self.resolve()


class Loop(unittest.TestCase):
    def setUp(self):
        self.run, self.windows, self.models, self.ocr = Mock(), Mock(), Mock(), Mock()
        self.windows.binding = Binding("Demo.exe", 111, r"C:\Demo.exe")
        self.windows._revalidate = Windows._revalidate.__get__(self.windows)
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.run.path = Path(directory.name)
        self.frame = Frame(
            Image.new("RGB", (2560, 1440)),
            "start",
            time.monotonic(),
            self.windows.binding,
        )
        ImageDraw.Draw(self.frame.image).text((1508, 1156), "Continue", fill="white")
        self.after = Frame(
            self.frame.image, "after", time.monotonic(), self.windows.binding
        )
        self.windows.capture.return_value = self.after
        self.models.verify.return_value = dict(evidence=1)
        self.ocr.search.return_value = (
            HIT,
            [HIT],
            View.ocr_region(self.frame.image.size, LABEL["poi"]),
        )
        self.ocr.resolve.return_value = HIT
        self.ctrl = Controller(
            self.run, self.windows, self.models, "apply", 5, 2, ocr=self.ocr
        )

    def steps(self, *cs):
        self.models.propose.side_effect = [[c] for c in cs]

    def test_multiple_inputs_share_one_reply_but_have_separate_reviews(self):
        self.ctrl.mode = "review"
        self.ctrl.review = Mock(return_value=True)
        self.ctrl.turns = 2
        self.models.propose.side_effect = [[KEY, ACTIVATE], [FINISH]]
        self.ctrl.execute(self.frame)
        self.assertEqual(self.ctrl.review.call_args_list, [call(1), call(2)])
        self.assertEqual(self.models.propose.call_count, 2)
        self.windows.press_key.assert_called_once_with(self.frame, "Escape")
        self.assertIs(self.ocr.search.call_args.args[0], self.after)
        self.assertIs(self.windows.dispatch.call_args.args[0], self.after)
        _, view, context, result = self.models.propose.call_args.args
        self.assertEqual(view, 3)
        self.assertEqual(context["remaining_operations"], 0)
        self.assertEqual(result["plan"], dict(dispatched=2, total=2))
        self.assertEqual([v["step"] for v in context["last_steps"]], [KEY, ACTIVATE])
        self.models.choose_element.assert_not_called()

    def test_no_partial_execution_on_budget_overflow(self):
        self.ctrl.operations = 1
        self.models.propose.return_value = [KEY, KEY]
        with self.assertRaisesRegex(Stop, "OPERATION_LIMIT"):
            self.ctrl.execute(self.frame)
        self.windows.press_key.assert_not_called()

    def test_scene_change_drops_remaining_steps(self):
        self.after.image = Image.new("RGB", self.frame.image.size, "white")
        self.models.propose.side_effect = [[KEY, ACTIVATE], [FINISH]]
        self.ctrl.execute(self.frame)
        self.ocr.search.assert_not_called()
        self.windows.dispatch.assert_not_called()
        self.assertEqual(
            self.models.propose.call_args.args[3]["plan"], dict(dispatched=1, total=2)
        )

    def test_foreground_change_discards_even_identical_scene(self):
        self.after.binding = Binding("Other.exe", 222, r"C:\Other.exe")
        self.models.propose.side_effect = [[KEY, KEY], [FINISH]]
        self.ctrl.execute(self.frame)
        self.windows.press_key.assert_called_once()
        feedback = self.models.propose.call_args.args[3]
        self.assertTrue(feedback["foreground_changed"])
        self.assertEqual(feedback["plan"]["dispatched"], 1)

    def test_intervention_discards_remaining_steps(self):
        self.deferred(dict(tool="press_key", key="Tab"))
        self.models.propose.side_effect = [
            [dict(tool="activate", target="icon", poi=[6, 7]), KEY],
            [FINISH],
        ]
        self.ctrl.execute(self.frame)
        self.windows.press_key.assert_called_once_with(self.frame, "Tab")
        self.windows.dispatch.assert_not_called()
        self.assertEqual(self.models.propose.call_args.args[3]["plan"]["dispatched"], 0)

    def test_veto_mid_plan_prevents_remaining_inputs(self):
        self.ctrl.operations = 3
        self.ctrl.mode = "review"
        self.ctrl.review = Mock(side_effect=[True, False])
        self.models.propose.return_value = [KEY, KEY, KEY]
        with self.assertRaisesRegex(Stop, "REVIEW_DECLINED"):
            self.ctrl.execute(self.frame)
        self.windows.press_key.assert_called_once()
        self.models.propose.assert_called_once()

    def test_key_respects_review_and_receives_new_frame(self):
        self.steps(KEY, FINISH)
        self.ctrl.execute(self.frame)
        self.windows.press_key.assert_called_once_with(self.frame, "Escape")
        self.windows.dispatch.assert_not_called()
        self.ocr.resolve.assert_not_called()
        self.assertEqual(self.windows.capture.call_count, 2)
        self.models.verify.assert_called_once()
        self.ctrl.mode = "review"
        self.ctrl.review = Mock(return_value=False)
        self.steps(KEY)
        with self.assertRaisesRegex(Stop, "REVIEW_DECLINED"):
            self.ctrl.execute(self.frame)
        self.windows.press_key.assert_called_once()

    def test_wait_after_last_input_replaces_loading_frame_before_finish(self):
        self.ctrl.operations = 1
        self.steps(ACTIVATE, WAIT, FINISH)
        loading = Frame(
            Image.new("RGB", self.frame.image.size, "gray"),
            "loading",
            0,
            self.windows.binding,
        )
        arrived = Frame(
            Image.new("RGB", self.frame.image.size, "white"),
            "arrived",
            0,
            self.windows.binding,
        )
        self.windows.capture.side_effect = [loading, arrived, self.after]
        self.ctrl.execute(self.frame)
        self.assertEqual([c.args[0] for c in self.run.pause.call_args_list], [0.9, 1])
        self.windows.dispatch.assert_called_once()
        self.assertEqual(self.windows.capture.call_count, 3)
        _, second, third = self.models.propose.call_args_list
        self.assertEqual(second.args[0].getpixel((0, 0)), (128, 128, 128))
        self.assertEqual(third.args[0].getpixel((0, 0)), (255, 255, 255))
        self.assertEqual(third.args[3]["step"], WAIT)
        self.models.verify.assert_called_once()

    def test_wait_is_read_only_and_bounded(self):
        self.ctrl.mode = "preview"
        self.ctrl.turns = 2
        self.steps(WAIT, WAIT)
        with self.assertRaisesRegex(Stop, "TURN_LIMIT"):
            self.ctrl.execute(self.frame)
        self.assertEqual(self.windows.capture.call_count, 2)
        self.windows.dispatch.assert_not_called()
        self.ocr.resolve.assert_not_called()

    def test_wait_does_not_count_as_input_for_finish(self):
        self.steps(WAIT, FINISH)
        with self.assertRaisesRegex(Stop, "MISSING_PROOF"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()
        self.models.verify.assert_not_called()

    def test_handoff_no_input_no_ocr(self):
        self.models.propose.return_value = []
        with self.assertRaisesRegex(Stop, "MODEL_HANDOFF"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()
        self.ocr.resolve.assert_not_called()

    def harness(self, step):
        self.ctrl.mode = "review"
        self.ctrl.review = Mock(return_value=True)
        self.ctrl.handoff = Mock(return_value=step)

    def deferred(self, step):
        self.harness(step)
        self.ctrl.ocr = None
        self.windows.elements.return_value = self.element_report()
        self.models.choose_element.return_value = ESCAPE
        self.steps(dict(tool="activate", target="icon", poi=[6, 7]), FINISH)

    def test_decisions_handoff_one_key_then_same_session_verifies(self):
        step = dict(tool="press_key", key="Tab")
        self.deferred(step)
        self.after.image = Image.new("RGB", self.frame.image.size, "white")
        self.ctrl.execute(self.frame)
        self.ctrl.handoff.assert_called_once_with(1)
        self.ctrl.review.assert_called_once_with(1)
        self.windows.press_key.assert_called_once_with(self.frame, "Tab")
        self.windows.dispatch.assert_not_called()
        self.models.choose_element.assert_called_once()
        image, turn, context, feedback = self.models.propose.call_args.args
        self.assertEqual(turn, 2)
        self.assertEqual(image.getpixel((0, 0)), (255, 255, 255))
        self.assertNotIn("guidance", context)
        self.assertEqual(feedback["actor"], "Harness")
        self.assertEqual(feedback["step"], step)
        self.models.verify.assert_called_once()

    def test_harness_element_keeps_original_box_and_guard(self):
        self.deferred(dict(tool="element", id="E1"))
        self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_called_once()
        args = self.windows.dispatch.call_args.args
        self.assertEqual(args[:3], (self.frame, "click_element", (1140, 770)))
        self.after.image = Image.new("RGB", self.frame.image.size, "white")
        with self.assertRaisesRegex(Stop, "ELEMENT_CHANGED"):
            args[3](self.after)
        self.models.choose_element.assert_called_once()
        self.assertNotIn("E1", str(self.models.propose.call_args.args[3]))

    def test_empty_proposal_accepts_one_local_text_step(self):
        self.harness(dict(tool="click_text", text="Continue", poi=[8, 10]))
        self.models.propose.side_effect = [[], [FINISH]]
        self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_called_once()
        self.assertEqual(self.windows.dispatch.call_args.args[2], HIT.center)
        self.models.choose_element.assert_not_called()

        self.assertEqual(
            self.models.propose.call_args.args[3]["step"],
            dict(tool="activate", target="Continue"),
        )

    def test_intervention_foreground_change_clears_old_labels(self):
        self.deferred(dict(tool="element", id="E1"))
        self.after.binding = Binding("Other.exe", 222, r"C:\Other.exe")
        self.ctrl.execute(self.frame)
        _, _, context, feedback = self.models.propose.call_args.args
        self.assertEqual(context["last_steps"], [])
        self.assertEqual(context["foreground"]["executable"], "Other.exe")
        self.assertTrue(feedback["foreground_changed"])
        self.assertEqual(feedback["actor"], "Harness")
        self.assertEqual(feedback["operation"], "activate")
        self.assertNotIn("step", feedback)

    def test_intervention_limit_and_operation_budget(self):
        self.harness(dict(tool="press_key", key="Tab"))
        self.models.propose.return_value = []
        for operations, expected, count in [
            (5, "INTERVENTION_LIMIT", 3),
            (1, "OPERATION_LIMIT", 1),
        ]:
            self.ctrl.operations = operations
            self.ctrl.handoff.reset_mock()
            self.windows.press_key.reset_mock()
            with self.assertRaisesRegex(Stop, expected):
                self.ctrl.execute(self.frame)
            self.assertEqual(self.ctrl.handoff.call_count, count)
            self.assertEqual(self.windows.press_key.call_count, count)

    def test_intervention_rejects_stale_id_arbitrary_input_and_veto(self):
        for step, code in [
            (None, "INTERVENTION_DECLINED"),
            (dict(tool="element", id="E9"), "INVALID_INTERVENTION"),
            (dict(tool="click", x=1, y=2), "INVALID_INTERVENTION"),
            (dict(tool="press_key", key="Tab", goal="new"), "INVALID_INTERVENTION"),
            (dict(tool="press_key", key="Tab"), "REVIEW_DECLINED"),
        ]:
            self.deferred(step)
            self.ctrl.review.return_value = False
            with self.assertRaisesRegex(Stop, code):
                self.ctrl.execute(self.frame)
        self.windows.press_key.assert_not_called()
        self.windows.dispatch.assert_not_called()

    def test_intervention_cli_is_one_view_bound_object(self):
        step = dict(tool="press_key", key="Tab")
        self.assertEqual(parse_step("step 3 " + json.dumps(step), 3), step)
        self.assertIsNone(parse_step("", 3))
        for line in [
            "guide hint",
            "step 2 {}",
            "step 3 []",
            "step 3 {} {}",
            "step 3 {",
        ]:
            with self.assertRaisesRegex(Stop, "INVALID_INTERVENTION"):
                parse_step(line, 3)

    def test_local_activation_skips_screenparser_and_decisions(self):
        self.ocr.search.return_value = (
            HIT,
            [HIT],
            View.ocr_region(self.frame.image.size, [8, 10]),
        )
        self.steps(dict(tool="activate", target="Continue", poi=[8, 10]), FINISH)
        self.ctrl.execute(self.frame)
        self.windows.elements.assert_not_called()
        self.models.choose_element.assert_not_called()
        self.assertEqual(self.windows.dispatch.call_args.args[2], HIT.center)

    def test_semantic_resolver_preserves_order_without_authorizing_weak_peer(self):
        self.ocr.search.return_value = (
            None,
            [],
            View.ocr_region(self.frame.image.size, [6, 7]),
        )
        report = self.element_report()
        hit = report["detections"][0]
        report["detections"] += [
            dict(
                hit,
                confidence=0.49,
                bboxPixels=dict(left=1000, top=740, right=1080, bottom=800),
            ),
            hit,
        ]
        self.windows.elements.return_value = report
        self.models.choose_element.return_value = "E1"
        self.steps(dict(tool="activate", target="second icon", poi=[6, 7]), FINISH)
        self.ctrl.execute(self.frame)
        table = self.models.choose_element.call_args.args[3]
        self.assertEqual(list(table), ["E1"])
        self.assertEqual(table["E1"]["row_position"], 2)
        self.assertEqual(self.windows.dispatch.call_args.args[2], (1140, 770))

    def test_visual_candidate_outside_poi_cannot_be_selected(self):
        self.ctrl.ocr = None
        self.windows.elements.return_value = self.element_report()
        self.steps(dict(tool="activate", target="icon", poi=[1, 1]))
        with self.assertRaisesRegex(Stop, "ELEMENT_NOT_FOUND"):
            self.ctrl.execute(self.frame)
        self.models.choose_element.assert_not_called()
        self.windows.dispatch.assert_not_called()

    def test_target_handoff_never_clicks(self):
        self.ocr.search.return_value = (
            None,
            [],
            View.ocr_region(self.frame.image.size, [6, 7]),
        )
        self.windows.elements.return_value = self.element_report()
        self.models.choose_element.return_value = ESCAPE
        self.steps(dict(tool="activate", target="second icon", poi=[6, 7]))
        with self.assertRaisesRegex(Stop, "ELEMENT_UNRESOLVED"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()

    def test_selected_element_uses_original_box_and_checks_fresh_content(self):
        c = dict(tool="click_element", type="Image", poi=[6, 7], target="thumbnail")
        with self.assertRaises(Stop):
            validate(proposal(c), 1)
        for invalid in [dict(c, type="x"), dict(c, x=12), dict(c, poi=[1, 2, 3, 4])]:
            with self.assertRaises(Stop):
                validate(proposal(invalid), 1)
        report = self.element_report()
        self.windows.elements.return_value = report
        self.ctrl.ocr = None
        self.models.choose_element.return_value = "E1"
        self.steps(dict(tool="activate", target="thumbnail", poi=[6, 7]), FINISH)
        self.ctrl.execute(self.frame)
        self.windows.elements.assert_called_once_with(self.frame)
        self.ocr.resolve.assert_not_called()
        args = self.windows.dispatch.call_args.args
        self.assertEqual(args[:3], (self.frame, "click_element", (1140, 770)))
        args[3](self.after)
        self.after.image = self.frame.image.copy()
        self.after.image.paste("white", (1100, 740, 1180, 800))
        with self.assertRaisesRegex(Stop, "ELEMENT_CHANGED"):
            args[3](self.after)

    def element_report(self):
        return dict(
            requestId="1",
            provider="DirectML",
            runtime="screenparser-onnx-dml-v1",
            status="ok",
            targetExecutable="Demo.exe",
            model=MODEL,
            frame=dict(artifactId="start", width=2560, height=1440),
            detections=[
                dict(
                    label="Image",
                    confidence=0.82,
                    bboxPixels=dict(left=1100, top=740, right=1180, bottom=800),
                )
            ],
        )

    def test_resolver_rejects_missing_weak_and_stale(self):
        self.ctrl.ocr = None
        c = dict(tool="activate", target="thumbnail", poi=[6, 7])
        report = self.element_report()
        hit = report["detections"][0]
        for changes, code in [
            (dict(detections=[]), "ELEMENT_NOT_FOUND"),
            (dict(detections=[dict(hit, confidence=0.32)]), "ELEMENT_NOT_FOUND"),
            (
                dict(frame=dict(report["frame"], artifactId="other")),
                "ELEMENT_SOURCE_MISMATCH",
            ),
        ]:
            self.windows.elements.return_value = dict(report, **changes)
            self.steps(c)
            with self.assertRaisesRegex(Stop, code):
                self.ctrl.execute(self.frame)
            self.windows.dispatch.assert_not_called()

    def test_unexpected_tool_never_reaches_host(self):
        self.steps(dict(tool="hover", x=500, y=500, target="icon"))
        with self.assertRaisesRegex(Stop, "INVALID_CANDIDATE"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()

    def test_text_uses_native_ocr_point(self):
        self.steps(ACTIVATE, FINISH)
        self.ctrl.execute(self.frame)
        args = self.windows.dispatch.call_args.args
        self.assertEqual(args[:3], (self.frame, "click_text", (1547, 1168)))
        args[3](self.after)
        self.ocr.resolve.assert_called_with(
            self.after,
            dict(text="Continue", poi=[8, 10]),
            1,
            "preflight",
            region=View.ocr_region(self.frame.image.size, LABEL["poi"]),
        )
        self.models.verify.assert_called_once()
        self.assertNotIn("grid_size", self.models.propose.call_args.args[2])

    def test_preflight_rejects_changed_ocr_text(self):
        _, verify = self.ctrl.text_target(self.frame, LABEL, 1)
        self.ocr.resolve.return_value = Match("Contnue", HIT.box, 1, 1)
        with self.assertRaisesRegex(Stop, "TEXT_CHANGED"):
            verify(self.after)

    def test_moved_text_does_not_retarget(self):
        self.steps(ACTIVATE)
        self.ocr.resolve.side_effect = [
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
        verify(Frame(brighter, "lighting", time.monotonic(), self.windows.binding))
        # A stale OCR result by itself cannot approve a different visible label.
        ImageDraw.Draw(brighter).rectangle((1490, 1140, 1610, 1190), fill=(40, 40, 90))
        ImageDraw.Draw(brighter).text((1508, 1156), "Delete", fill="white")
        with self.assertRaisesRegex(Stop, "TEXT_CHANGED"):
            verify(Frame(brighter, "different", time.monotonic(), self.windows.binding))

    def test_icon_still_uses_local_pixel_veto(self):
        fresh = self.frame.image.copy()
        ImageDraw.Draw(fresh).rectangle((1490, 1140, 1610, 1190), fill=(40, 40, 90))
        self.windows.capture.return_value = Frame(
            fresh, "different", time.monotonic(), self.windows.binding
        )
        self.windows.run = self.run
        with self.assertRaisesRegex(Stop, "STALE_PROPOSAL"):
            Windows.dispatch(self.windows, self.frame, "map_select", HIT.center, Mock())
        self.windows.invoke.assert_not_called()

    def test_no_coordinate_fallback_on_ocr_error(self):
        self.steps(ACTIVATE, dict(tool="click", x=500, y=500, target="approximate"))
        self.ocr.search.side_effect = Stop("TEXT_NOT_FOUND", "ESCALATED")
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            self.ctrl.execute(self.frame)
        self.models.propose.assert_called_once()
        self.windows.dispatch.assert_not_called()

    def test_no_unapproved_input(self):
        self.steps(ACTIVATE)
        self.ctrl.mode = "review"
        self.ctrl.review = Mock(return_value=False)
        with self.assertRaisesRegex(Stop, "REVIEW_DECLINED"):
            self.ctrl.execute(self.frame)
        self.windows.dispatch.assert_not_called()

    def test_finish_requires_independent_evidence(self):
        self.steps(FINISH)
        with self.assertRaisesRegex(Stop, "MISSING_PROOF"):
            self.ctrl.execute(self.frame)
        self.steps(ACTIVATE, FINISH)
        self.models.verify.return_value = dict(evidence=0.4)
        with self.assertRaisesRegex(Stop, "UNVERIFIED_GOAL"):
            self.ctrl.execute(self.frame)
        self.assertEqual(self.windows.capture.call_count, 2)

    def test_preflight_veto_precedes_host_input(self):
        self.windows.capture.return_value = self.after
        self.windows.run = self.run
        veto = Mock(side_effect=Stop("TEXT_MOVED", "ESCALATED"))
        with self.assertRaisesRegex(Stop, "TEXT_MOVED"):
            Windows.dispatch(self.windows, self.frame, "click_text", HIT.center, veto)
        self.windows.invoke.assert_not_called()


class Protocol(unittest.TestCase):
    def test_single_session_tracks_the_foreground_and_active_tools(self):
        run, windows, campaign = Mock(), Mock(), Mock()
        with tempfile.TemporaryDirectory() as tmp:
            run.path = Path(tmp)
            image = Image.new("RGB", (320, 180))
            first = Frame(image, "a", 0, Binding("A.exe", 1, r"C:\A.exe"))
            matched = Binding("B.exe", 2, r"C:\B.exe", "B.exe", "a" * 64)
            windows.capture.side_effect = [
                Frame(image, "b", 0, matched),
                Frame(image, "c", 0, Binding("C.exe", 3, r"C:\C.exe")),
            ]
            campaign.context.return_value = dict(chapter=2, source="CACHE")
            factory = Mock(return_value=campaign)
            model = Models.__new__(Models)
            model.run = run
            model.goal = "go"
            model.map_enabled = model.call = None
            model.frames = []
            model.tokens, model.limit = 0, 1000
            model.send, model.receive, model.decide = Mock(), Mock(), Mock()
            events = []
            for turn, options in enumerate([[KEY], [WAIT], []], 1):
                if turn > 1:
                    events.append(dict(item_id=f"frame_{turn - 1}"))
                events.append({})
                result = dict(
                    type="function_call",
                    status="completed",
                    name="propose",
                    call_id=f"fn{turn}",
                    arguments=json.dumps(proposal(*options, turn=turn)),
                )
                events.append(
                    dict(
                        response=dict(
                            status="completed",
                            output=[result],
                            usage=dict(total_tokens=10),
                        )
                    )
                )
            model.receive.side_effect = events
            controller = Controller(
                run, windows, model, "apply", 3, 1, campaign_factory=factory
            )
            with self.assertRaisesRegex(Stop, "MODEL_HANDOFF"):
                controller.execute(first)
            factory.assert_called_once_with("B.exe")
            windows.press_key.assert_called_once_with(first, "Escape")
            self.assertEqual(windows.capture.call_args_list, [call(next_turn=True)] * 2)
            model.decide.assert_not_called()
            sent = model.send.call_args_list
            configs = [
                c.kwargs["session"] for c in sent if c.args[0] == "session.update"
            ]
            self.assertEqual(
                ["map_select" in json.dumps(x["tools"]) for x in configs],
                [False, True, False],
            )
            self.assertEqual(
                ["campaign_map" in x["instructions"] for x in configs],
                [False, True, False],
            )
            messages = [
                c.kwargs["item"]
                for c in sent
                if c.args[0] == "conversation.item.create"
                and c.kwargs["item"]["type"] == "message"
            ]
            self.assertEqual(
                [x["id"] for x in messages], ["goal", "frame_1", "frame_2", "frame_3"]
            )
            views = [json.loads(x["content"][0]["text"]) for x in messages[1:]]
            self.assertEqual(
                [v["foreground"]["executable"] for v in views],
                ["A.exe", "B.exe", "C.exe"],
            )
            self.assertEqual(["campaign_map" in v for v in views], [False, True, False])
            self.assertTrue(all(not v["last_steps"] for v in views))
            self.assertEqual(model.frames, ["frame_3"])

    def test_verification_uses_only_independent_visible_condition(self):
        model = Models.__new__(Models)
        model.decide = Mock()
        model.completion_check = None
        with self.assertRaisesRegex(Stop, "MISSING_COMPLETION_CHECK"):
            model.verify(Mock())
        model.decide.assert_not_called()
        model.completion_check = "A green badge is visible"
        model.verify(Mock())
        self.assertEqual(
            model.decide.call_args.args[1], dict(expected=model.completion_check)
        )
        evidence = model.decide.call_args.args[2][0]["instructions"]
        self.assertNotIn("arrival", evidence)
        self.assertNotIn("map", evidence)
        self.assertNotIn("travel", json.dumps(tool_spec()))

    def test_send_goal_once_and_keep_bounded_frames(self):
        m = Models.__new__(Models)
        m.goal = "go"
        m.map_enabled = False
        m.frames = []
        m.call = None
        m.tokens = 0
        m.limit = 10000
        m.run = Mock()
        m.send = Mock()

        def answer(kind):
            if kind == "conversation.item.deleted":
                return dict(item_id=f"frame_{turn - 2}")
            call = dict(
                type="function_call",
                status="completed",
                name="propose",
                call_id="fn" + str(turn),
                arguments=json.dumps(
                    proposal(
                        dict(tool="activate", target="Continue", poi=[8, 10]), turn=turn
                    )
                ),
            )
            return dict(
                response=dict(
                    status="completed", output=[call], usage={"total_tokens": 100}
                )
            )

        m.receive = answer
        for turn in range(1, 5):
            m.propose(
                Image.new("RGB", (240, 144)),
                turn,
                {},
                {},
            )
        messages = [
            call.kwargs["item"]
            for call in m.send.call_args_list
            if call.args[0] == "conversation.item.create"
            and call.kwargs["item"]["type"] == "message"
        ]
        self.assertEqual(
            [json.loads(x["content"][0]["text"]).get("goal") for x in messages],
            ["go", None, None, None, None],
        )
        for message in messages[1:]:
            self.assertEqual(message["content"][1], part(Image.new("RGB", (240, 144))))
        self.assertEqual(m.frames, ["frame_3", "frame_4"])
        self.assertEqual(m.tokens, 400)

    def test_sequence_contract(self):
        self.assertEqual(validate(proposal(), 1), [])
        steps = [KEY, KEY, dict(tool="activate", target="Continue", poi=[8, 10])]
        self.assertEqual(validate(proposal(*steps), 1), steps)
        with self.assertRaisesRegex(Stop, "INVALID_PROPOSAL_VIEW"):
            validate(dict(view=1, observation="obs", candidates=[KEY]), 1)
        with self.assertRaisesRegex(Stop, "OBSERVATION_REQUIRED"):
            validate(
                proposal(dict(tool="map_select", target="area"), KEY),
                1,
                map_enabled=True,
            )

    def test_semantic_choices_roundtrip_duplicate_labels_and_row_order(self):
        m = Models.__new__(Models)
        table = {
            "E4": dict(kind="label", label="Settings"),
            "E20": dict(kind="label", label="Settings"),
            "E21": dict(kind="Image", label="", row_position=2, row_count=5),
            "E22": dict(kind="label", label='設定 "A"'),
        }
        for key in [*table, ESCAPE]:
            m.decide = Mock(return_value={"element": key})
            self.assertEqual(
                m.choose_element(None, None, "Settings", table, (1, 1)), key
            )
            choices = m.decide.call_args.args[2][0]["choices"]
            self.assertEqual([c["value"] for c in choices], [*table, ESCAPE])
            self.assertEqual(
                [c["description"] for c in choices[:-1]],
                [
                    'label "Settings"',
                    'label "Settings"',
                    "Image, position 2 of 5 in row",
                    r'label "設定 \"A\""',
                ],
            )
            self.assertTrue(choices[-1]["description"])

    def test_geometry_distinguishes_duplicate_labels_without_inventing_groups(self):
        from .models import element_choices

        table = {
            "E1": dict(kind="label", label="Recent", box=[10, 10, 60, 30]),
            "E2": dict(kind="label", label="Settings", box=[15, 40, 70, 60]),
            "E3": dict(kind="label", label="Settings", box=[300, 300, 360, 320]),
        }
        options = element_choices(table, (400, 400))
        self.assertIn('below "Recent"', options[1]["description"])
        self.assertNotIn("Recent", options[2]["description"])
        self.assertEqual(options[1]["value"], "E2")

    def test_low_confidence_handoff_preserves_decision_before_threshold(self):
        model = Models.__new__(Models)
        model.run = Mock()
        model.run.check.return_value = 30
        model.http = Mock()
        model.goal, model.tokens, model.limit = "goal", 0, 100
        response = model.http.post.return_value
        response.status_code = 200
        response.json.return_value = dict(
            usage=dict(total_tokens=5),
            answers=[dict(type="choice", name="element", choice="E1", confidence=0.31)],
        )
        image = Image.new("RGB", (120, 90))
        self.assertEqual(
            model.choose_element(
                image, image, "entry", {"E1": dict(kind="Button", label="")}, image.size
            ),
            ESCAPE,
        )
        request = model.http.post.call_args.kwargs["json"]
        self.assertEqual(
            request["input"][0]["content"][-1]["data"], {"target": "entry"}
        )
        self.assertNotIn("goal", json.dumps(request))
        self.assertEqual(
            model.run.event.call_args.kwargs["raw_choices"], {"element": "E1"}
        )

    def test_decisions_cannot_invent_a_choice(self):
        m = Models.__new__(Models)
        m.run = Mock()
        m.run.check.return_value = 1
        m.http = Mock()
        m.goal = "goal"
        m.tokens = 0
        m.limit = 100
        m.http.post.return_value.status_code = 200
        m.http.post.return_value.json.return_value = dict(
            usage=dict(total_tokens=8),
            answers=[dict(type="choice", name="element", choice="E1. Image")],
        )
        with tempfile.TemporaryDirectory() as path:
            m.run.path = Path(path)
            with self.assertRaisesRegex(Stop, "UNKNOWN_CHOICE"):
                im = Image.new("RGB", (240, 144))
                m.choose_element(
                    im,
                    im,
                    "target",
                    {
                        "E1": dict(kind="Button", label=""),
                        "E2": dict(kind="Image", label=""),
                    },
                    im.size,
                )
        self.assertEqual(
            m.http.post.call_args.kwargs["json"]["questions"][0]["choices"],
            [
                dict(value="E1", description="Button"),
                dict(value="E2", description="Image"),
                dict(
                    value=ESCAPE,
                    description="No unique match.",
                ),
            ],
        )


if __name__ == "__main__":
    unittest.main()
