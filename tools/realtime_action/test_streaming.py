"""Synthetic RGB surfaces only. No MLX, Windows input, model files or accounts needed."""

import hashlib
import json
from pathlib import Path
import tempfile
from threading import Event
import unittest

from PIL import Image

from .streaming import Frame, Limits, assess, ms, run
from .streaming.actor import memory, parse, parsepoint
from .streaming.feed import drift

GUIDE = "What is on the screen?\nSelect the requested item, then check the result."


class Surface:
    name = "synthetic"

    def __init__(self):
        self.sent = []
        self.allowed = True
        self.color = "red"
        self.replace = Event()
        self.seen = Event()
        self.fail = False
        self.seq = 0

    def receive(self, seq, stop):
        if stop.wait(0.003):
            return None
        if self.replace.is_set():
            self.color = "blue"
        # Signal on the following receive, once the blue frame has actually been published.
        if self.seq and getattr(self, "published", None) == "blue":
            self.seen.set()
        self.seq = seq
        self.published = self.color
        return (
            ms(),
            Image.new("RGB", (120, 96), self.color),
            (1, "test"),
            {"no_hint": "private"},
        )

    def retain(self, path, image, meta):
        image.save(path)

    def permit(self, frame, op, point):
        return self.allowed

    def dispatch(self, frame, op, point, turn):
        self.sent.append((op, point))
        if self.fail:
            raise RuntimeError("dispatch failed")
        self.color = "green"
        return {"issued": True}


class Vision:
    size = (96, 96)

    def __init__(self, replies):
        self.replies = iter(replies)
        self.log = []
        self.point = "485,411"
        self.before = None
        self.mismatch = False

    def ask(self, image, prompt, maxout):
        self.log.append(prompt)
        if prompt.startswith("Use ONLY"):
            raw = str(image.getpixel((0, 0)))
        elif prompt.startswith("Locate"):
            raw = self.point
        else:
            if self.before:
                f, self.before = self.before, None
                f()
            raw = next(self.replies)
        return dict(
            raw=raw,
            ntokens=5,
            frame="wrong"
            if self.mismatch
            else hashlib.sha256(image.tobytes()).hexdigest(),
        )


