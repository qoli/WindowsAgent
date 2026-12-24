"""Synthetic replay of inference work and frame publication. No live inputs."""

import hashlib
import unittest
from dataclasses import replace
from unittest.mock import patch

from PIL import Image

from .experiments import observation, timeline
from .streaming.feed import Frame, Halt


def frame(seq, ready, color="black", identity=("surface",)):
    image = Image.new("RGB", (640, 360), color)
    stamp = hashlib.sha256(image.tobytes()).hexdigest()
    return Frame(seq, ready - 5, ready, image, identity, stamp, {})


class ScriptedVision:
    size = (320, 192)

    def __init__(self, *answers):
        self.answers = iter(answers)
        self.calls = []

    def ask(self, image, prompt, maxout):
        self.calls.append((image.size, prompt))
        return dict(
            raw=next(self.answers),
            ntokens=1,
            frame=hashlib.sha256(image.tobytes()).hexdigest(),
        )


class ObservationReplayTest(unittest.TestCase):
    guide = "Read the page name.\nChoose the control, then verify the result."

    def replay(self, source, **options):
        return observation.ObservationReplay(source, self.guide, **options)

    def checked(self, source, arrivals, **options):
        replay = self.replay(source, early_check=True, **options)
        with patch.object(observation, "ms", side_effect=[10, 35, 60]):
            return replay.propose(frame(1, 100), [], started=100, arrivals=arrivals)

    def test_cancel_after_reading_exactly_at_publication(self):
        vision = ScriptedVision("Menu")
        result = self.checked(vision, [frame(2, 125, "white")])
        self.assertEqual(result["status"], "superseded")
        self.assertEqual(result["checked"], 2)
        self.assertEqual(result["policy"]["observation"]["raw"], "Menu")
        self.assertIsNone(result["action"])
        self.assertIsNone(result["point"])
        self.assertEqual(len(vision.calls), 1)

    def test_no_lookahead_or_use_of_stale_intermediate_image(self):
        for arrivals, expected in (
            ([frame(2, 126, "white")], None),
            ([frame(2, 110, "white"), frame(3, 120), frame(4, 126, "white")], 3),
        ):
            vision = ScriptedVision("Menu", "CLICK gear", "0,999")
            result = self.checked(vision, arrivals)
            self.assertEqual(result["checked"], expected)
            self.assertEqual(result["point"], (0, 359))
            self.assertEqual(len(vision.calls), 3)
            self.assertNotIn("Choose the control", vision.calls[2][1])

    def test_changed_binding_cancels_even_with_identical_pixels(self):
        result = self.checked(
            ScriptedVision("Page"), [frame(2, 110, identity=("different",))]
        )
        self.assertEqual(result["status"], "superseded")

    def test_local_change_does_not_imply_rejection_or_verification(self):
        changed = frame(2, 115)
        changed.image.paste("white", (128, 64, 145, 76))
        changed = replace(
            changed, stamp=hashlib.sha256(changed.image.tobytes()).hexdigest()
        )
        result = self.checked(ScriptedVision("Page", "DONE"), [changed])
        self.assertEqual(result["status"], "proposed")
        self.assertEqual(result["action"]["op"], "DONE")
        self.assertNotIn("accepted", result)

    def test_view_maps_the_model_point_once_and_preserves_full_evidence(self):
        original = frame(1, 100)
        vision = ScriptedVision("Screen", "RIGHT item", "999,0")
        replay = self.replay(vision, box=(20, 10, 220, 110))
        row = replay.propose(original, [], started=100)
        self.assertEqual(row["point"], (219, 10))
        self.assertEqual(row["frame"], original.stamp)
        self.assertNotEqual(row["view"], row["frame"])
        self.assertEqual([size for size, _ in vision.calls], [(200, 100)] * 3)
        with self.assertRaisesRegex(ValueError, "binding"):
            replay.propose(frame(2, 130, identity=("new",)), [], started=130)

    def test_corrupt_or_unordered_evidence_fails(self):
        for arrivals in (
            [replace(frame(2, 110), stamp="wrong")],
            [frame(2, 115), frame(3, 110)],
            [frame(1, 115)],
            [replace(frame(2, 110), ready=float("nan"))],
        ):
            with self.assertRaises(ValueError):
                self.checked(ScriptedVision("Menu"), arrivals)
        with self.assertRaisesRegex(ValueError, "recorded RGB"):
            self.replay(ScriptedVision()).propose(
                replace(frame(1, 100), stamp="wrong"), [], started=100
            )
        with self.assertRaisesRegex(ValueError, "start"):
            self.replay(ScriptedVision()).propose(frame(1, 100), [], started=99)

    def test_invalid_reading_is_never_hidden_by_cancellation(self):
        with self.assertRaisesRegex(Halt, "INVALID_GENERATION"):
            self.checked(ScriptedVision(""), [frame(2, 110, "white")])
        for raw, result in (
            ("bad", "invalid_output"),
            ("CLICK button", "invalid_point"),
        ):
            row = self.checked(ScriptedVision("Page", raw, "1000,1"), [])
            self.assertEqual(row["status"], result)

    def test_explicit_options_and_immutable_scope(self):
        with self.assertRaises(ValueError):
            self.replay(ScriptedVision(), box=(0, 1, 2.5, 3))
        with self.assertRaises(ValueError):
            self.replay(ScriptedVision(), box=(-1, 0, 3, 5)).propose(
                frame(1, 100), [], started=100
            )
        clip = self.replay(ScriptedVision("Page", "WAIT"))
        with self.assertRaisesRegex(ValueError, "explicit"):
            clip.propose(frame(1, 100), [], started=100, arrivals=[frame(2, 110)])
        clip.propose(frame(1, 100), [], started=100)
        with self.assertRaisesRegex(ValueError, "out-of-order"):
            clip.propose(frame(1, 100), [], started=100)


