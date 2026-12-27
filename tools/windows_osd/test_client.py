"""Exercise the standalone client without contacting a PC or any thread."""

import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import time
import unittest
from unittest import mock
import xml.etree.ElementTree as ET

from PIL import Image

import client
from windows_osd.scene import parse_xml, serialize


FOLDER = "/C:/Private/WindowsScreenOSD"
CHANNEL = "a" * 32
FRAME = "b" * 32
TEXT = "<overlay x='50' y='600'><text>A &amp; B</text></overlay>"
ARROW = "<arrow x1='800' y1='300' x2='200' y2='100'>看這裡</arrow>"
MARKS = "<overlay>" + ARROW + "</overlay>"


class OSDTests(unittest.TestCase):
    def setUp(self):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        self.root = Path(d.name)

    def test_thread_scoped(self):
        with mock.patch.dict(os.environ, {"CODEX_THREAD_ID": ""}):
            with self.assertRaisesRegex(ValueError, "local_codex_thread_required"):
                client.owner()
            ids = set()
            for i in "12":
                key = "00000000-0000-0000-0000-00000000000" + i
                os.environ["CODEX_THREAD_ID"] = key
                cid = client.owner()
                self.assertEqual(client.owner(), cid)
                self.assertRegex(cid, "^[0-9a-f]{32}$")
                self.assertNotIn(key, cid)
                ids.add(cid)
            self.assertEqual(len(ids), 2)
        self.assertFalse(hasattr(client.Display, "transition"))
        self.assertFalse(hasattr(client.Display, "answer"))
        for path in ("index.json", "queue.json", "../status.json", "profile.json"):
            with self.assertRaisesRegex(ValueError, "untrusted transfer path"):
                object.__new__(client.Display).get(path, 9999)

    def test_display_xml(self):
        for scene in (TEXT, MARKS):
            parsed = parse_xml(scene)
            self.assertEqual(parse_xml(serialize(parsed).decode()), parsed)
        self.assertEqual(parse_xml(TEXT)["summary"], "A & B")
        self.assertTrue(parse_xml(MARKS)["tags"][0]["arrow"])
        for invalid in (
            MARKS.replace("overlay>", "overlay xmlns=''>", 1),
            MARKS.replace("overlay>", "overlay xmlns:x='test'>", 1),
            MARKS.replace("這裡", "a" * 17),
            MARKS.replace("x1=", "bad="),
            MARKS.replace("'800'", "'00001'"),
            MARKS.replace("'800'", "'1001'"),
            MARKS.replace(ARROW, ARROW * 4),
            "<overlay><text>ab&#x202e;cd</text></overlay>",
            "<overlay><text>ok</text><script/></overlay>",
            "<overlay><text>ok</text><text>no</text></overlay>",
            "<!DOCTYPE overlay>" + TEXT,
        ):
            with (
                self.subTest(invalid=invalid),
                self.assertRaises((ValueError, ET.ParseError)),
            ):
                parse_xml(invalid)

    def test_reference_required_before_network(self):
        for xml, frame, seconds in [
            (MARKS, None, 15),
            (MARKS, FRAME, 5),
            (TEXT, None, 0),
            (TEXT, None, 3601),
            (TEXT, None, True),
        ]:
            with self.assertRaises(ValueError):
                client.submit(self.root, FOLDER, CHANNEL, "show", xml, frame, seconds)
        self.assertEqual(
            client.submit(self.root, FOLDER, CHANNEL, "status"), {"phase": "idle"}
        )
        self.assertEqual(
            client.submit(self.root, FOLDER, CHANNEL, "clear")["reason"], "no_scene"
        )

    def test_display_and_clear(self):
        raw = io.BytesIO()
        Image.new("RGB", (1280, 720)).save(raw, "JPEG")
        data = raw.getvalue()
        digest = hashlib.sha256(data).hexdigest()
        frame = {
            "id": FRAME,
            "width": 1280,
            "height": 720,
            "sha256": digest,
            "bytes": len(data),
        }
        with mock.patch.object(client, "current_frame", return_value=(frame, data, {})):
            self.assertEqual(client.reference(self.root)["frame"], FRAME)
        with self.assertRaisesRegex(ValueError, "wrong_frame"):
            client.submit(self.root, FOLDER, CHANNEL, "show", MARKS, "9" * 32)
        with (
            mock.patch.object(client, "transfer"),
            mock.patch.object(client.Display, "__init__", return_value=None),
            mock.patch.object(client.Display, "__exit__", return_value=False),
            mock.patch.object(client.Display, "publish") as publish,
            mock.patch.object(client, "pc", return_value={"sessionId": 1}) as start,
            mock.patch.object(
                client, "read_status", return_value={"phase": "shown"}
            ) as read,
        ):
            client.submit(self.root, FOLDER, CHANNEL, "show", MARKS, FRAME, 8)
            request, xml, ref = publish.call_args.args
            self.assertEqual(request["referenceSha256"], digest)
            self.assertEqual(request["layoutSha256"], hashlib.sha256(xml).hexdigest())
            self.assertEqual(request["durationSeconds"], 8)
            self.assertEqual(ref, data)
            self.assertEqual(read.call_args.args[-1], request["id"])
            self.assertIn("--arg=" + CHANNEL, start.call_args.args)
            self.assertNotIn("看這裡", str(start.call_args))
            client.submit(self.root, FOLDER, CHANNEL, "show", TEXT)
            self.assertIsNone(publish.call_args.args[2])
            self.assertNotIn("referenceSha256", publish.call_args.args[0])
            read.return_value = {"phase": "hidden", "reason": "cleared"}
            client.submit(self.root, FOLDER, CHANNEL, "clear")
            self.assertFalse((self.root / "reference.jpg").exists())
            self.assertFalse((self.root / "frame.json").exists())

    def test_readback_checks_protection_and_count(self):
        status = dict(
            capability=client.HOST,
            version=1,
            pid=17,
            id=FRAME,
            phase="shown",
            requested=1,
            marks=1,
            excluded=True,
            untilMs=int(time.time() * 1000) + 3000,
        )
        with mock.patch.object(client, "Display") as link:
            remote = link.return_value.__enter__.return_value

            def read(**changes):
                remote.get.return_value = json.dumps({**status, **changes}).encode()
                return client.read_status(FOLDER + "/" + CHANNEL, self.root, FRAME)

            self.assertEqual(read()["phase"], "shown")
            self.assertEqual(read(untilMs=100)["phase"], "unconfirmed")
            for change in (
                {"excluded": False},
                {"requested": True},
                {"marks": 2},
                {"marks": -1},
                {"version": 2},
                {"capability": "bad"},
            ):
                with self.assertRaises(ValueError):
                    read(**change)

    def test_publish_commits_last(self):
        channel = object.__new__(client.Display)
        channel.directory = FOLDER + "/" + CHANNEL
        channel.tmp = mock.Mock()
        channel.tmp.name = str(self.root)
        ops = []
        channel._send = lambda cmd: ops.append((cmd, (self.root / "post").read_bytes()))
        channel.publish({"id": FRAME}, b"xml", b"ref")
        self.assertEqual([v for _, v in ops[:2]], [b"ref", b"xml"])
        self.assertEqual(json.loads(ops[2][1]), {"id": FRAME})
        self.assertTrue(ops[3][0].startswith("@rename "))
        self.assertTrue(ops[3][0].endswith('/request.json"'))
