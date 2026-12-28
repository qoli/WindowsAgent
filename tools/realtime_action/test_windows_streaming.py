"""Exercise the real streaming threads and Windows transport with synthetic I/O."""

from __future__ import annotations

import hashlib
import io
import json
import os
import tempfile
import threading
import time
import unittest
from contextlib import ExitStack, redirect_stderr, redirect_stdout
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from PIL import Image

from .streaming import Limits, WindowsScope, run_windows
from .streaming import __main__ as cli
from . import windows

GUIDE = "Read the secret label.\nChoose one button in the private plan."
CONDITION = "The panel is green."
EXE = "Fixture.exe"
GEN = "ab" * 32
OTHER = "Panel.exe"
PANEL = dict(processId=93, executableName=OTHER, executablePath=r"C:\Test\Panel.exe")
IDENTITY = dict(processId=42, executableName=EXE, executablePath=r"C:\Test\Fixture.exe")


class Vision:
    size = (96, 96)

    def __init__(self):
        self.proposals = iter(["DONE"])
        self.prompts = []
        self.checks = []
        self.reply = dict(raw="YES", ntokens=1)

    def ask(self, image, prompt, maxout):
        self.prompts.append(prompt)
        if prompt.startswith("Use ONLY"):
            text = "actor reading"
        elif prompt.startswith("Locate"):
            text = "500,500"
        else:
            text = next(self.proposals)
        return dict(
            raw=text, ntokens=4, frame=hashlib.sha256(image.tobytes()).hexdigest()
        )

    def fresh(self):
        def ask(image, prompt, maxout):
            self.checks.append(prompt)
            return {"frame": hashlib.sha256(image.tobytes()).hexdigest(), **self.reply}

        return SimpleNamespace(ask=ask)


class Transport:
    """Only the helper process and HTTP boundary are simulated."""

    def __init__(self):
        self.captures = []
        self.posts = []
        self.gets = []
        self.color = "red"
        self.foreground = IDENTITY
        self.cursor = (0, 0)
        self.rule = {"status": "unmatched"}
        self.paint = lambda image: None
        self.on_capture = lambda data, root: None
        self.on_input = lambda status: None

    def capture(self, command, **kwargs):
        time.sleep(0.003)
        root = Path(command[command.index("--output-dir") + 1])
        self.captures.append(command)
        n = len(self.captures)
        path = root / f"go-capture-{n}.png"
        image = Image.new("RGB", (160, 120), self.color)
        self.paint(image)
        image.save(path)
        data = dict(
            profile="native-png",
            format="png",
            include_cursor=False,
            id=f"cap_{n}",
            image_path=str(path),
            bytes=path.stat().st_size,
            sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
            created_at=datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"),
            width=160,
            height=120,
            monitor=dict(device_name="primary", width=160, height=120),
            foreground=dict(
                process_id=self.foreground["processId"],
                executable_name=self.foreground["executableName"],
                executable_path=self.foreground["executablePath"],
            ),
            rule=self.rule,
        )
        self.on_capture(data, root)
        return SimpleNamespace(returncode=0, stdout=json.dumps(data).encode())

    def request(self, client, method, url, timeout, context, payload=None):
        def reply(body, status=200, location=None):
            response = io.BytesIO(json.dumps(body).encode())
            response.status = status
            response.headers = {"Location": location}
            return response

        if method == "POST":
            if not url.endswith("/v1/pointer-inputs/invoke"):
                raise AssertionError(url)
            self.posts.append(payload)
            invocation = f"act_{len(self.posts)}"
            return reply(
                dict(invocationId=invocation),
                202,
                "/v1/action-invocations/" + invocation,
            )
        self.gets.append(url)
        if url.endswith("/status"):
            return reply(
                dict(
                    ruleId=EXE,
                    generation=GEN,
                    schemaVersion=7,
                    supportsExpectedRule=True,
                    activeInvocations=[],
                )
            )
        if url.endswith("/actions"):
            return reply(dict(ruleId=EXE, generation=GEN, actions=[]))
        p = self.posts[-1]
        op = p["operation"]
        if op != "state":
            self.cursor = p["x"], p["y"]
            self.color = "green"
        x, y = self.cursor
        out = dict(
            schemaVersion=1,
            operation=op,
            foreground=self.foreground,
            coordinateSpace="native-primary-screen",
            screenWidth=160,
            screenHeight=120,
            screenX=x,
            screenY=y,
            backend="getcursorpos-getasynckeystate"
            if op == "state"
            else "sendinput-pointer",
        )
        if op != "state":
            out.update(
                button="RIGHT" if op == "right-click" else "LEFT", holdMs=p["holdMs"]
            )
        if op != "click":
            out.update(
                observed=dict(
                    x=x, y=y, leftDown=False, middleDown=False, rightDown=False
                )
            )
        status = dict(
            invocationId=url.split("/")[-1],
            runtime="windows-pointer-action-v1",
            actionId="windows/direct-pointer-input",
            state="COMPLETED",
            output=out,
            watch=dict(afterCursor=93),
        )
        self.on_input(status)
        return reply(status)

    @property
    def clicks(self):
        return [p for p in self.posts if p["operation"] != "state"]


