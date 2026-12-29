"""End-to-end client contract against a private synthetic capture."""

import builtins
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from importlib.util import find_spec
from contextlib import ExitStack
from io import BytesIO
import json
import os
from pathlib import Path
from threading import Thread
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import directml_ocr as dml
import market_bridge as bridge
from ocr_failures import FailureArchive
import tooltip_reader as tool


def metadata(raw):
    exe = "PathOfExileSteam.exe"
    return dict(
        id="cap_20261227T010203.123456700Z_0123abcd",
        width=2560,
        height=1440,
        sha256=hashlib.sha256(raw).hexdigest(),
        created_at="2026-12-27T01:02:03.123456700Z",
        foreground=dict(executable_name=exe, process_id=32),
        rule=dict(status="matched", schemaVersion=7, id=exe, generation="a" * 64),
        profile="native-png",
        format="png",
    )


class Agent(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.path, req))
        rid = str(len(self.server.calls))
        status, reply = self.server.answer(req, rid)
        raw = json.dumps(reply).encode()
        self.send_response(status)
        self.send_header("X-Request-ID", rid)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


def reply(image, m, req, rid):
    box = req["region"]
    x, y, w, h = (box[k] for k in ("left", "top", "width", "height"))
    evidence = dict(
        artifactId=f"{m['id']}:{x}:{y}:{w}:{h}",
        capturedAt="2026-12-27T01:02:03.123456Z",
        rgbSha256=hashlib.sha256(
            image.crop((x, y, x + w, y + h)).tobytes()
        ).hexdigest(),
        width=w,
        height=h,
    )
    envelope = dict(
        captureId=m["id"],
        sha256=m["sha256"],
        processId=m["foreground"]["process_id"],
        rule={k: m["rule"][k] for k in ("id", "generation")},
        region=box,
        runtimeProfile=req["runtimeProfile"],
    )
    proof = dict(requestId=rid, evidence=evidence)
    common = dict(provider="DirectML", adapterIndex=0)
    if "preset" in req:

        def processed(name, n):
            return dict(
                filter=name,
                backend="d3d11",
                sourceSha256="9" * 64,
                outputSha256="8" * 64,
                images=n,
                elapsedMs=1,
            )

        envelope["preset"] = req["preset"]
        evidence["preprocessing"] = dict(
            planSha256="b" * 64,
            detection=[processed("multi.fx", 1)]
            if req["preset"] == "price-dark"
            else [],
            recognition=[processed("stretch.fx", 3)],
        )
    if req["runtimeProfile"] == "ocr/w480":
        envelope["line"] = dict(
            **proof,
            model=dict(
                **common, artifactId=dml.RECOGNIZER, inputWidth=480, inputHeight=48
            ),
            text="崇高石" if y < 450 else "堆疊數量:2/20",
            confidence=0.99,
            decoding={"characterConstraint": "none"},
        )
    else:

        def item(text, cy):
            corners = [(-35, -12), (35, -12), (35, 12), (-35, 12)]
            points = [dict(x=1199 - x + i, y=cy - y + j) for i, j in corners]
            return dict(
                points=points,
                detectionConfidence=0.93,
                recognitionConfidence=0.99,
                text=text,
            )

        models = dict(
            **common,
            detectionArtifactId=dml.DETECTOR,
            recognitionArtifactId=dml.RECOGNIZER,
            detectionInputWidth=1280,
            recognitionInputWidth=480,
            recognitionInputHeight=48,
        )
        envelope["detection"] = dict(
            **proof,
            models=models,
            regions=[
                item("崇高石", 426),
                item("堆疊數量:2/20", 478),
                item("從倉庫中取出", 616),
            ],
        )
    return envelope


