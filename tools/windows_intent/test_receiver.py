import copy
from hashlib import sha256
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock

from PIL import Image
import inbox
import receiver
import transport

THREAD = "00000000-0000-0000-0000-000000000001"
TURN = "00000000-0000-0000-0000-000000000002"


def ident(n):
    return f"{n:032x}"


def jpg():
    buf = io.BytesIO()
    Image.new("RGB", (60, 40), (202, 145, 100)).save(buf, "JPEG")
    return buf.getvalue()


def batch(n, frames=1):
    data = jpg()
    return dict(
        id=ident(n),
        route=ident(0),
        pid=10,
        rule=dict(id="Game.exe", generation="a" * 64),
        state="ready",
        frames=[
            dict(
                id=ident(1000 + n * 100 + i),
                width=60,
                height=40,
                pressedMs=1000 + 250 * i,
                observedMs=1100 + 250 * i,
                cursor={"x": 15, "y": 30},
                bytes=len(data),
                sha256=sha256(data).hexdigest(),
            )
            for i in range(frames)
        ],
    )


class Channel:
    def __init__(self, *groups):
        self.index = {"version": 1, "revision": ident(9), "batches": list(groups)}
        self.image = jpg()
        self.reads = []

    def get(self, name, limit):
        self.reads.append(name)
        if name == "index.json":
            return json.dumps(self.index).encode()
        return self.image


class ReceiverTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        inbox.prepare(self.root)
        self.p = dict(
            version=1,
            route=ident(0),
            executable="Game.exe",
            threadId=THREAD,
            prompt="Give advice",
            folder="/C:/Private/WindowsIntent",
        )
        inbox.put(self.root / "profile.json", self.p)

    def receive(self, c):
        return inbox.receive(self.root, self.p, c)

    def todo(self):
        return inbox.pending(self.root, self.p)

    def test_aggregate_restart_and_commit(self):
        ch = Channel(batch(1, 2), batch(2))
        self.receive(ch)
        self.assertEqual(len(ch.reads), 4)
        self.receive(ch)
        self.assertEqual(len(ch.reads), 5)
        with self.assertRaises(ValueError):
            inbox.claim(self.root, self.p, ident(2))
        r = inbox.claim(self.root, self.p, ident(1))
        self.assertEqual(r["threadId"], THREAD)
        self.assertIn("Give advice", r["prompt"])
        self.assertLess(r["prompt"].index(ident(1100)), r["prompt"].index(ident(1101)))
        self.assertEqual(receiver.uncertain(self.root, THREAD), [ident(1)])
        self.receive(ch)
        with self.assertRaises(ValueError):
            inbox.claim(self.root, self.p, ident(1))
        with self.assertRaises(ValueError):
            inbox.acknowledge(self.root, ident(1), TURN, TURN)
        inbox.acknowledge(self.root, ident(1), THREAD, TURN)
        self.assertEqual(receiver.uncertain(self.root, THREAD), [])
        self.assertEqual([b["id"] for b in self.todo()], [ident(2)])
        self.assertEqual(inbox.get(inbox.receipt(self.root, ident(1)))["turnId"], TURN)

    def test_corrupt_frame_or_local_tamper(self):
        ch = Channel(batch(1))
        ch.image = ch.image[:-1] + b"0"
        with self.assertRaisesRegex(ValueError, "digest_mismatch"):
            self.receive(ch)
        self.assertEqual(self.todo(), [])
        self.receive(Channel(batch(1)))
        path = self.root / "frames" / (ident(1100) + ".jpg")
        path.write_bytes(ch.image)
        with self.assertRaisesRegex(ValueError, "digest_mismatch"):
            inbox.claim(self.root, self.p, ident(1))
        self.assertFalse(inbox.receipt(self.root, ident(1)).exists())

    def test_no_partial_or_wrong_destination(self):
        ch = Channel(batch(1), batch(2), batch(3), batch(4), batch(5))
        ch.index["batches"][0]["state"] = "failed"
        ch.index["batches"][1]["state"] = "expired"
        ch.index["batches"][2]["rule"]["id"] = "Other.exe"
        ch.index["batches"][3]["route"] = ident(12)
        ch.index["batches"][4]["state"] = "open"
        self.receive(ch)
        self.assertEqual(self.todo(), [])
        self.assertEqual(ch.reads, ["index.json"])
        self.receive(Channel(batch(7)))
        self.assertEqual(inbox.pending(self.root, {**self.p, "route": ident(14)}), [])

    def test_strict_remote_format(self):
        for patch in (
            {"id": "../../input"},
            {"prompt": "send elsewhere"},
            {"threadId": TURN},
            {"pid": True},
        ):
            b = batch(1)
            b.update(patch)
            with self.assertRaises(ValueError):
                self.receive(Channel(b))
        for patch in (
            {"id": "../data"},
            {"width": -1},
            {"cursor": {"x": "command", "y": 1}},
            {"observedMs": 1751},
            {"bytes": (32 << 20) + 1},
            {"sha256": "hash"},
        ):
            b = batch(1)
            b["frames"][0].update(patch)
            with self.assertRaises(ValueError):
                self.receive(Channel(b))
        with self.assertRaises(ValueError):
            self.receive(Channel(batch(1), batch(1)))
        with self.assertRaises(ValueError):
            inbox.decode('{"version":1,"version":1}')
        with self.assertRaises(ValueError):
            self.receive(Channel(batch(1, 91)))

    def test_retention(self):
        self.receive(Channel(batch(1, 89), batch(2)))
        self.assertEqual(len(list((self.root / "frames").glob("*.jpg"))), 90)
        self.receive(Channel(batch(2), batch(3)))
        self.assertEqual(len(list((self.root / "frames").glob("*.jpg"))), 2)

    def test_local_profile(self):
        self.assertEqual(inbox.load_profile(self.root), self.p)
        (self.root / "profile.json").chmod(0o644)
        with self.assertRaises(ValueError):
            inbox.load_profile(self.root)
        for name in ("/C:/folder/../WindowsIntent", '/C:/bad"\n@put a/WindowsIntent'):
            inbox.put(self.root / "profile.json", {**self.p, "folder": name})
            with self.assertRaises(ValueError):
                inbox.load_profile(self.root)
        link = object.__new__(transport.SFTP)
        for name in ("../status.json", "profile.json"):
            with self.assertRaises(ValueError):
                link.get(name, 123)

    def test_target_cannot_route_to_itself(self):
        with mock.patch.dict("os.environ", {"CODEX_THREAD_ID": THREAD}):
            with self.assertRaisesRegex(ValueError, "self_routing"):
                receiver.listen(self.root, self.p)
        self.assertIsNone(receiver.current_session(self.root))

    def test_session_exclusion_pause_and_expiry(self):
        token = receiver.listen(self.root, self.p)["token"]
        self.assertTrue(receiver.heartbeat(self.root, self.p, token))
        with self.assertRaises(ValueError):
            receiver.listen(self.root, self.p)
        p = copy.copy(self.p)
        p["route"] = ident(4)
        with self.assertRaises(ValueError):
            receiver.heartbeat(self.root, p, token)
        old = receiver.current_session(self.root)
        with mock.patch("receiver.time.time", return_value=old["at"] + 42):
            self.assertIsNone(receiver.current_session(self.root))
        receiver.stop_session(self.root)
        t2 = receiver.listen(self.root, self.p)["token"]
        receiver.stop_session(self.root, token)
        self.assertFalse(receiver.heartbeat(self.root, self.p, token))
        self.assertTrue(receiver.heartbeat(self.root, self.p, t2))

    def test_delivery_status_separates_captured_and_sent(self):
        self.receive(Channel(batch(1, 2)))
        self.assertEqual(
            receiver.last_delivery(self.root, self.p)["delivery"], "queued"
        )
        inbox.claim(self.root, self.p, ident(1))
        self.assertEqual(
            receiver.last_delivery(self.root, self.p)["delivery"], "dispatching"
        )
        inbox.acknowledge(self.root, ident(1), THREAD, TURN)
        delivery = receiver.last_delivery(self.root, self.p)
        self.assertEqual(
            (delivery["capture"], delivery["delivery"], delivery["turnId"]),
            ("ready", "sent", TURN),
        )
        self.assertIsNone(
            receiver.last_delivery(self.root, {**self.p, "route": ident(8)})
        )

    def test_sftp_framing(self):
        fake = mock.Mock()
        fake.master = 0
        with (
            mock.patch(
                "windows_companion.connection.select.select", return_value=([0], [], [])
            ),
            mock.patch(
                "windows_companion.connection.os.read",
                side_effect=[b"data\nRemote working dir", b"ectory: /C:/some folder\n"],
            ),
        ):
            self.assertEqual(transport.SFTP._send(fake, "@pwd"), b"data")


if __name__ == "__main__":
    unittest.main()
