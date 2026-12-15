"""Map lookups and explicit live refreshes with isolated, synthetic evidence."""

import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from datetime import datetime, timezone
from unittest.mock import Mock, patch

from PIL import Image, ImageDraw

from .campaign import for_executable
from .loop import Controller
from .models import ESCAPE, tool_spec, validate
from .runtime import Stop
from .windows import Frame

GEN = "a" * 64
REQUEST = {"tool": "map_refresh", "target": "Check newly unlocked areas"}


def example(chapter=4, time="2020-01-01T00:00:00Z"):
    count = [21, 23, 16, 11][chapter - 1]
    points = [
        dict(
            slot=i,
            x=100 * i,
            y=720,
            name="Area",
            icon="round",
            blueCore=True,
            blueRing=True,
            footer="點擊以移動至Area",
            availability="AVAILABLE",
            reason="MOVEMENT_FOOTER",
            tile="12",
            panel="BELOW",
            capturedAt=time,
        )
        for i in range(1, count + 1)
    ]
    points[-1].update(
        icon="shield",
        name="",
        availability="UNSUPPORTED",
        footer="",
        reason="SEASONAL_SHIELD",
    )
    points[0].update(
        icon="empty",
        blueCore=False,
        availability="WALK_FROM_NEIGHBOR",
        footer="",
        reason="NO_BLUE_CORE",
    )
    out = dict(
        chapter=chapter,
        processId=7,
        resolution=[2560, 1440],
        provider="DirectML",
        capturedAt=time,
        waypoints=points,
        availableSlots=list(range(2, count)),
        walkSlots=[1],
        summary=dict(
            AVAILABLE=count - 2, UNKNOWN=0, WALK_FROM_NEIGHBOR=1, UNSUPPORTED=1
        ),
    )
    return dict(
        state="COMPLETED",
        actionId="poe2/map-waypoints",
        invocationId="act_test",
        runtime="windows-streaming-action-v1",
        ruleId="PathOfExileSteam.exe",
        ruleVersion={"generation": GEN},
        output=out,
    )


class CampaignTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        for context in (
            patch.object(Path, "home", return_value=self.root),
            patch.dict(os.environ, POE2_MAP_PROFILE="test"),
        ):
            context.start()
            self.addCleanup(context.stop)
        self.campaign = for_executable("PathOfExileSteam.exe")
        self.maps = self.campaign.provider
        import poe2_stream

        self.stream = poe2_stream
        self.image = Image.new("RGB", (2560, 1440))
        draw = ImageDraw.Draw(self.image)
        draw.rectangle((1100, 32, 1420, 48), fill=(244, 220, 140))
        draw.rectangle((1404, 80, 1484, 108), fill=(136, 95, 60))
        self.frame = Frame(self.image, "cap_test", 0)

    def test_cache_and_miss_never_invoke_even_if_generation_changed(self):
        with patch.object(self.stream, "connection", side_effect=AssertionError):
            self.assertEqual(self.maps.discover(4)["source"], "CACHE_MISS")
            self.maps.publish(example(), 4)
            result = self.maps.discover(4)
            self.assertEqual(result["capturedAt"], "2020-01-01T00:00:00Z")
            self.assertEqual(result["source"], "CACHE")
            self.assertNotIn("processId", result)
            self.assertEqual(len(self.maps.discover()), 4)
            context = self.campaign.context(self.frame, "b" * 64)
            self.assertFalse(context["sameGeneration"])
            self.assertEqual(context["areas"][0]["access"], "WALK_FROM_NEIGHBOR")
            self.assertEqual(context["areas"][0]["x"], 39)
            self.assertEqual(context["areas"][-1]["access"], "UNSUPPORTED")
            self.assertIsNone(
                self.campaign.context(
                    Frame(Image.new("RGB", self.image.size), "other", 0), GEN
                )
            )
            with self.assertRaisesRegex(self.maps.StateError, "EXPLICIT_REFRESH"):
                self.stream.invoke(self.maps.ACTION, {"expectedProcessId": 7})
            with patch.dict(os.environ, POE2_MAP_PROFILE="another"):
                self.assertEqual(self.maps.discover(4)["source"], "CACHE_MISS")

    def test_bad_update_never_replaces_cache(self):
        self.maps.publish(example(), 4)
        path = self.maps.cache_file(4)
        old = path.read_bytes()
        for change in ("failed", "wrong", "incomplete", "shield", "old"):
            report = example()
            if change == "failed":
                report["state"] = "CANCELLED"
            if change == "wrong":
                report["output"]["chapter"] = 2
            if change == "incomplete":
                report["output"]["waypoints"].pop()
            if change == "shield":
                report["output"]["waypoints"][-1]["availability"] = "AVAILABLE"
            if change == "old":
                report["output"]["capturedAt"] = "2019-01-01T00:00:00Z"
            with self.assertRaises(self.maps.StateError):
                self.maps.publish(report, 4)
            self.assertEqual(path.read_bytes(), old)
        with patch("os.replace", side_effect=OSError), self.assertRaises(OSError):
            self.maps.publish(example(), 4)
        self.assertEqual(path.read_bytes(), old)
        path.write_text('{"invalid":true}')
        with self.assertRaisesRegex(self.maps.StateError, "MAP_CACHE_INVALID"):
            self.maps.discover(4)

    def test_explicit_refresh_updates_only_requested_chapter(self):
        self.maps.publish(example(1), 1)
        self.maps.publish(example(), 4)
        before = self.maps.cache_file(1).read_bytes()
        path = self.root / "capture.png"
        self.image.save(path)
        now = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        capture = dict(
            profile="native-png",
            png_path=str(path),
            created_at=now,
            width=2560,
            height=1440,
            sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
            foreground=dict(executable_name=self.maps.RULE, process_id=7),
            rule=dict(
                id=self.maps.RULE,
                status="matched",
                schemaVersion=7,
                generation=GEN,
                actions=dict(url="/v3/rules/PathOfExileSteam.exe/actions"),
            ),
        )
        catalog = dict(
            ruleId=self.maps.RULE,
            generation=GEN,
            actions=[
                dict(
                    id=self.maps.ACTION,
                    ruleId=self.maps.RULE,
                    runtime=self.maps.RUNTIME,
                    execution=dict(completion="stream"),
                    invocation=dict(actionApi=True),
                )
            ],
        )
        with (
            patch.object(
                self.stream, "connection", return_value=(Mock(), "http://unit.invalid")
            ),
            patch.object(
                self.stream.agent,
                "request",
                return_value=io.BytesIO(json.dumps(catalog).encode()),
            ),
            patch.object(self.stream, "invoke", return_value=example(4, now)) as invoke,
        ):
            with self.assertRaisesRegex(self.maps.StateError, "MAP_WRONG_CHAPTER"):
                self.maps.refresh(1, capture)
            invoke.assert_not_called()
            self.assertEqual(self.maps.refresh(4, capture)["source"], "REFRESH")
            self.assertTrue(invoke.call_args.kwargs["map_refresh"])
            invoke.assert_called_once()
            self.assertEqual(self.maps.discover(4)["capturedAt"], now)
            self.assertEqual(self.maps.cache_file(1).read_bytes(), before)
            invoke.call_args.kwargs["on_event"](
                {"type": "action.poe2.map-waypoints", "payload": {"chapter": 4}},
                "act_test",
            )

    def test_tool_scope(self):
        self.assertIsNone(for_executable("Other.exe"))

        def names(flag):
            return tool_spec([], map_enabled=flag)["parameters"]["properties"][
                "candidates"
            ]["items"]["properties"]["tool"]["enum"]

        self.assertNotIn("map_refresh", names(False))
        self.assertIn("map_refresh", names(True))
        data = dict(view=1, observation="map", candidates=[REQUEST])
        with self.assertRaises(Stop):
            validate(data, 1, [])
        with self.assertRaises(Stop):
            validate(data, 1, [], (2, 2, 4, 4), map_enabled=True)
        self.assertEqual(validate(data, 1, [], map_enabled=True), {"C0": REQUEST})

    def test_only_selected_authorized_refresh_can_scan(self):
        for mode, choice, expected in [
            ("preview", "C0", 0),
            ("review", "C0", 0),
            ("apply", ESCAPE, 0),
            ("apply", "C0", 1),
        ]:
            models, windows, campaign, run = Mock(), Mock(), Mock(), Mock()
            campaign.context.return_value = {"chapter": 4, "source": "CACHE"}
            campaign.refresh.return_value = self.frame
            models.propose.return_value = ({"C0": REQUEST}, "map")
            models.select.return_value = choice
            c = Controller(
                run,
                windows,
                models,
                mode,
                1,
                1,
                review=(lambda _: False) if mode == "review" else None,
                campaign=campaign,
            )
            with self.assertRaises(Stop):
                c.execute(self.frame)
            self.assertEqual(
                models.propose.call_args.args[2]["campaign_map"]["source"], "CACHE"
            )
            self.assertEqual(campaign.refresh.call_count, expected)
            windows.dispatch.assert_not_called()