class LocalExecution(unittest.TestCase):
    def setUp(self):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        self.path = Path(d.name) / "session"
        self.src = Surface()

    def episode(self, replies, **kwargs):
        self.model = replies if isinstance(replies, Vision) else Vision(replies)
        end = run(self.path, self.src, self.model, GUIDE, Limits(**kwargs))
        self.trace = json.loads((self.path / "trace.json").read_text())
        self.assertEqual(
            (self.path / "handoff.json").exists(), end["end"] != "model_done"
        )
        return end

    def test_pixels_only_one_guide_and_receipt_barrier(self):
        end = self.episode(["RIGHT blank area", "WAIT", "DONE"])
        self.assertEqual(end["end"], "model_done")
        self.assertEqual(self.src.sent, [("RIGHT", (58, 39))])
        frames = list(
            map(json.loads, (self.path / "stream.jsonl").read_text().splitlines())
        )
        self.assertEqual(len(frames), end["frames"])
        first, wait, done = self.trace
        self.assertGreater(first["guard"], first["seq"])
        self.assertEqual(first["finished"], wait["barrier"])
        self.assertGreater(frames[wait["seq"] - 1]["start"], first["finished"])
        self.assertGreater(frames[done["seq"] - 1]["start"], wait["policy_end"])
        self.assertEqual(done["policy"]["observation"]["raw"], "(0, 128, 0)")
        for r in self.trace:
            self.assertIn(GUIDE.splitlines()[1], r["policy"]["prompt"])
            self.assertEqual(r["policy"]["frame"], r["frame"])
        self.assertNotIn("private", " ".join(self.model.log))
        self.assertNotIn(GUIDE.splitlines()[1], first["position"]["prompt"])
        self.assertIn("blank area", first["position"]["prompt"])
        self.assertFalse((self.path / "assessment.json").exists())
        self.assertTrue(
            assess(self.path, observed_at=ms(), matched=True, evidence={"fresh": 1})[
                "accepted"
            ]
        )

    def test_false_done_and_stale_proof(self):
        end = self.episode(["DONE"], actions=0)
        with self.assertRaises(ValueError):
            assess(
                self.path,
                observed_at=end["finished"],
                matched=True,
                evidence={"fresh": 0},
            )
        result = assess(
            self.path, observed_at=ms(), matched=False, evidence={"fresh": 1}
        )
        self.assertFalse(result["accepted"])
        self.assertIn(
            "POSTCONDITION_MISMATCH", (self.path / "handoff.json").read_text()
        )
        with self.assertRaises(FileExistsError):
            assess(self.path, observed_at=ms(), matched=True, evidence={"fresh": 2})

    def test_handoff_is_not_a_completed_goal(self):
        self.assertEqual(self.episode(["HANDOFF"])["end"], "handoff")
        self.assertFalse(
            assess(self.path, observed_at=ms(), matched=True, evidence={"fresh": 1})[
                "accepted"
            ]
        )

    def change(self):
        self.src.replace.set()
        self.assertTrue(self.src.seen.wait(2))

    def stale(self, first):
        model = Vision([first, "HANDOFF"])
        model.before = self.change
        self.assertEqual(self.episode(model)["end"], "handoff")
        self.assertEqual(self.trace[0]["status"], "superseded")
        self.assertEqual(self.trace[1]["history"], [])
        self.assertGreater(self.trace[1]["seq"], self.trace[0]["seq"])
        self.assertEqual(self.src.sent, [])

    def test_stale_point(self):
        self.stale("CLICK requested item")

    def test_stale_done(self):
        self.stale("DONE")

    def test_change_during_safety_check(self):
        def permit(*args):
            self.change()
            return True

        self.src.permit = permit
        self.assertEqual(self.episode(["CLICK one", "HANDOFF"])["end"], "handoff")
        self.assertEqual(self.trace[0]["status"], "superseded")
        self.assertEqual(self.src.sent, [])

    def test_cancellation_before_send(self):
        self.src.permit = lambda *_: ((self.path / "STOP").touch() or True)
        self.assertEqual(self.episode(["CLICK one"])["reason"], "CANCELLED")
        self.assertFalse(self.src.sent)

    def test_capture_failure_is_terminal(self):
        def fail(*_):
            raise OSError("no stream")

        self.src.receive = fail
        self.assertEqual(self.episode([])["end"], "error")
        self.assertFalse(self.src.sent)

    def test_dispatch_failure_is_not_retried(self):
        self.src.fail = True
        self.assertEqual(self.episode(["CLICK a", "CLICK a"])["end"], "error")
        self.assertEqual(len(self.src.sent), 1)
        self.assertEqual(self.trace[0]["status"], "sending")

    def test_only_boolean_guard(self):
        self.src.allowed = (31, 26)
        self.assertEqual(self.episode(["CLICK one"])["reason"], "INVALID_GUARD")
        self.assertFalse(self.src.sent)

    def test_reject_without_resolving(self):
        self.src.allowed = False
        self.assertEqual(self.episode(["CLICK a", "RIGHT b"])["end"], "guard_stop")
        self.assertFalse(self.src.sent)

    def test_repeat_counts_across_waits(self):
        r = self.episode(["CLICK a", "WAIT", "CLICK a", "WAIT", "WAIT", "CLICK a"])
        self.assertEqual((r["end"], len(self.src.sent)), ("repeat_limit", 2))

    def test_last_turn_is_read_only(self):
        self.assertEqual(self.episode(["CLICK a"], decisions=1)["end"], "input_budget")
        self.assertFalse(self.src.sent)

    def test_model_cannot_change_frame(self):
        model = Vision(["DONE"])
        model.mismatch = True
        self.assertEqual(self.episode(model)["reason"], "MODEL_FRAME_MISMATCH")

    def test_wrong_format(self):
        self.assertEqual(self.episode(["CLICK a\nCLICK b"])["end"], "invalid_output")
        self.assertFalse(self.src.sent)

    def test_invalid_coordinate(self):
        model = Vision(["CLICK a"])
        model.point = "1000,12"
        self.assertEqual(self.episode(model)["end"], "invalid_point")
        self.assertFalse(self.src.sent)

    def test_new_run_cannot_clobber_evidence(self):
        self.episode(["WAIT"], decisions=1)
        with self.assertRaises(FileExistsError):
            run(self.path, self.src, self.model, GUIDE)


