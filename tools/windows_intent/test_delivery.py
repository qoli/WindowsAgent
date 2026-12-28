"""Synthetic Windows and Desktop records. No network, screen, or model access."""

import copy
from hashlib import sha256
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock
import xml.etree.ElementTree as ET

import delivery
import inbox
import observe
import osd
import pc
import receiver
from test_receiver import Channel, THREAD, TURN, batch, ident, jpg
from transport import TransportError
from windows_companion.frame import observation_ms
from windows_osd.scene import parse_xml, serialize

XML = '<overlay x="448" y="31"><text>先保留 &amp; 比較</text><arrow x1="810" y1="30" x2="710" y2="100">指這裡</arrow><tag x1="820" y1="30" x2="910" y2="100">詞綴</tag></overlay>'
NOTE = "F9｜說明\n<!--F9OSD " + XML + " -->"


class Link(Channel):
    def __init__(self, *batches):
        super().__init__(*batches)
        self.states = {b["id"]: "waiting" for b in batches}
        self.delivered = []
        self.draw_counts = {}
        self.q = dict(
            version=1,
            index=self.index["revision"],
            revision=ident(95),
            states=self.states,
        )

    def transition(self, bid, before, after):
        if self.states[bid] != before:
            raise TransportError("sftp_closed")
        self.states[bid] = after

    def __enter__(self):
        return self

    def __exit__(self, *args):
        pass

    def get(self, name, limit):
        if name == "queue.json":
            return json.dumps(self.q).encode()
        if name != "status.json":
            return super().get(name, limit)
        payload, xml, _ = self.delivered[-1]
        count = len(parse_xml(xml.decode())["tags"])
        return json.dumps(
            {
                "last": {"batch": payload["batch"]},
                "osd": {
                    "batch": payload["batch"],
                    "stage": payload["stage"],
                    "sequence": payload["sequence"],
                    "phase": "shown",
                    "requested": count,
                    "marks": count,
                    **self.draw_counts,
                },
            }
        ).encode()

    def answer(self, body, xml, reference):
        self.delivered.append((inbox.decode(body), xml, reference))