@unittest.skipUnless(
    all(find_spec(k) for k in ("PIL", "numpy", "cv2")),
    "requires image processing dependencies",
)
class FrameService(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        from PIL import Image, ImageDraw

        cls.image = Image.new("RGB", (2560, 1440))
        draw = ImageDraw.Draw(cls.image)
        for margin, top in ((0, 400), (17, 404)):
            draw.line((930 + margin, top, 1468 - margin, top), fill=(204, 187, 140))
        draw.point((1200, 427), fill=(11, 121, 28))
        buf = BytesIO()
        cls.image.save(buf, format="PNG")
        cls.raw = buf.getvalue()
        cls.agent = ThreadingHTTPServer(("127.0.0.1", 0), Agent)
        cls.addClassCleanup(cls.agent.server_close)
        cls.addClassCleanup(cls.agent.shutdown)
        Thread(target=cls.agent.serve_forever, daemon=True).start()

    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        self.meta = metadata(self.raw)
        self.agent.calls = []
        self.agent.answer = lambda req, rid: (
            200,
            reply(self.image, self.meta, req, rid),
        )
        self.req = dict(
            id="1" * 32,
            atMs=int(tool.stamp(self.meta["created_at"]).timestamp() * 1000) - 10,
            pid=32,
            league="QA",
            trigger="F8-double",
            mode="tooltip",
        )
        self.req["at"] = self.req["atMs"] // 1000
        stack.enter_context(
            patch.dict(
                os.environ,
                {
                    "WINDOWS_AGENT_HTTP_ORIGIN": f"http://127.0.0.1:{self.agent.server_port}"
                },
            )
        )
        original_import = builtins.__import__

        def no_cpu_ocr(name, *args, **kwargs):
            if name.startswith(("tools.realtime_action", "onnxruntime")):
                raise AssertionError("unexpected local OCR import")
            return original_import(name, *args, **kwargs)

        stack.enter_context(patch.object(builtins, "__import__", no_cpu_ocr))
        self.helper = stack.enter_context(
            patch.object(tool.subprocess, "run", side_effect=self.capture)
        )
        self.log = stack.enter_context(patch.object(bridge, "log"))

    def capture(self, argv, **kwargs):
        self.assertIn("--no-auto-restart", argv)
        self.assertIn("--no-cursor", argv)
        self.assertEqual(argv[argv.index("--profile") + 1], "native-png")
        png = Path(argv[argv.index("--output-dir") + 1]) / "frame.png"
        png.write_bytes(self.raw)
        return SimpleNamespace(
            returncode=0, stdout=json.dumps(dict(self.meta, image_path=str(png)))
        )

    def test_two_triggers_one_frame_each_and_no_raw_text_in_logs(self):
        for flag in ("F8-double", "timeout"):
            self.agent.calls.clear()
            self.helper.reset_mock()
            request = dict(self.req, trigger=flag)
            with patch.object(bridge.time, "time", return_value=request["atMs"] / 1000):
                self.assertTrue(
                    bridge.is_frame(
                        request,
                        dict(league="QA", tooltipOnTimeout=True, directOCR=True),
                    )
                )
            res = bridge.read_tooltip(request)
            self.assertEqual(
                res,
                dict(
                    tooltip=dict(
                        name="崇高石",
                        base="崇高石",
                        action="stash",
                        stack=2,
                        rarity="currency",
                    )
                ),
            )
            self.helper.assert_called_once()
            self.assertEqual(
                [req["runtimeProfile"] for _, req in self.agent.calls],
                ["ocr/text-regions", "ocr/w480", "ocr/w480"],
            )
            for path, req in self.agent.calls:
                self.assertEqual(path, f"/v1/captures/{self.meta['id']}/ocr")
                self.assertEqual(req["sha256"], self.meta["sha256"])
                self.assertEqual(req["expectedProcessId"], 32)
                self.assertEqual(req["expectedRule"]["generation"], "a" * 64)
                self.assertEqual(
                    set(req),
                    {
                        "runtimeProfile",
                        "sha256",
                        "expectedProcessId",
                        "expectedRule",
                        "region",
                    },
                )
            log = self.log.call_args.args[0]
            for token in (
                flag,
                self.req["id"],
                "provider=DirectML",
                dml.DETECTOR,
                dml.RECOGNIZER,
                "lines=2",
                "@DirectML",
            ):
                self.assertIn(token, log)
            self.assertNotIn("崇高石", log)

    def test_no_retry_or_cpu_fallback(self):
        for status, code, expected in [
            (404, "route_not_found", "DIRECTML"),
            (503, "ocr_worker_unavailable", "DIRECTML"),
            (503, "ocr_preset_unavailable", "OCR_PRESET"),
            (429, "ocr_busy", "OCR_BUSY"),
            (409, "ocr_foreground_changed", "FOCUS"),
            (410, "ocr_stale", "STALE"),
            (409, "rule_generation_conflict", "FOCUS"),
            (502, "ocr_evidence_mismatch", "OCR_EVIDENCE"),
        ]:
            with self.subTest(code=code):
                self.agent.answer = lambda req, rid: (
                    status,
                    dict(error=dict(code=code)),
                )
                self.agent.calls.clear()
                self.assertEqual(bridge.read_tooltip(self.req), {"error": expected})
                self.assertEqual(len(self.agent.calls), 1)
                self.assertNotIn("provider=", self.log.call_args.args[0])

    def test_only_verified_native_frames_can_be_archived(self):
        archive = FailureArchive(Path("unused"), self.log)
        self.meta["window_title"] = "do not retain"
        with patch.object(tool, "single_headers", return_value=[]):
            result = bridge.read_tooltip(self.req, archive)
            self.assertEqual(result, {"error": "MISSING"})
            self.assertFalse(self.agent.calls)
            _, info, png = archive.pending.pop(self.req["id"])
            self.assertEqual(png, self.raw)
            self.assertEqual(info["headerCount"], 0)
            self.assertEqual(info["captureId"], self.meta["id"])
            self.assertNotIn("do not retain", str(info))
            self.assertNotIn("image_path", info)
            self.assertIn("capture=" + self.meta["id"], self.log.call_args.args[0])
            ordinary = tool.Reader()
            self.assertEqual(ordinary.once(self.req), result)
            self.assertIsNone(ordinary.frame)
        self.meta["sha256"] = "f" * 64
        self.assertEqual(
            bridge.read_tooltip(self.req, archive), {"error": "OCR_EVIDENCE"}
        )
        self.assertFalse(archive.pending)

    def test_fx_only_for_detection_pass_never_confirmation(self):
        with patch.object(tool, "controller_button", return_value=("Y", 1100, 616)):
            res = bridge.read_tooltip(self.req)
        self.assertEqual(res["tooltip"]["stack"], 2)
        self.assertEqual(
            [r.get("preset") for _, r in self.agent.calls], ["price-dark", None, None]
        )
        self.assertIn("fx=price-dark@" + "b" * 64, self.log.call_args.args[0])

    def test_missing_or_crossed_fx_evidence_is_terminal(self):
        for mutate in (
            lambda r: r.pop("preset"),
            lambda r: r.update(preset="price-text"),
            lambda r: r["detection"]["evidence"].pop("preprocessing"),
            lambda r: r["detection"]["evidence"]["preprocessing"].update(
                planSha256="bad"
            ),
            lambda r: r["detection"]["evidence"]["preprocessing"]["detection"][
                0
            ].update(backend="cpu"),
            lambda r: r["detection"]["evidence"]["preprocessing"]["recognition"][
                0
            ].update(images=1),
        ):

            def answer(req, rid):
                response = reply(self.image, self.meta, req, rid)
                mutate(response)
                return 200, response

            self.agent.answer = answer
            self.agent.calls.clear()
            with patch.object(tool, "controller_button", return_value=("Y", 1100, 616)):
                self.assertEqual(
                    bridge.read_tooltip(self.req), {"error": "OCR_EVIDENCE"}
                )
            self.assertEqual(len(self.agent.calls), 1)

    def test_changed_pixels_or_focus_do_not_reach_ocr(self):
        self.meta["sha256"] = "e" * 64
        self.assertEqual(bridge.read_tooltip(self.req), dict(error="OCR_EVIDENCE"))
        self.meta["foreground"]["process_id"] += 1
        self.assertEqual(bridge.read_tooltip(self.req), dict(error="FOCUS"))
        self.assertEqual(self.agent.calls, [])

    def test_reject_wrong_model_frame_and_conflicting_read(self):
        for stage, key, value, reason in [
            (
                "detection",
                ("models", "provider"),
                "CPUExecutionProvider",
                "OCR_EVIDENCE",
            ),
            ("detection", ("models", "recognitionArtifactId"), "other", "OCR_EVIDENCE"),
            ("detection", ("evidence", "rgbSha256"), "d" * 64, "OCR_EVIDENCE"),
            ("line", ("model", "provider"), "CPUExecutionProvider", "OCR_EVIDENCE"),
            ("line", ("model", "adapterIndex"), 1, "OCR_EVIDENCE"),
            ("line", ("model", "artifactId"), "other", "OCR_EVIDENCE"),
            (
                "line",
                ("evidence", "capturedAt"),
                "2026-12-27T01:02:03.123455Z",
                "OCR_EVIDENCE",
            ),
            ("line", ("evidence", "artifactId"), "other-crop", "OCR_EVIDENCE"),
            ("line", ("text",), "混沌石", "UNSURE"),
        ]:

            def answer(req, rid):
                payload = reply(self.image, self.meta, req, rid)
                if stage in payload:
                    dst = payload[stage]
                    for k in key[:-1]:
                        dst = dst[k]
                    dst[key[-1]] = value
                return 200, payload

            with self.subTest(stage=stage, key=key, value=value):
                self.agent.answer = answer
                self.agent.calls.clear()
                self.assertEqual(bridge.read_tooltip(self.req), dict(error=reason))
                self.assertEqual(
                    len(self.agent.calls), 1 if stage == "detection" else 2
                )


class PanelPolicy(unittest.TestCase):
    def test_never_clip_item_or_silently_drop_fx(self):
        crop = dml.View(701, 359, 1325, 795)
        view, preset = tool.panel_view(crop, 554)
        self.assertEqual((view, preset), (dml.View(713, 359, 1313, 795), "price-dark"))
        self.assertLessEqual(
            view.region()["width"] * view.region()["height"], dml.FX_PIXEL_LIMIT
        )
        for crop, header in (
            (dml.View(1543, 476, 2259, 888), 647),
            (dml.View(1563, 250, 2235, 888), 602),
            (dml.View(0, 359, 624, 795), 594),
            (dml.View(1936, 359, 2560, 795), 594),
        ):
            self.assertEqual(tool.panel_view(crop, header), (crop, "price-text"))
        self.assertEqual(
            tool.panel_view(dml.View(0, 0, 512, 512), 512)[1], "price-dark"
        )

    def test_time_budget_uses_windows_press_and_local_wait(self):
        self.assertAlmostEqual(tool.frame_deadline(100, 101, 0.25), 106.4)
        self.assertAlmostEqual(tool.frame_deadline(100, 100.4, 1.8), 105.0)

    def test_filtered_22_cannot_override_original_23(self):
        # A split detection crop disagreed on the first value of the rune.
        frame = SimpleNamespace(shape=(1440, 2560, 3))
        r = tool.Reader()
        r.reader = Mock()
        line = dml.Line("附加22至34火焰傷害", dml.View(850, 530, 1140, 562), 0.99, 0.99)
        r.reader.recognize.return_value = ("附加23至34火焰傷害", 0.99)
        self.assertEqual(r.confirm(frame, line, 0.91), "")
        r.reader.recognize.assert_called_once_with(dml.View(844, 531, 1146, 561))

    def test_partial_stack_needs_two_matching_complete_raw_reads(self):
        r = tool.Reader()
        r.reader = Mock()
        frame = SimpleNamespace(shape=(1440, 2560, 3))
        fragment = dml.Line("堆疊數量：1", dml.View(400, 160, 536, 196), 0.99, 0.99)
        for second, expected in (
            ("1/10", 1),
            ("1", None),
            ("1/20", None),
            ("11/10", None),
        ):
            r.reader.recognize.side_effect = [
                ("堆疊數量:1/10", 0.99),
                ("堆疊數量:" + second, 0.99),
            ]
            self.assertEqual(r.quantity(frame, [fragment], 500, 100), expected)
        r.reader.recognize.side_effect = [("堆疊數量:11/10", 0.99)]
        self.assertIsNone(r.quantity(frame, [fragment], 500, 100))

    def test_glyph_pairs_and_accepted_numeric_forms(self):
        self.assertEqual(tool.norm("毁滅"), "毀滅")
        self.assertEqual(tool.norm("每秒攻擊次数：1.20"), "每秒攻擊次數:1.20")
        for stat in [
            "+173命中值",
            "以7.44%物理傷害偷取魔力",
            "以8.48%物理傷害偷取生命",
            "攻擊每擊中一名敵人，獲得3生命",
        ]:
            self.assertIsNotNone(tool.STAT.fullmatch(tool.norm(stat)))
        for stat in [
            "+0命中值",
            "以744%物理傷害偷取魔力",
            "以7.44物理傷害偷取魔力",
            "備註:攻擊每擊中一名敵人,獲得3生命",
        ]:
            self.assertIsNone(tool.STAT.fullmatch(stat))