class Boundaries(unittest.TestCase):
    def test_motion_exception_only_covers_isolated_small_changes_away_from_target(self):
        def frame(img):
            return Frame(
                1, 0, 1, img, (1,), hashlib.sha256(img.tobytes()).hexdigest(), {}
            )

        a = Image.new("RGB", (800, 600))
        b = a.copy()
        b.paste("white", (28, 28, 32, 32))
        point = (500, 400)
        corner = (0, 0, 100, 100)
        self.assertTrue(drift(frame(a), frame(b), point))
        self.assertFalse(drift(frame(a), frame(b), point, motion_region=corner))
        self.assertTrue(drift(frame(a), frame(b), None, motion_region=corner))
        self.assertTrue(drift(frame(a), frame(b), (110, 50), motion_region=corner))
        b.paste("white", (150, 140, 153, 143))
        self.assertTrue(drift(frame(a), frame(b), point, motion_region=corner))
        b = a.copy()
        b.paste("white", corner)
        self.assertTrue(drift(frame(a), frame(b), point, motion_region=corner))

    def test_changed_digit_and_foreground(self):
        def frame(i, ident=(1,)):
            return Frame(1, 0, 1, i, ident, hashlib.sha256(i.tobytes()).hexdigest(), {})

        x = Image.new("RGB", (829, 609))
        y = x.copy()
        y.paste("white", (755, 83, 758, 86))
        self.assertTrue(drift(frame(x), frame(y), None))
        self.assertTrue(drift(frame(x), frame(x, (2,)), None))
        y = x.copy()
        y.paste("white", (0, 0, 2, 2))
        self.assertFalse(drift(frame(x), frame(y), None))
        y = x.copy()
        y.paste((87, 87, 87), (319, 95, 322, 98))
        self.assertTrue(drift(frame(x), frame(y), (27, 34)))

    def test_parse_only_one_operation(self):
        for bad in (
            "LEFT blue",
            "WAIT now",
            "CLICK",
            "RIGHT x | DONE",
            "CLICK x\nCLICK y",
        ):
            self.assertIsNone(parse(bad, ""))
        for bad in ("10.5,2", "-1,2", "1000,1", "20,1 click", "1,2,3"):
            self.assertIsNone(parsepoint(bad, (123, 100)))
        self.assertEqual(parsepoint("999, 0", (123, 100)), (122, 0))
        self.assertEqual(parsepoint("[165, 227]", (768, 576)), (127, 131))
        for bad in (
            "[165,227",
            "165,227]",
            "[[1,2]]",
            "[1000,0]",
            "[1,2] CLICK",
            "1,\n2",
        ):
            self.assertIsNone(parsepoint(bad, (768, 576)))

    def test_memory_only_counts_unchanged_self_readings(self):
        h = [
            dict(op="CLICK", observed="blue", target="secret"),
            dict(op="WAIT", observed="blue"),
        ]
        self.assertIn("Already waited: yes", memory(h, "blue"))
        self.assertNotIn("secret", memory(h, "blue"))
        self.assertEqual(memory(h, "red"), memory([], "red"))

    def test_limits(self):
        for kw in (
            dict(decisions=0),
            dict(repeat=-1),
            dict(seconds=float("nan")),
            dict(actions=-1),
        ):
            with self.assertRaises(ValueError):
                Limits(**kw)
