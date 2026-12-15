"""Transport, desktop, artifact and cancellation boundaries, without live input."""

import hashlib
import io
import json
import os
from contextlib import ExitStack
from datetime import datetime, timezone
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

from PIL import Image, ImageDraw, ImageFont

from . import models
from .loop import Controller
from .view import View
from .ppocr import PPOCR
from .runtime import Run, Stop
from .windows import Binding, Frame, Windows, api


class Reply(io.BytesIO):
    def __init__(self, payload, status=200, location=None):
        super().__init__(json.dumps(payload).encode())
        self.status = status
        self.headers = {"Location": location}


class Boundary(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        with patch.object(Path, "home", return_value=Path(scratch.name)):
            self.run = Run(30)
        self.run.event = Mock()
        self.client = Windows.__new__(Windows)
        self.client.binding = Binding(
            "Demo.exe", 123, r"C:\Demo.exe", "Demo.exe", "f" * 64
        )
        self.client.initial_exe = self.client.initial_generation = None
        self.client.rules_seen = {"demo.exe": ("Demo.exe", "f" * 64)}
        self.client.size = (320, 180)
        self.client.run = self.run
        self.client.seen = set()
        self.client.origin = "http://unit.invalid"
        self.client.client = Mock()
        self.fp = self.run.path / "test.jpeg"
        Image.new("RGB", self.client.size).save(self.fp)
        self.d = dict(
            id="a",
            created_at=datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"),
            foreground=dict(
                process_id=123,
                executable_name="Demo.exe",
                executable_path=r"C:\Demo.exe",
            ),
            rule=dict(
                status="matched",
                schemaVersion=7,
                id="Demo.exe",
                generation=self.client.binding.generation,
            ),
            width=320,
            height=180,
            image_path=str(self.fp),
            profile="native-jpeg",
            sha256=hashlib.sha256(self.fp.read_bytes()).hexdigest(),
        )
        self.location = "/v1/action-invocations/act_1"
        self.accepted = dict(
            invocationId="act_1", stop=dict(method="POST", url=self.location + "/stop")
        )

    def test_capture_identity_and_freshness(self):
        for changes, code in [
            (
                dict(foreground=dict(self.d["foreground"], process_id=124)),
                "FOREGROUND_CHANGED",
            ),
            (dict(rule=dict(self.d["rule"], generation="e" * 64)), "RULE_CHANGED"),
            (dict(created_at="2000-01-01T00:00:00Z"), "STALE_CAPTURE"),
            (dict(sha256="0" * 64), "CAPTURE_INTEGRITY"),
            (dict(width=640), "DISPLAY_CHANGED"),
        ]:
            with self.subTest(code), self.assertRaisesRegex(Stop, code):
                self.client.accept(dict(self.d, **changes, id=code), time.monotonic())
        self.client.accept(self.d, time.monotonic())
        with self.assertRaisesRegex(Stop, "INVALID_CAPTURE"):
            self.client.accept(self.d, time.monotonic())

    def test_unmatched_start_has_no_rule_dependencies(self):
        self.client.binding = None
        self.client.rules_seen.clear()
        self.client.get = Mock(side_effect=AssertionError)
        data = dict(self.d, rule=dict(status="unmatched"))
        self.client.initial_exe = "Other.exe"
        with self.assertRaisesRegex(Stop, "FOREGROUND_CHANGED"):
            self.client.accept(data, time.monotonic())
        self.client.initial_exe = "Demo.exe"
        self.client.initial_generation = "f" * 64
        with self.assertRaisesRegex(Stop, "RULE_CHANGED"):
            self.client.accept(data, time.monotonic())
        self.client.initial_exe = self.client.initial_generation = None
        frame = self.client.accept(data, time.monotonic())
        self.client.installation()
        self.assertIsNone(frame.binding.rule_id)
        self.assertEqual(frame.binding.pid, 123)
        self.client.get.assert_not_called()

    def test_unknown_or_inconsistent_metadata_cannot_enable_generic_input(self):
        for rule in (
            {},
            dict(status="error"),
            dict(status="unmatched", id="Demo.exe"),
            dict(self.d["rule"], id="Other.exe"),
        ):
            with self.subTest(rule=rule), self.assertRaisesRegex(Stop, "RULE_CHANGED"):
                Binding.from_capture(self.d["foreground"], rule)
        for fg in (dict(process_id=True), dict(executable_path=r"C:\Other.exe")):
            with self.assertRaisesRegex(Stop, "FOREGROUND_CHANGED"):
                Binding.from_capture(
                    dict(self.d["foreground"], **fg), dict(status="unmatched")
                )

    def test_switch_only_between_turns_and_recheck_on_return(self):
        start = self.client.accept(self.d, time.monotonic())
        other = dict(
            self.d,
            id="b",
            rule=dict(status="unmatched"),
            foreground=dict(
                process_id=234,
                executable_name="Other.exe",
                executable_path=r"C:\Other.exe",
            ),
        )
        self.client.idle = Mock()
        self.client.invoke = Mock()
        status = dict(
            ruleId="Demo.exe",
            generation="f" * 64,
            schemaVersion=7,
            supportsExpectedRule=True,
            activeInvocations=[],
        )
        catalog = dict(ruleId="Demo.exe", generation="f" * 64, actions=[])
        self.client.get = Mock(
            side_effect=[
                status,
                status,
                dict(catalog, generation="e" * 64),
                status,
                catalog,
            ]
        )
        with patch.object(
            self.client,
            "capture",
            side_effect=lambda: self.client.accept(other, time.monotonic()),
        ):
            with self.assertRaisesRegex(Stop, "FOREGROUND_CHANGED"):
                self.client.press_key(start, "a")
        self.client.invoke.assert_not_called()
        self.assertIs(self.client.binding, start.binding)
        second = self.client.accept(other, time.monotonic(), next_turn=True)
        self.assertIsNone(second.binding.rule_id)
        for invalid in [
            dict(status="unmatched"),
            dict(self.d["rule"], generation="e" * 64),
        ]:
            with self.assertRaisesRegex(Stop, "RULE_CHANGED"):
                self.client.accept(
                    dict(self.d, rule=invalid), time.monotonic(), next_turn=True
                )
        back = dict(
            self.d,
            rule=dict(self.d["rule"], actions=dict(url="/v3/rules/Demo.exe/actions")),
        )
        with self.assertRaisesRegex(Stop, "CATALOG_CHANGED"):
            self.client.accept(dict(back, id="c"), time.monotonic(), next_turn=True)
        self.assertIs(self.client.binding, second.binding)
        third = self.client.accept(dict(back, id="d"), time.monotonic(), next_turn=True)
        self.assertEqual(start.binding, third.binding)
        with self.assertRaisesRegex(Stop, "FOREGROUND_CHANGED"):
            self.client.press_key(start, "a")
        self.client.invoke.assert_not_called()

    def test_stop_sentinel(self):
        (self.run.path / "STOP").touch()
        with self.assertRaisesRegex(Stop, "STOP_REQUESTED") as error:
            self.client.submit("pointer", {})
        self.assertEqual(error.exception.state, "CANCELLED")
        self.client.client.open.assert_not_called()

    @patch.object(api, "request")
    def test_status_not_input_replayed(self, request):
        request.side_effect = [
            Reply(self.accepted, 202, self.location),
            Reply(dict(invocationId="act_1", state="RUNNING")),
            Reply(dict(invocationId="act_1", state="COMPLETED")),
        ]
        result = self.client.submit("pointer", {})
        self.assertEqual(result["invocationId"], "act_1")
        self.assertEqual(
            [c.args[1] for c in request.call_args_list], ["POST", "GET", "GET"]
        )

    @patch.object(api, "request")
    def test_cancel_after_accepted(self, request):
        request.side_effect = [
            Reply(self.accepted, 202, self.location),
            Reply(dict(invocationId="act_1", state="RUNNING")),
            Reply({}, 202),
        ]
        self.run.pause = Mock(side_effect=Stop("STOP_REQUESTED", "CANCELLED"))
        with self.assertRaisesRegex(Stop, "STOP_REQUESTED"):
            self.client.submit("pointer", {})
        self.assertEqual(
            request.call_args.args[1:3],
            ("POST", self.client.origin + self.location + "/stop"),
        )
        self.assertEqual(request.call_count, 3)

    @patch.object(api, "request")
    def test_no_untrusted_status_location(self, request):
        request.return_value = Reply(self.accepted, 202, "/v1/something-else")
        with self.assertRaisesRegex(Stop, "INPUT_LOCATION"):
            self.client.submit("key", {})
        request.assert_called_once()

    def test_pointer_readback_checks_units(self):
        self.client.submit = Mock(
            return_value=dict(
                invocationId="act_2",
                state="COMPLETED",
                actionId="windows/direct-pointer-input",
                runtime="windows-pointer-action-v1",
                output=dict(
                    backend="sendinput-pointer",
                    schemaVersion=1,
                    operation="click",
                    foreground=self.client.binding.identity,
                    coordinateSpace="native-primary-screen",
                    screenX=165,
                    screenY=42,
                    screenWidth=320,
                    screenHeight=180,
                ),
            )
        )
        self.client.invoke("click", (165, 42))
        sent = self.client.submit.call_args.args[1]
        self.assertEqual((sent["x"], sent["y"]), (165, 42))
        self.assertEqual(sent["expectedForeground"], self.client.binding.identity)
        self.client.submit.return_value["output"]["screenWidth"] = 640
        with self.assertRaisesRegex(Stop, "INPUT_DISPLAY"):
            self.client.invoke("click", (165, 42))

    def test_key_press_is_foreground_bound_and_read_back(self):
        self.client.submit = Mock(
            return_value=dict(
                invocationId="act_k",
                state="COMPLETED",
                actionId="windows/direct-key-input",
                runtime="windows-key-action-v1",
                output=dict(
                    backend="sendinput",
                    schemaVersion=1,
                    operation="press",
                    foreground=self.client.binding.identity,
                    key="Key_Enter",
                    holdMs=60,
                ),
            )
        )
        self.client.invoke("press", key="Enter")
        kind, payload = self.client.submit.call_args.args
        self.assertEqual(kind, "key")
        self.assertEqual(payload["key"], "Key_Enter")
        self.assertEqual(payload["expectedForeground"], self.client.binding.identity)
        self.client.submit.return_value["output"]["key"] = "Key_Win"
        self.client.invoke("press", key="Meta")
        kind, payload = self.client.submit.call_args.args
        self.assertEqual(kind, "key")
        self.assertEqual(payload["key"], "Key_Win")
        self.assertEqual(payload["holdMs"], 60)
        self.assertEqual(payload["expectedForeground"], self.client.binding.identity)
        with self.assertRaisesRegex(Stop, "INPUT_KEY"):
            self.client.invoke("press", key="Tab")

    def test_stale_scene_blocks_input(self):
        self.client.installation = Mock()
        self.client.idle = Mock()
        self.client.invoke = Mock()
        self.client.capture = Mock(
            return_value=Frame(
                Image.new("RGB", (320, 180), "white"),
                "fresh",
                time.monotonic(),
                self.client.binding,
            )
        )
        with self.assertRaisesRegex(Stop, "STALE_PROPOSAL"):
            self.client.dispatch(
                Frame(Image.new("RGB", (320, 180)), "old", 0, self.client.binding),
                "map_select",
                (180, 40),
                Mock(),
            )
        with self.assertRaisesRegex(Stop, "STALE_PROPOSAL"):
            self.client.press_key(
                Frame(Image.new("RGB", (320, 180)), "old", 0, self.client.binding),
                "Escape",
            )
        self.client.invoke.assert_not_called()


@unittest.skipUnless(
    os.environ.get("PPOCR_BUNDLE"), "set PPOCR_BUNDLE for real pinned CPU inference"
)
class Inference(unittest.TestCase):
    binding = Binding("Demo.exe", 123, r"C:\Demo.exe")

    def test_detector_and_recognizer_on_odd_width(self):
        run = Mock()
        reader = PPOCR(run, Path(os.environ["PPOCR_BUNDLE"]))
        image = Image.new("RGB", (1366, 768), "#161923")
        draw = ImageDraw.Draw(image)
        font = ImageFont.load_default(size=22)
        draw.text((750, 610), "Continue", fill="white", font=font)
        draw.text((890, 554), "Cancel", fill="white", font=font)
        c = dict(text="Continue", poi=[8, 10])
        frame = Frame(image, "fixture", 0, self.binding)
        result = reader.resolve(frame, c, 1, "offline")
        far = reader.resolve(frame, dict(c, poi=[1, 1]), 1, "offline")
        self.assertEqual(far.region, View.full(image.size))
        self.assertLess(abs(far.center[0] - result.center[0]), 5)
        x, y = result.center
        self.assertTrue(780 < x < 820 and 615 < y < 632)
        with self.assertRaisesRegex(Stop, "TEXT_NOT_FOUND"):
            reader.resolve(frame, dict(c, text="Cont"), 1, "offline")
        draw.text((750, 554), "Continue", fill="white", font=font)
        with self.assertRaisesRegex(Stop, "TEXT_AMBIGUOUS"):
            reader.resolve(frame, c, 1, "offline")

    def test_rejects_unknown_artifact(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "ppocrv6-small-det.onnx").write_bytes(b"not a model")
            with self.assertRaisesRegex(Stop, "PPOCR_ARTIFACT_MISMATCH"):
                PPOCR(Mock(), root).load()

    def test_full_loop_with_synthetic_transport(self):
        initial = Image.new("RGB", (1366, 768), "#161923")
        ImageDraw.Draw(initial).text(
            (750, 610), "Continue", fill="white", font=ImageFont.load_default(size=22)
        )
        finished = Image.new("RGB", initial.size, "#175321")
        ImageDraw.Draw(finished).text(
            (220, 200),
            "Destination",
            fill="white",
            font=ImageFont.load_default(size=36),
        )

        def response(turn, options):
            args = dict(view=turn, observation="fixture", steps=options)
            call = dict(
                name="propose",
                type="function_call",
                call_id=f"call_{turn}",
                status="completed",
                arguments=json.dumps(args),
            )
            return json.dumps(
                dict(
                    type="response.done",
                    response=dict(
                        status="completed", usage=dict(total_tokens=10), output=[call]
                    ),
                )
            )

        def decision(*answers):
            r = Mock(status_code=200)
            r.json.return_value = dict(usage=dict(total_tokens=5), answers=answers)
            return r

        with ExitStack() as stack:
            run = Mock()
            run.path = Path(stack.enter_context(tempfile.TemporaryDirectory()))
            run.check.return_value = 30
            ws = stack.enter_context(
                patch.object(models, "connect")
            ).return_value.__enter__.return_value
            http = stack.enter_context(
                patch.object(models.httpx, "Client")
            ).return_value.__enter__.return_value
            ws.recv.side_effect = [
                json.dumps(
                    dict(type="session.created", session=dict(model=models.REALTIME))
                ),
                json.dumps(dict(type="session.updated")),
                response(
                    1,
                    [
                        dict(tool="press_key", key="Tab", target="focus"),
                        dict(tool="activate", target="Continue", poi=[8, 10]),
                    ],
                ),
                response(3, [dict(tool="finish", target="destination visible")]),
            ]
            http.post.side_effect = [
                decision(
                    dict(type="predicate", name="evidence", probability=0.97),
                ),
            ]
            model = models.Models(
                run,
                stack,
                "synthetic",
                "Go to destination",
                500,
                completion_check="Destination visible",
            )
            host = Windows.__new__(Windows)
            host.run = run
            host.binding = self.binding
            host.installation = Mock()
            host.idle = Mock()
            host.invoke = Mock()
            output_frames = iter(
                [
                    (initial, "key-check"),
                    (initial, "focused"),
                    (initial, "preflight"),
                    (finished, "after"),
                    (finished, "proof"),
                ]
            )
            host.capture = lambda **kwargs: Frame(
                *next(output_frames), time.monotonic(), self.binding
            )
            controller = Controller(
                run,
                host,
                model,
                "apply",
                2,
                2,
                ocr=PPOCR(run, Path(os.environ["PPOCR_BUNDLE"])),
            )
            controller.execute(Frame(initial, "first", time.monotonic(), self.binding))
            self.assertEqual(host.invoke.call_count, 2)
            self.assertEqual(host.invoke.call_args_list[0].args, ("press",))
            op, point = host.invoke.call_args.args
            self.assertEqual(op, "click")
            self.assertTrue(780 < point[0] < 820 and 615 < point[1] < 632)
            self.assertEqual(http.post.call_count, 1)
            body = http.post.call_args.kwargs["json"]
            self.assertNotIn("Go to destination", json.dumps(body))
            self.assertEqual(
                body["input"][0]["content"][-1]["data"],
                {"expected": "Destination visible"},
            )
            evidence = [
                c.kwargs["capture"]
                for c in run.event.call_args_list
                if c.args[0] in ("ocr.matched", "resolver.local")
            ]
            self.assertEqual(evidence, ["focused", "preflight"])
            run.event.assert_called_with(
                "verified", capture="proof", claim="destination visible"
            )
            sent = [json.loads(c.args[0]) for c in ws.send.call_args_list]
            self.assertEqual(sent[0]["session"]["output_modalities"], ["text"])
            self.assertEqual(
                [
                    m["item"]["call_id"]
                    for m in sent
                    if m.get("item", {}).get("type") == "function_call_output"
                ],
                ["call_1"],
            )