class TimelineReplayTest(unittest.TestCase):
    guide = "Read the page.\nChoose or wait."

    def interval(self, trial, frames, **limits):
        options = dict(barrier=90, started=100, until=300, max_age_ms=80, attempts=3)
        options.update(limits)
        return trial.interval(frames, [], **options)

    def test_cancel_and_retry_on_newest_eligible_view(self):
        vision = ScriptedVision("Old", "New", "CLICK button", "500,500")
        trial = timeline.TimelineReplay(vision, self.guide, early_check=True)
        frames = [
            frame(1, 100),
            frame(2, 110, "white"),
            frame(3, 120, "gray"),
            frame(4, 150, "gray"),
        ]
        with (
            patch.object(observation, "ms", side_effect=[0, 10, 22, 22, 32, 38]),
            patch.object(timeline, "ms", side_effect=[50, 53]),
        ):
            out = self.interval(trial, frames)
        self.assertEqual(out["status"], "candidate")
        old, new = out["attempts"]
        self.assertEqual((old["checked"], old["status"]), (2, "superseded"))
        self.assertEqual((new["seq"], new["started"]), (3, 122))
        self.assertEqual((new["guard"], new["wait_ms"]), (4, 12))
        self.assertEqual(out["total_ms"], 53)
        self.assertIn("No prior input", vision.calls[2][1])

    def test_done_requires_a_newer_guard_and_can_be_rejected(self):
        for limit, status in ((1, "budget"), (2, "candidate")):
            vision = ScriptedVision("First", "DONE", "Next", "HANDOFF")
            trial = timeline.TimelineReplay(vision, self.guide)
            with (
                patch.object(observation, "ms", side_effect=[0, 20, 20, 40]),
                patch.object(timeline, "ms", side_effect=[5, 8, 8, 11]),
            ):
                out = self.interval(
                    trial,
                    [frame(1, 100), frame(2, 120, "white"), frame(3, 130, "white")],
                    attempts=limit,
                )
            self.assertEqual(out["status"], status)
            self.assertEqual(out["attempts"][0]["status"], "guard_rejected")
            self.assertEqual(len(out["attempts"]), limit)
            self.assertEqual(out["total_ms"], limit * 23)

    def test_interval_never_claims_an_unverified_result(self):
        for action, cost, expected in (
            ("WAIT", 10, "wait"),
            ("DONE", 10, "no_guard"),
            ("CLICK", 5, "invalid_output"),
            ("DONE", 21, "past_interval"),
        ):
            trial = timeline.TimelineReplay(ScriptedVision("Page", action), self.guide)
            with patch.object(observation, "ms", side_effect=[0, cost]):
                out = self.interval(trial, [frame(1, 100)], until=120)
            self.assertEqual(out["status"], expected)
            self.assertEqual(out["total_ms"], cost)

    def test_no_lookahead_or_crossing_real_input_boundaries(self):
        trial = timeline.TimelineReplay(ScriptedVision(), self.guide)
        for frames in (
            [frame(1, 95)],
            [frame(1, 100), frame(2, 301)],
            [frame(2, 120), frame(1, 130)],
            [frame(1, 120), frame(2, 110)],
        ):
            with self.assertRaisesRegex(ValueError, "order"):
                self.interval(trial, frames)
        self.assertEqual(self.interval(trial, [frame(1, 110)])["status"], "no_frame")
        with self.assertRaisesRegex(ValueError, "interval"):
            self.interval(trial, [frame(1, 100)])
        trial = timeline.TimelineReplay(ScriptedVision(), self.guide)
        result = self.interval(trial, [frame(1, 100)], started=220)
        self.assertEqual(result["status"], "aged")

    def test_guard_age_and_computation_obey_the_cutoff(self):
        for cost, until, expected in (
            (130, 300, "aged_guard"),
            (25, 126, "past_guard"),
        ):
            trial = timeline.TimelineReplay(ScriptedVision("Page", "DONE"), self.guide)
            with (
                patch.object(observation, "ms", side_effect=[0, cost]),
                patch.object(timeline, "ms", side_effect=[5, 8]),
            ):
                out = self.interval(trial, [frame(1, 100), frame(2, 120)], until=until)
            self.assertEqual(out["status"], expected)

    def test_guard_cannot_be_replaced_by_a_later_return_to_the_same_image(self):
        trial = timeline.TimelineReplay(ScriptedVision("Page", "DONE"), self.guide)
        with (
            patch.object(observation, "ms", side_effect=[0, 25]),
            patch.object(timeline, "ms", side_effect=[5, 8]),
        ):
            out = self.interval(
                trial,
                [frame(1, 100), frame(2, 120, "white"), frame(3, 126)],
                attempts=1,
            )
        self.assertEqual(out["status"], "budget")
        self.assertEqual(out["attempts"][0]["guard"], 2)