class WindowsEpisode(unittest.TestCase):
    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        work = stack.enter_context(tempfile.TemporaryDirectory())
        self.root = Path(work) / "episode"
        self.helper = Path(work) / "capture_go_agent.py"
        self.helper.touch()
        self.vision = Vision()
        self.io = Transport()
        stack.enter_context(
            patch.dict(os.environ, WINDOWS_AGENT_HTTP_ORIGIN="http://test.invalid")
        )
        stack.enter_context(patch.object(windows.subprocess, "run", self.io.capture))
        stack.enter_context(patch.object(windows.api, "request", self.io.request))

    def run_once(
        self,
        *ops,
        region=None,
        pid=42,
        generation=None,
        extra=(),
        decisions=18,
        motion=None,
    ):
        return run_windows(
            self.root,
            self.helper,
            WindowsScope(EXE, generation, ops, region, pid, extra, motion),
            self.vision,
            GUIDE,
            CONDITION,
            Limits(actions=len(ops), decisions=decisions),
        )

    def read(self, name):
        return json.loads((self.root / name).read_text())

    def test_read_only_fresh_verification(self):
        self.io.color = "green"
        result = self.run_once()
        self.assertTrue(result["accepted"], result)
        self.assertFalse(self.io.posts)
        self.assertEqual(result["inputs"], 0)
        for command in self.io.captures:
            self.assertIn("--no-auto-restart", command)
            self.assertIn("--no-cursor", command)
            self.assertIn("native-png", command)
        self.assertFalse(list(self.root.glob("go-capture-*")))
        self.assertEqual(len(self.vision.checks), 1)
        prompt = self.vision.checks[0]
        self.assertIn(CONDITION, prompt)
        for hidden in ("secret", "private plan", "actor reading", "DONE", "CLICK", EXE):
            self.assertNotIn(hidden, prompt)
        self.assertNotIn(CONDITION, " ".join(self.vision.prompts))
        proof = self.read("proof.json")
        self.assertGreater(proof["start"], self.read("end.json")["finished"])
        frames = list(
            map(json.loads, (self.root / "stream.jsonl").read_text().splitlines())
        )
        self.assertNotIn(proof["source_id"], {f["source_id"] for f in frames})
        self.assertEqual(proof["frame"], frames[0]["frame"])
        self.assertEqual(self.read("assessment.json")["evidence"]["capture"], proof)
        with Image.open(self.root / "proof.png") as im:
            self.assertEqual(hashlib.sha256(im.tobytes()).hexdigest(), proof["frame"])

    def test_pointer_payload_receipt_and_matched_rule(self):
        self.io.rule = dict(
            status="matched",
            id=EXE,
            generation=GEN,
            schemaVersion=7,
            actions=dict(url="/v3/rules/Fixture.exe/actions"),
        )
        self.vision.proposals = iter(["CLICK first", "RIGHT next", "DONE"])
        result = self.run_once(
            "CLICK", "RIGHT", region=(80, 60, 81, 61), generation=GEN
        )
        self.assertTrue(result["accepted"], result)
        self.assertEqual(result["completed_inputs"], 2)
        self.assertEqual(
            [p["operation"] for p in self.io.clicks], ["click", "right-click"]
        )
        for p in self.io.clicks:
            self.assertEqual(p["expectedForeground"], IDENTITY)
            self.assertEqual((p["x"], p["y"], p["holdMs"]), (80, 60, 60))
        self.assertEqual(sum(u.endswith("/status") for u in self.io.gets), 4)
        self.assertEqual(sum(u.endswith("/actions") for u in self.io.gets), 1)
        first, second, done = self.read("trace.json")
        self.assertEqual(first["receipt"]["watch"]["afterCursor"], 93)
        self.assertEqual(second["receipt"]["output"]["button"], "RIGHT")
        self.assertEqual(done["status"], "model_done")
        self.assertEqual(second["barrier"], first["finished"])

    def test_read_only_rejects_click_without_state_request(self):
        self.vision.proposals = iter(["CLICK first"])
        self.assertEqual(self.run_once()["end"], "input_budget")
        self.assertFalse(self.io.posts)
        self.assertFalse(self.vision.checks)

    def test_scope_veto_no_substitution(self):
        self.vision.proposals = iter(["RIGHT first", "CLICK second"])
        self.assertEqual(
            self.run_once("CLICK", region=(0, 0, 80, 60))["end"], "guard_stop"
        )
        self.assertFalse(self.io.clicks)
        self.assertFalse(self.vision.checks)

    def test_untrusted_initial_pid(self):
        self.assertEqual(self.run_once("CLICK", pid=43)["reason"], "FOREGROUND_CHANGED")
        self.assertFalse(self.io.posts)

    def test_preflight_content_change(self):
        def change(data, root):
            if (
                threading.current_thread() is threading.main_thread()
                and self.io.color == "red"
            ):
                self.io.color = "blue"
                path = Path(data["image_path"])
                Image.new("RGB", (160, 120), "blue").save(path)
                data.update(
                    sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
                    bytes=path.stat().st_size,
                )

        self.io.on_capture = change
        self.vision.proposals = iter(["CLICK old", "CLICK fresh", "DONE"])
        result = self.run_once("CLICK")
        self.assertTrue(result["accepted"], result)
        self.assertEqual((result["inputs"], len(self.io.clicks)), (1, 1))
        stale, fresh, _ = self.read("trace.json")
        self.assertEqual(
            (stale["status"], stale["discard"]), ("superseded", "SCENE_CHANGED")
        )
        self.assertNotIn("sent", stale)
        self.assertNotEqual(stale["frame"], fresh["frame"])
        self.assertEqual(fresh["history"], [])
        self.assertEqual(fresh["action"]["target"], "fresh")

    def test_round_trip_renews_binding_and_retains_budget(self):
        self.io.rule = dict(
            status="matched",
            id=EXE,
            generation=GEN,
            schemaVersion=7,
            actions=dict(url="/v3/rules/Fixture.exe/actions"),
        )
        matched = self.io.rule

        def switch(status):
            op = status["output"]["operation"]
            if op == "click":
                self.io.foreground = PANEL
                self.io.rule = dict(status="unmatched")
            elif op == "right-click":
                self.io.foreground = IDENTITY
                self.io.rule = matched

        self.io.on_input = switch
        self.vision.proposals = iter(["CLICK first", "RIGHT second", "DONE"])
        result = self.run_once("CLICK", "RIGHT", extra=(OTHER,), generation=GEN)
        self.assertTrue(result["accepted"], result)
        self.assertEqual(
            [p["expectedForeground"] for p in self.io.clicks], [IDENTITY, PANEL]
        )
        self.assertEqual([r["history"] for r in self.read("trace.json")], [[], [], []])
        self.assertEqual(len(self.read("end.json")["history"]), 2)
        self.assertEqual(self.read("proof.json")["foreground_epoch"], 3)
        self.assertEqual(sum(u.endswith("/actions") for u in self.io.gets), 2)
        self.assertEqual(result["inputs"], 2)

    def test_foreground_switch_does_not_replenish_actions(self):
        def switch(status):
            if status["output"]["operation"] == "click":
                self.io.foreground = PANEL

        self.io.on_input = switch
        self.vision.proposals = iter(["CLICK first", "CLICK second"])
        result = self.run_once("CLICK", extra=(OTHER,))
        self.assertEqual((result["end"], result["inputs"]), ("input_budget", 1))
        self.assertEqual([r["expectedForeground"] for r in self.io.clicks], [IDENTITY])
        self.assertFalse(self.vision.checks)

    def test_transition_at_dispatch_never_moves_proposal_between_apps(self):
        def switch(data, root):
            if threading.current_thread() is threading.main_thread():
                self.io.foreground = PANEL
                data["foreground"] = dict(
                    process_id=93,
                    executable_name=OTHER,
                    executable_path=PANEL["executablePath"],
                )

        self.io.on_capture = switch
        self.vision.proposals = iter(["CLICK old", "DONE"])
        result = self.run_once("CLICK", extra=(OTHER,))
        self.assertTrue(result["accepted"], result)
        self.assertEqual(self.read("trace.json")[0]["discard"], "FOREGROUND_CHANGED")
        self.assertEqual(self.read("proof.json")["foreground"], PANEL)
        self.assertEqual(result["inputs"], 0)
        self.assertFalse(self.io.clicks)

    def test_same_pixels_after_round_trip_invalidate_old_coordinates(self):
        switched = threading.Event()
        returned = threading.Event()
        counter = 0

        def switch(data, root):
            nonlocal counter
            if switched.is_set():
                counter += 1
                if counter == 1:
                    data["foreground"] = dict(
                        process_id=93,
                        executable_name=OTHER,
                        executable_path=PANEL["executablePath"],
                    )
                elif counter >= 3:
                    returned.set()

        def decisions():
            switched.set()
            self.assertTrue(returned.wait(2))
            yield "CLICK obsolete"
            yield "DONE"

        self.io.on_capture = switch
        self.vision.proposals = decisions()
        result = self.run_once("CLICK", extra=(OTHER,))
        self.assertTrue(result["accepted"], result)
        self.assertFalse(self.io.clicks)
        stale, done = self.read("trace.json")
        self.assertEqual(stale["frame"], done["frame"])
        self.assertEqual(stale["status"], "superseded")
        self.assertEqual(self.read("proof.json")["foreground_epoch"], 3)

    def test_foreground_scope_is_strict_at_start_and_on_return(self):
        self.io.foreground = PANEL
        result = self.run_once("CLICK", extra=(OTHER,))
        self.assertEqual(result["reason"], "FOREGROUND_CHANGED")
        self.assertFalse(self.io.posts)
        for name, fg, reason in (
            (
                "unauthorized",
                dict(
                    PANEL,
                    executableName="Other.exe",
                    executablePath=r"C:\Test\Other.exe",
                ),
                "FOREGROUND_NOT_ALLOWED",
            ),
            ("pid", dict(IDENTITY, processId=95), "FOREGROUND_CHANGED"),
            (
                "path",
                dict(IDENTITY, executablePath=r"D:\Fixture.exe"),
                "FOREGROUND_CHANGED",
            ),
        ):
            with self.subTest(name=name):
                self.root = self.root.with_name(name)
                self.io.foreground = IDENTITY

                def change(status):
                    if status["output"]["operation"] == "click":
                        self.io.foreground = fg

                self.io.on_input = change
                self.vision.proposals = iter(["CLICK item", "DONE"])
                result = self.run_once("CLICK", extra=(OTHER,), pid=None)
                self.assertEqual(result["reason"], reason, result)
                self.assertFalse(self.vision.checks)

    def test_rule_generation_must_match_on_return(self):
        def change(status):
            op = status["output"]["operation"]
            if op == "click":
                self.io.foreground = PANEL
            if op == "right-click":
                self.io.foreground = IDENTITY
                self.io.rule = dict(
                    status="matched", id=EXE, generation=GEN, schemaVersion=7
                )

        self.io.on_input = change
        self.vision.proposals = iter(["CLICK open", "RIGHT close", "DONE"])
        result = self.run_once("CLICK", "RIGHT", extra=(OTHER,))
        self.assertEqual(result["reason"], "RULE_CHANGED", result)
        self.assertFalse(self.vision.checks)

    def test_proof_cannot_follow_even_an_allowed_transition(self):
        def switch(data, root):
            if (root / "end.json").exists():
                data["foreground"] = dict(
                    process_id=93,
                    executable_name=OTHER,
                    executable_path=PANEL["executablePath"],
                )

        self.io.on_capture = switch
        result = self.run_once(extra=(OTHER,))
        self.assertEqual(
            (result["stage"], result["reason"]), ("verification", "FOREGROUND_CHANGED")
        )
        self.assertFalse(self.vision.checks)

    def change_during_policy(self, paint, *proposals):
        change = threading.Event()
        published = threading.Event()
        count = 0

        def draw(image):
            nonlocal count
            if change.is_set():
                paint(image)
                count += 1
                if count >= 2:  # At least one changed frame has been published.
                    published.set()

        self.io.paint = draw
        change.set()
        self.assertTrue(published.wait(2))
        yield from proposals

    def test_isolated_motion_at_both_policy_and_dispatch(self):
        def marker(image):
            x = 18 if threading.current_thread() is threading.main_thread() else 5
            image.paste("white", (x, 4, x + 4, 8))

        self.vision.proposals = self.change_during_policy(
            marker, "CLICK stable", "DONE"
        )
        result = self.run_once("CLICK", region=(50, 36, 120, 90), motion=(0, 0, 28, 14))
        self.assertTrue(result["accepted"], result)
        self.assertEqual((result["inputs"], len(self.io.clicks)), (1, 1))
        row = self.read("trace.json")[0]
        self.assertNotEqual(row["frame"], row["guard_frame"])
        with Image.open(self.root / "preflight-1.png") as check:
            self.assertEqual(check.getpixel((18, 4)), (255, 255, 255))
            self.assertNotEqual(
                hashlib.sha256(check.tobytes()).hexdigest(), row["guard_frame"]
            )
        self.assertEqual(self.read("manifest.json")["motion_region"], [0, 0, 28, 14])

    def test_animation_does_not_hide_target_change(self):
        def marker_and_target(image):
            image.paste("white", (5, 4, 9, 8))
            image.paste("white", (79, 59, 82, 62))

        self.vision.proposals = self.change_during_policy(
            marker_and_target, "CLICK stale", "HANDOFF"
        )
        result = self.run_once("CLICK", region=(50, 36, 120, 90), motion=(0, 0, 28, 14))
        self.assertEqual((result["end"], result["inputs"]), ("handoff", 0), result)
        self.assertEqual(self.read("trace.json")[0]["discard"], "SCENE_CHANGED")
        self.assertFalse(self.io.clicks)

    def test_motion_requires_separate_on_screen_rectangles(self):
        for region, motion in (
            (None, (0, 0, 28, 14)),
            ((20, 0, 100, 60), (0, 0, 28, 14)),
            ((30, 0, 100, 60), (0, 0, 0, 14)),
            ((30, 0, 100, 60), (-1, 0, 2, 14)),
        ):
            with (
                self.subTest(region=region, motion=motion),
                self.assertRaises(ValueError),
            ):
                WindowsScope(
                    EXE, operations=("CLICK",), region=region, motion_region=motion
                )
        result = self.run_once(
            "CLICK", region=(50, 36, 120, 90), motion=(0, 0, 161, 10)
        )
        self.assertEqual(result["reason"], "REGION_OUTSIDE_DISPLAY")
        self.assertFalse(self.io.posts)

    def test_dynamic_done_requires_independent_read(self):
        def change(image):
            image.paste("green", (0, 0, *image.size))

        self.vision.proposals = self.change_during_policy(change, "DONE")
        self.vision.reply["raw"] = "NO"
        result = self.run_once(decisions=1)
        self.assertEqual(result["reason"], "POSTCONDITION_MISMATCH", result)
        self.assertFalse(result["accepted"])
        self.assertTrue(self.read("trace.json")[0]["changed_before_verification"])
        self.assertFalse(self.io.posts)

    def test_rule_swap_at_preflight(self):
        self.io.rule = dict(
            status="matched",
            id=EXE,
            generation=GEN,
            schemaVersion=7,
            actions=dict(url="/v3/rules/Fixture.exe/actions"),
        )

        def swap(data, root):
            if threading.current_thread() is threading.main_thread():
                data["rule"] = dict(self.io.rule, generation="f" * 64)

        self.io.on_capture = swap
        self.vision.proposals = iter(["CLICK button"])
        self.assertEqual(
            self.run_once("CLICK", generation=GEN)["reason"], "RULE_CHANGED"
        )
        self.assertFalse(self.io.clicks)

    def test_stop_during_pointer_preflight(self):
        def stop(status):
            if len(self.io.posts) == 2:
                (self.root / "STOP").touch()

        self.io.on_input = stop
        self.vision.proposals = iter(["CLICK first"])
        self.assertEqual(self.run_once("CLICK")["reason"], "STOP_REQUESTED")
        self.assertFalse(self.io.clicks)

    def test_uncertain_send_keeps_invocation_without_retry(self):
        def disconnect(status):
            if status["output"]["operation"] == "click":
                raise TimeoutError("lost reply")

        self.io.on_input = disconnect
        self.vision.proposals = iter(["CLICK button", "CLICK button"])
        result = self.run_once("CLICK", "RIGHT")
        self.assertEqual((result["end"], result["reason"]), ("error", "lost reply"))
        self.assertEqual(len(self.io.clicks), 1)
        self.assertFalse(self.vision.checks)
        journal = list(
            map(json.loads, (self.root / "windows.jsonl").read_text().splitlines())
        )
        self.assertIn(
            "act_3",
            [r.get("invocation") for r in journal if r["event"] == "input.accepted"],
        )

    def test_wrong_receipt_stops_without_replay(self):
        def wrong(status):
            if status["output"]["operation"] == "right-click":
                status["output"]["button"] = "LEFT"

        self.io.on_input = wrong
        self.vision.proposals = iter(["RIGHT item", "RIGHT item"])
        result = self.run_once("RIGHT", "CLICK")
        self.assertEqual(result["reason"], "INPUT_RECEIPT")
        self.assertEqual(result["completed_inputs"], 0)
        self.assertEqual(len(self.io.clicks), 1)
        self.assertFalse(self.vision.checks)

    def test_proof_rejects_identity_change_and_old_capture(self):
        for key, reason in (
            ("foreground", "FOREGROUND_CHANGED"),
            ("rule", "RULE_CHANGED"),
            ("id", "INVALID_CAPTURE"),
            ("sha256", "CAPTURE_INTEGRITY"),
            ("include_cursor", "INVALID_CAPTURE"),
            ("monitor", "DISPLAY_CHANGED"),
        ):
            with self.subTest(key=key):
                self.root = self.root.with_name(key)

                def change(data, root):
                    if (root / "end.json").exists():
                        data[key] = {
                            "foreground": dict(data["foreground"], process_id=99),
                            "rule": dict(
                                status="matched",
                                id=EXE,
                                generation=GEN,
                                schemaVersion=7,
                            ),
                            "id": "cap_1",
                            "sha256": "bad",
                            "include_cursor": True,
                            "monitor": dict(data["monitor"], device_name="secondary"),
                        }[key]

                self.io.on_capture = change
                self.io.captures.clear()
                self.vision.proposals = iter(["DONE"])
                result = self.run_once()
                self.assertFalse(result["accepted"])
                self.assertEqual(
                    (result.get("stage"), result["reason"]), ("verification", reason)
                )
                self.assertFalse(self.vision.checks)
                self.assertFalse((self.root / "assessment.json").exists())

    def test_stop_during_verification_prevents_acceptance(self):
        check = self.vision.fresh()

        def cancel(*args):
            (self.root / "STOP").touch()
            return check.ask(*args)

        self.vision.fresh = lambda: SimpleNamespace(ask=cancel)
        result = self.run_once()
        self.assertEqual(result["reason"], "STOP_REQUESTED")
        self.assertFalse(result["accepted"])
        self.assertFalse((self.root / "assessment.json").exists())

    def test_negative_and_malformed_checks(self):
        for i, (response, reason) in enumerate(
            [
                (dict(raw="NO"), "POSTCONDITION_MISMATCH"),
                (dict(raw="UNKNOWN"), "POSTCONDITION_UNKNOWN"),
                (dict(raw="YES\nDONE"), "INVALID_VERIFICATION"),
                (dict(raw="YES", ntokens=8), "INVALID_GENERATION"),
                (dict(raw="YES", frame="unrelated"), "MODEL_FRAME_MISMATCH"),
            ]
        ):
            with self.subTest(response=response):
                self.root = self.root.with_name(str(i))
                self.vision.proposals = iter(["DONE"])
                self.vision.reply = {"ntokens": 1, **response}
                result = self.run_once()
                self.assertFalse(result["accepted"])
                self.assertEqual(self.read("handoff.json")["reason"], reason)
                if i < 2:
                    self.assertFalse(self.read("assessment.json")["accepted"])
                else:
                    self.assertFalse((self.root / "assessment.json").exists())

    def test_cli_default_and_explicit_apply(self):
        guide = self.helper.with_suffix(".txt")
        guide.write_text(GUIDE)
        args = [
            "--model",
            "local",
            "--exe",
            EXE,
            "--capture-helper",
            str(self.helper),
            "--guide",
            str(guide),
            "--completion-check",
            CONDITION,
            "--output",
            str(self.root),
        ]
        with (
            patch.object(cli, "load_qwen4", return_value=(self.vision, {})) as load,
            redirect_stderr(io.StringIO()),
        ):
            for extra in (
                ["--actions", "1"],
                ["--apply"],
                ["--allow", "RIGHT"],
                ["--motion-region", "0", "0", "30", "10"],
                ["--apply", "--allow", "CLICK", "--actions", "1"],
                [
                    "--apply",
                    "--allow",
                    "CLICK",
                    "--actions",
                    "1",
                    "--full-screen",
                    "--motion-region",
                    "0",
                    "0",
                    "30",
                    "10",
                ],
            ):
                with self.assertRaises(SystemExit):
                    cli.main(args + extra)
            for invalid in (EXE, "*.exe", "../Other.exe", "file.txt"):
                with self.assertRaises(SystemExit):
                    cli.parse_args(args + ["--allow-foreground", invalid])
            parsed = cli.parse_args(
                args + ["--allow-foreground", OTHER, "--allow-foreground", "Third.exe"]
            )
            self.assertEqual(parsed.scope.additional_foregrounds, (OTHER, "Third.exe"))
            parsed = cli.parse_args(
                args
                + [
                    "--apply",
                    "--allow",
                    "CLICK",
                    "--actions",
                    "1",
                    "--region",
                    "50",
                    "36",
                    "120",
                    "90",
                    "--motion-region",
                    "0",
                    "0",
                    "30",
                    "10",
                ]
            )
            self.assertEqual(parsed.scope.motion_region, (0, 0, 30, 10))
            load.assert_not_called()
            out = io.StringIO()
            with redirect_stdout(out):
                self.assertEqual(cli.main(args), 0)
            self.assertTrue(json.loads(out.getvalue())["accepted"])
            self.assertFalse(self.io.posts)


@unittest.skipUnless(
    os.environ.get("QWEN4_TEST_MODEL"), "supply an explicit local MLX checkpoint"
)
class NativeVerification(unittest.TestCase):
    def test_same_image_fresh_positive_and_negative(self):
        from .streaming import Frame, load_qwen4, ms, verify_qwen4

        vision, metadata = load_qwen4(Path(os.environ["QWEN4_TEST_MODEL"]), (640, 352))
        self.assertEqual(metadata["provider"], "Qwen4MLX")
        image = Image.new("RGB", (640, 352), "white")
        image.paste("blue", (160, 80, 480, 272))
        frame = Frame(
            1,
            ms(),
            ms(),
            image,
            ("synthetic",),
            hashlib.sha256(image.tobytes()).hexdigest(),
            {},
        )
        for color, expected in (("blue", "YES"), ("red", "NO")):
            evidence = verify_qwen4(
                vision, frame, f"The rectangle in the center is {color}."
            )
            self.assertEqual(evidence["verdict"], expected)
            self.assertFalse(evidence["answer"]["hit"])