class DeliveryTests(unittest.TestCase):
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
            prompt="A only",
            folder="/C:/Private/WindowsIntent",
            osd=inbox.DEFAULT_OSD,
            visualLog=True,
        )
        inbox.put(self.root / "profile.json", self.p)
        self.a = batch(1)
        self.b = batch(2)
        self.bid = self.a["id"]
        self.c = Link(self.a)
        self.path = inbox.receipt(self.root, self.bid)

    def send(self):
        inbox.receive(self.root, self.p, self.c)
        self.item = inbox.claim(self.root, self.p, self.bid, self.c.transition, True)
        inbox.acknowledge(self.root, self.bid, THREAD, TURN)

    def post(self, reply, turn=TURN):
        return osd.deliver(
            self.root, self.p, self.bid, turn, reply, lambda: True, lambda *_: self.c
        )

    def test_steer_and_marker_lifecycle(self):
        self.send()
        self.assertIn("F9完畢", self.item["prompt"])
        self.assertIn("--start", self.item["prompt"])
        self.assertEqual(self.c.states[self.bid], "dispatching")
        delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(self.c.states[self.bid], "answering")
        with self.assertRaisesRegex(ValueError, "wrong_answer_turn"):
            self.post({"stage": "accepted"}, THREAD)
        self.assertEqual(self.post({"stage": "accepted"})["sequence"], 2)
        self.assertEqual(self.post({"stage": "viewing"})["sequence"], 3)
        reply = {"stage": "partial", "text": NOTE, "view": self.item["lastImage"]}
        out = self.post(reply)
        self.assertEqual((out["stage"], out["marks"]), ("live", 2))
        self.assertNotIn("arrows", out)  # Legacy listener without per-type evidence.
        body, xml, ref = self.c.delivered[-1]
        self.assertEqual(body["layoutSha256"], sha256(xml).hexdigest())
        self.assertIn(b"<arrow", xml)
        self.assertIsNone(ref)
        self.assertEqual(self.post({**reply, "stage": "final"})["stage"], "final")
        with self.assertRaises(ValueError):
            self.post(reply)
        delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(self.c.states[self.bid], "done")

    def test_partial_and_unplaced_marks_are_not_counted_as_drawn(self):
        self.send()
        reply = {"text": NOTE, "view": self.item["lastImage"]}
        self.c.draw_counts = dict(
            boxes=0, arrows=1, marks=1, referenceLabels=1, reason="target_unverified"
        )
        progress = self.post({**reply, "stage": "partial"})
        self.assertEqual(progress["phase"], "shown")
        self.assertEqual(progress["arrows"], 1)
        self.assertEqual(progress["boxes"], 0)
        self.assertEqual(progress["referenceLabels"], 1)
        self.c.draw_counts.update(arrows=0, marks=0, referenceLabels=2)
        self.post({**reply, "stage": "final"})
        receipt = inbox.get(self.path)
        self.assertEqual(receipt["state"], "sent")
        self.assertEqual(receipt["osd"]["phase"], "shown")
        self.assertEqual(receipt["osd"]["marks"], 0)
        self.assertEqual(receipt["osd"]["referenceLabels"], 2)

    def test_invalid_mark_breakdown(self):
        scene = parse_xml(XML)
        for override in (
            dict(boxes=0, arrows=2),
            dict(boxes=2, arrows=0),
            dict(boxes=True),
            dict(referenceLabels=1),
            dict(marks=1),
        ):
            self.c.draw_counts = dict(boxes=1, arrows=1, referenceLabels=0)
            self.c.draw_counts.update(override)
            payload = dict(batch=self.bid, sequence=3, stage="final")
            with self.assertRaisesRegex(ValueError, "bad_osd_counts"):
                osd.publish(self.c, payload, scene)

    def test_reconnect_follows_only_the_latest_accepted_answer(self):
        self.send()
        res = receiver.listen(self.root, self.p)
        self.assertEqual(res["resume"]["turnId"], TURN)
        self.assertEqual(res["resume"]["lastImage"], self.item["lastImage"])
        self.assertFalse(inbox.pending(self.root, self.p))
        receiver.stop_session(self.root, res["token"])
        self.post({"stage": "final", "text": NOTE, "view": self.item["lastImage"]})
        self.assertIsNone(receiver.listen(self.root, self.p)["resume"])

    def test_orphan_answer_expires_without_resending(self):
        self.send()
        now = observe.now_ms()
        r = {
            **inbox.get(self.path),
            "sentAt": (now - 500_000) / 1000,
            "watch": {"untilMs": now + 23_000},
        }
        inbox.put(self.path, r)
        self.assertEqual(
            delivery.reconnect_answer(self.root, self.p)["until"], now + 173_000
        )
        delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(self.c.states[self.bid], "answering")
        r["watch"]["untilMs"] = now - 215_000
        inbox.put(self.path, r)
        self.assertIsNone(delivery.reconnect_answer(self.root, self.p))
        delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(self.c.states[self.bid], "done")
        self.assertEqual(inbox.get(self.path)["osd"]["reason"], "answer_expired")
        self.assertFalse(inbox.pending(self.root, self.p))

    def test_refresh_during_wait_keeps_the_authorized_thread(self):
        token = receiver.listen(self.root, self.p)["token"]
        health = self.root / "receiver.json"
        inbox.put(health, {"state": "starting"})
        with (
            mock.patch.object(receiver, "STATE", self.root),
            mock.patch.object(receiver, "HEALTH", health),
            mock.patch.object(receiver, "running", return_value=True),
            mock.patch.object(
                receiver, "load_profile", return_value={**self.p, "prompt": "updated"}
            ) as profile,
        ):
            self.assertEqual(receiver.wait(self.p, 0, token)["state"], "idle")
            for key, value in (
                ("route", ident(6)),
                ("threadId", TURN),
                ("folder", "/C:/Other/WindowsIntent"),
            ):
                profile.return_value = {**self.p, key: value}
                with self.assertRaisesRegex(ValueError, "profile_changed"):
                    receiver.wait(self.p, 0, token)

    def test_cancel_wins_during_claim_and_survives_resync(self):
        inbox.receive(self.root, self.p, self.c)
        self.c.transition(self.bid, "waiting", "cancelled")
        with self.assertRaises(TransportError):
            inbox.claim(self.root, self.p, self.bid, self.c.transition)
        self.assertFalse(self.path.exists())
        for _ in range(2):
            inbox.receive(self.root, self.p, self.c, self.c.q)
            delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(inbox.get(self.path)["state"], "cancelled")
        self.assertFalse(list((self.root / "frames").glob("*.jpg")))
        self.assertEqual(inbox.pending(self.root, self.p), [])

    def test_pending_rollback_restores_prior_osd(self):
        self.send()
        self.c.index["batches"].append(self.b)
        self.c.states[self.b["id"]] = "waiting"
        inbox.receive(self.root, self.p, self.c)
        self.assertEqual(self.post({"stage": "viewing"})["phase"], "superseded")
        self.c.states[self.b["id"]] = "cancelled"
        delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(
            self.post({"stage": "final", "text": NOTE, "view": self.item["lastImage"]})[
                "marks"
            ],
            2,
        )

    def test_missing_ack_is_never_retried(self):
        inbox.receive(self.root, self.p, self.c)
        inbox.claim(self.root, self.p, self.bid, self.c.transition)
        delivery.reconcile(self.root, self.p, self.c, self.c.q)
        self.assertEqual(receiver.uncertain(self.root, THREAD), [self.bid])
        self.assertEqual(self.c.states[self.bid], "dispatching")
        self.assertEqual(inbox.pending(self.root, self.p), [])

    def test_queue_snapshot_version_and_paths(self):
        state = {"last": {"revision": ident(9)}, "queue": {"revision": ident(95)}}
        self.assertEqual(delivery.queue_snapshot(self.c, state), self.c.q)
        self.c.q["revision"] = ident(97)
        self.assertIsNone(delivery.queue_snapshot(self.c, state))
        self.c.q["states"]["../../test"] = "waiting"
        with self.assertRaisesRegex(ValueError, "invalid_windows_queue"):
            delivery.queue_snapshot(self.c, state)

    def test_two_exes_keep_one_authorized_thread_with_separate_prompts(self):
        selected = dict(
            threadId=THREAD,
            prompt="Only B",
            osd=dict(preferredPosition=[111, 222], maxTags=1),
            visualLog=False,
        )
        windows = dict(
            version=1,
            executable="Game.exe",
            path=r"C:\Game.exe",
            route=self.p["route"],
            enabled=True,
        )
        with mock.patch.object(pc, "binding", return_value=selected.copy()):
            p, installed = pc.compose_profiles(
                self.p, windows, "Other.exe", r"C:\Other.exe"
            )
        self.assertNotIn("threadId", installed["additional"][0])
        for name in ("threadId", "prompt", "osd", "visualLog"):
            self.assertNotIn(name, installed["additional"][0])
        inbox.put(self.root / "profile.json", p)
        self.p = inbox.load_profile(self.root)
        self.b["rule"]["id"] = "Other.exe"
        self.assertFalse(inbox.matches(self.b, p))
        self.b["route"] = installed["additional"][0]["route"]
        self.assertTrue(inbox.matches(self.b, p))
        self.c = Link(self.a, self.b)
        self.send()
        self.assertIn("A only", self.item["prompt"])
        self.assertNotIn("Only B", self.item["prompt"])
        self.assertNotIn("--start", self.item["prompt"])
        self.bid = self.b["id"]
        self.send()
        self.assertIn("Only B", self.item["prompt"])
        self.assertNotIn("A only", self.item["prompt"])
        self.assertNotIn("--start", self.item["prompt"])
        self.assertEqual(
            self.post({"stage": "final", "view": self.item["lastImage"], "text": NOTE})[
                "marks"
            ],
            1,
        )
        self.assertEqual(self.c.delivered[-1][0]["route"], self.b["route"])
        with mock.patch.object(
            pc, "binding", return_value={**selected, "threadId": TURN}
        ):
            with self.assertRaisesRegex(ValueError, "different_destination"):
                pc.compose_profiles(p, installed, "Third.exe", r"C:\Third.exe")
        for name, value in (
            ("threadId", TURN),
            ("route", p["route"]),
            ("executable", "GAME.EXE"),
        ):
            bad = copy.deepcopy(p)
            bad["additional"][0][name] = value
            inbox.put(self.root / "profile.json", bad)
            with self.assertRaises(ValueError):
                inbox.load_profile(self.root)
        mac, win = pc.compose_profiles(p, installed, "Other.exe")
        self.assertFalse(mac["additional"] or win["additional"])

    def test_rule_policy_cannot_silently_retarget(self):
        selected = dict(
            threadId=THREAD, prompt="Updated", osd=inbox.DEFAULT_OSD, visualLog=True
        )
        with mock.patch.object(pc, "binding", return_value=selected.copy()):
            pc.refresh_rule(self.root, "Game.exe")
        after = inbox.load_profile(self.root)
        self.assertEqual(
            (after["prompt"], after["route"]), ("Updated", self.p["route"])
        )
        with mock.patch.object(
            pc, "binding", return_value={**selected, "threadId": TURN}
        ):
            with self.assertRaisesRegex(ValueError, "retarget_required"):
                pc.refresh_rule(self.root, "Game.exe")
        self.assertEqual(inbox.load_profile(self.root), after)

    def test_xml_is_only_presentation(self):
        scene = parse_xml(XML)
        self.assertTrue(scene["tags"][0]["arrow"])
        self.assertEqual(parse_xml(serialize(scene).decode()), scene)
        labels = parse_xml(
            '<overlay><arrow x1="700" y1="100" x2="400" y2="100">目標</arrow></overlay>'
        )
        self.assertEqual(labels["summary"], "")
        self.assertEqual(parse_xml(serialize(labels).decode()), labels)
        for bad in [
            XML + XML,
            "<!DOCTYPE overlay>" + XML,
            XML.replace("<text>", "<script>"),
            XML.replace("x1=", "x2=", 1),
            XML.replace("x1=", "command=", 1),
            XML.replace('x2="710"', 'x2="1001"'),
            XML.replace("先保留", "\u202e"),
            XML.replace("<overlay ", '<overlay xmlns:foo="demo" '),
            XML.replace("810", "710").replace("30", "100"),
            "<overlay/>",
        ]:
            with self.assertRaises((ValueError, ET.ParseError)):
                parse_xml(bad)
        display, format = osd.presentation(NOTE, False)
        self.assertEqual(display["tags"], [])
        self.assertNotIn("F9OSD", display["summary"])
        self.assertEqual(format, "image_unconfirmed")

    def test_corresponding_followup_image_only_and_cleanup(self):
        self.send()
        d = self.root / "observed"
        d.mkdir()
        r = inbox.get(self.path)
        refs = [dict(self.a["frames"][0], id=ident(i)) for i in (501, 502)]
        for f in refs:
            (d / (f["id"] + ".jpg")).write_bytes(jpg())
        inbox.put(
            self.path,
            {
                **r,
                "observations": refs,
                "watch": {"untilMs": observe.now_ms() + 150000},
            },
        )
        display = self.post(
            {
                "stage": "partial",
                "text": NOTE,
                "view": str(d / (refs[0]["id"] + ".jpg")),
            }
        )
        self.assertEqual(display["marks"], 2)
        payload, _, ref = self.c.delivered[-1]
        self.assertEqual(ref, jpg())
        self.assertGreater(payload["watchUntilMs"], payload["atMs"] + 30000)
        self.assertEqual(payload["reference"], refs[0])
        self.post({"stage": "final", "text": NOTE, "view": "/untrusted/random.jpg"})
        self.assertEqual(self.c.delivered[-1][2], None)
        self.assertEqual(inbox.get(self.path)["osd"]["marks"], 0)
        self.assertFalse(list(d.iterdir()))

    def test_observe_is_one_finite_request_and_follows_the_original_turn(self):
        self.send()
        token = receiver.listen(self.root, self.p)["token"]
        start = observe.now_ms()
        data = dict(
            runId="evr_" + ident(999),
            sessionId="vlogsession_" + ident(888),
            fromMs=start,
            untilMs=start + 125000,
            cursor=31,
            state="recording",
            endsAt="test",
            frames=0,
            gaps=0,
            tapFailures=0,
            created=False,
            events=[],
        )
        with mock.patch.object(observe, "timeline", return_value=data) as rpc:
            with mock.patch.dict(os.environ, CODEX_THREAD_ID=TURN):
                with self.assertRaisesRegex(ValueError, "wrong_desktop_thread"):
                    observe.observe(
                        self.root, self.p, self.bid, seconds=125, mode="start"
                    )
            with mock.patch.dict(os.environ, CODEX_THREAD_ID=THREAD):
                for seconds in [0, 3601]:
                    with self.assertRaisesRegex(ValueError, "duration_out_of_range"):
                        observe.observe(
                            self.root, self.p, self.bid, seconds=seconds, mode="start"
                        )
                out = observe.observe(
                    self.root, self.p, self.bid, seconds=125, mode="start"
                )
                self.assertFalse(out["created"])
                self.assertGreater(out["remainingMs"], 30000)
                with self.assertRaisesRegex(ValueError, "already_requested"):
                    observe.observe(self.root, self.p, self.bid, seconds=55)
                rpc.assert_called_once()
                frame = {**self.a["frames"][0], "observedMs": start + 300}
                with mock.patch.object(
                    observe,
                    "current_frame",
                    return_value=(frame, jpg(), {"foreground": "Different.exe"}),
                ):
                    result = observe.observe(self.root, self.p, self.bid, mode="frame")
                self.assertEqual(result["foreground"], "Different.exe")
                self.assertEqual(inbox.get(self.path)["turnId"], TURN)
                self.post({"skip": "interrupted"})
                with self.assertRaisesRegex(ValueError, "closed_answer"):
                    observe.observe(self.root, self.p, self.bid, mode="status")
                receiver.stop_session(self.root, token)
                with self.assertRaisesRegex(ValueError, "inactive_router"):
                    observe.observe(self.root, self.p, self.bid, mode="status")

    def test_time_supports_windows_100ns(self):
        for stamp in (
            "2026-12-27T16:17:09.2155661Z",
            "2026-12-28T00:17:09.215566100+08:00",
            "2026-12-27T16:17:09.215Z",
        ):
            self.assertEqual(observation_ms(stamp), 1798388229215)
        self.assertEqual(observation_ms("2026-12-27T16:17:09Z"), 1798388229000)
        with self.assertRaises(ValueError):
            observation_ms("2026-12-27T16:17:09")
