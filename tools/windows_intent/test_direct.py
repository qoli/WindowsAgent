"""Isolated Codex and Windows journals. No model, network or device access."""

import json
from pathlib import Path
import tempfile
import time
import unittest
from unittest import mock

import delivery
import direct
import direct_delivery as flow
import inbox
import receiver
from codex_rpc import AppServer
from test_delivery import Link, NOTE
from test_receiver import THREAD, TURN, batch, ident


class Fixture(Link):
    def get(self, name, limit):
        if name == "status.json" and not self.delivered:
            return json.dumps(
                dict(
                    last=dict(revision=self.q["index"]),
                    queue=dict(revision=self.q["revision"]),
                )
            ).encode()
        return super().get(name, limit)


class Server:
    thread = THREAD
    mode = "queue"
    turns_status = "idle"
    lost = False

    def __init__(self):
        self.q = []
        self.entries = []
        self.calls = []
        self.turn = dict(id=TURN, status="inProgress", completedAt=None)

    def status(self):
        return self.turns_status

    def turns(self, limit=4):
        return [self.turn]

    def items(self, turn, **kw):
        return self.entries

    def queued(self):
        return self.q

    def take(self, row=None):
        if row is None:
            row = self.q.pop()
        self.entries.append(
            dict(
                type="userMessage",
                clientId=row["clientUserMessageId"],
                content=row["input"],
            )
        )

    def call(self, method, **kw):
        self.calls.append((method, kw))
        if method == "thread/queue/add":
            row = dict(id="entry", **kw)
            self.q.append(row)
            if self.lost:
                raise ValueError("rpc_timeout")
            return {"queuedSubmission": row}
        if method == "thread/queue/delete":
            assert kw["queuedSubmissionId"] == self.q[-1]["id"]
            self.q.pop()
            return {"deleted": True}
        assert method in ("turn/start", "turn/steer")
        self.take(kw)
        return {"turnId": TURN, "turn": self.turn}


class DirectTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        inbox.prepare(self.root)
        self.p = dict(
            version=1,
            threadId=THREAD,
            folder="/C:/Private/WindowsIntent",
            route=ident(0),
            executable="Game.exe",
            prompt="Advice only.",
        )
        inbox.put(self.root / "profile.json", self.p)
        self.b = batch(1, 2)
        for f in self.b["frames"]:
            f["observedMs"] = f["pressedMs"] = int(time.time() * 1000)
        self.bid = self.b["id"]
        self.path = inbox.receipt(self.root, self.bid)
        self.image = str(self.root / "frames" / (self.b["frames"][-1]["id"] + ".jpg"))
        self.link = Fixture(self.b)
        inbox.receive(self.root, self.p, self.link)
        self.server = Server()
        self.router = self.create()

    def create(self):
        return direct.Router(
            self.root, self.p, self.server, lambda: True, lambda *_: self.link
        )

    def project(self):
        delivery.reconcile(self.root, self.p, self.link, self.link.q)

    def record(self):
        return inbox.get(self.path)

    def test_queue_requires_correlated_turn_then_exact_view_and_public_reply(self):
        self.assertEqual(self.router.tick(True), "codex_queued")
        self.project()
        self.assertEqual(self.link.states[self.bid], "waiting")
        self.assertEqual(
            receiver.last_delivery(self.root, self.p)["delivery"], "codex_queued"
        )
        self.assertEqual(receiver.uncertain(self.root, THREAD), [])
        self.assertEqual(inbox.pending(self.root, self.p), [])
        self.assertNotIn("turnId", self.record())
        self.assertEqual(self.router.tick(True), "codex_queued")
        row = self.server.q.pop()
        self.assertIn(self.image, row["input"][0]["text"])
        self.assertEqual(self.router.resolve(), "checking_receipt")
        self.assertNotIn("turnId", self.record())
        self.server.take(row)
        self.assertEqual(self.router.resolve(), "accepted")
        self.assertEqual(self.record()["turnId"], TURN)
        self.project()
        self.assertEqual(self.link.states[self.bid], "answering")
        self.server.turn["status"] = "interrupted"
        self.server.entries.extend(
            [
                dict(type="imageView", path="another.jpg"),
                dict(type="agentMessage", phase="commentary", text="F9｜wrong image"),
            ]
        )
        self.router.poll()
        self.assertEqual(self.record()["progress"]["stage"], "accepted")
        self.server.entries.append(dict(type="imageView", path=self.image))
        self.router.poll()
        self.assertEqual(self.record()["progress"]["stage"], "viewing")
        self.server.entries.extend(
            [
                dict(type="reasoning", text="private"),
                dict(type="agentMessage", phase="commentary", text="private"),
                dict(type="agentMessage", phase="commentary", text=NOTE),
            ]
        )
        self.router.poll()
        self.router.poll()
        self.assertEqual(self.record()["streamed"], 1)
        self.assertEqual(self.record()["progress"]["stage"], "live")
        self.server.entries.append(
            dict(type="agentMessage", phase="final_answer", text=NOTE)
        )
        self.server.turn.update(status="completed", completedAt=5)
        self.router.poll()
        self.project()
        self.assertEqual(self.record()["osd"]["format"], "xml")
        self.assertEqual(self.link.states[self.bid], "done")
        self.assertTrue(
            all(
                b"private" not in x and b"wrong image" not in x
                for _, x, _ in self.link.delivered
            )
        )
        self.assertEqual(len(self.server.calls), 1)

    def test_cancel_windows_after_enqueue_only_deletes_own_entry(self):
        self.router.tick(True)
        other = dict(id="other", clientUserMessageId=TURN, input=[])
        self.server.q.insert(0, other)
        self.link.transition(self.bid, "waiting", "cancelled")
        self.project()
        self.assertEqual(self.router.resolve(), "cancelled")
        self.assertEqual(self.server.q, [other])
        self.assertEqual(self.record()["direct"]["cancelledBy"], "windows")
        self.assertNotIn("turnId", self.record())

    def test_cancel_before_claim_never_calls_server_write(self):
        self.link.transition(self.bid, "waiting", "cancelled")
        self.assertEqual(self.router.tick(True), "changed")
        self.assertFalse(self.server.calls)
        self.assertFalse(self.path.exists())

    def test_late_cancel_does_not_claim_recall_or_publish(self):
        self.router.tick(True)
        self.server.take()
        self.link.transition(self.bid, "waiting", "cancelled")
        self.project()
        self.assertEqual(self.router.resolve(), "already_taken")
        self.assertTrue(self.record()["direct"]["cancelTooLate"])
        self.assertEqual(self.record()["state"], "sent")
        self.assertIsNone(self.router.answer)
        self.assertEqual(len(self.server.calls), 1)

    def test_pause_withdraws_only_confirmed_pending_entry(self):
        self.router.tick(True)
        self.assertEqual(self.router.resolve(stopping=True), "cancelled")
        self.project()
        self.assertEqual(self.link.states[self.bid], "cancelled")
        self.assertFalse(self.server.q)

    def test_expiry_does_not_resubmit(self):
        self.router.tick(True)
        with mock.patch.object(direct, "QUEUE_SECONDS", 0):
            self.assertEqual(self.router.resolve(), "cancelled")
        self.assertEqual(self.record()["direct"]["cancelledBy"], "expired")
        self.assertEqual(self.router.tick(True), "listening")
        self.assertEqual(len(self.server.calls), 2)

    def test_edited_entry_is_not_deleted(self):
        self.router.tick(True)
        self.server.q[0]["input"][0]["text"] = "edited in Desktop"
        with self.assertRaisesRegex(ValueError, "codex_queue_entry_changed"):
            self.router.resolve(stopping=True)
        self.assertEqual(len(self.server.calls), 1)

    def test_lost_ack_restart_recovers_without_retry(self):
        self.server.lost = True
        with self.assertRaisesRegex(ValueError, "rpc_timeout"):
            self.router.tick(True)
        self.assertEqual(receiver.uncertain(self.root, THREAD), [self.bid])
        with self.assertRaisesRegex(ValueError, "unresolved_delivery"):
            receiver.listen(self.root, self.p)
        child = self.create()
        child.recover(None)
        self.assertEqual(child.resolve(), "codex_queued")
        self.assertEqual(self.link.states[self.bid], "waiting")
        self.server.take()
        self.assertEqual(child.resolve(), "accepted")
        self.assertEqual(len(self.server.calls), 1)

    def test_mismatched_receipt_never_becomes_sent(self):
        self.router.tick(True)
        self.server.take()
        self.server.entries[0]["clientId"] = THREAD
        self.assertEqual(self.router.resolve(), "checking_receipt")
        self.router.missing_since -= 30
        with self.assertRaisesRegex(ValueError, "unconfirmed_delivery"):
            self.router.resolve()
        self.assertEqual(receiver.uncertain(self.root, THREAD), [self.bid])
        self.assertNotIn("turnId", self.record())

    def test_recovery_after_successful_rename_does_not_rename_twice(self):
        self.router.tick(True)
        record = self.record()
        del record["direct"]["released"]
        inbox.put(self.path, record)
        self.link.delivered.clear()
        child = self.create()
        child.recover(None)
        self.assertEqual(child.resolve(), "codex_queued")
        self.assertTrue(self.record()["direct"]["released"])
        self.assertEqual(len(self.server.calls), 1)

    def test_cancel_racing_with_ack_is_recorded_as_late(self):
        self.router.tick(True)
        self.server.take()
        self.router.resolve()
        self.link.transition(self.bid, "waiting", "cancelled")
        self.project()
        self.assertTrue(self.record()["direct"]["cancelTooLate"])
        self.assertEqual(self.record()["osd"]["phase"], "superseded")

    def test_stop_cannot_hide_an_orphan_submission(self):
        self.router.tick(True)
        with self.assertRaisesRegex(ValueError, "direct_stop_unconfirmed"):
            receiver.pause_router(self.root)

    def test_newer_frames_stay_cancellable_while_codex_has_an_entry(self):
        later = batch(2)
        self.link = Fixture(self.b, later)
        inbox.receive(self.root, self.p, self.link)
        self.router.tick(True)
        self.router.tick(True)
        self.assertEqual(len(self.server.q), 1)
        self.assertEqual(self.link.states[later["id"]], "waiting")
        self.link.transition(later["id"], "waiting", "cancelled")
        self.project()
        self.server.take()
        self.router.tick(True)
        self.assertEqual(len(self.server.calls), 1)

    def test_duplicate_submit_is_blocked_even_if_client_id_is_reused(self):
        req = inbox.claim(
            self.root, self.p, self.bid, self.link.transition, direct="queue"
        )
        flow.submit(self.server, self.root, req, "thread/queue/add", {})
        with self.assertRaisesRegex(ValueError, "wrong_submission"):
            flow.submit(self.server, self.root, req, "thread/queue/add", {})
        self.assertEqual(len(self.server.calls), 1)

    def test_paused_between_claim_and_submission(self):
        self.router.authorized = mock.Mock(side_effect=[True, False])
        self.assertEqual(self.router.tick(True), "paused")
        self.project()
        self.assertEqual(self.link.states[self.bid], "cancelled")
        self.assertFalse(self.server.calls)

    def test_default_steer_has_no_queue_fallback(self):
        self.server.mode = receiver.DEFAULT_MODE
        self.server.turns_status = "active"
        self.router.tick(True)
        method, kw = self.server.calls[0]
        self.assertEqual(method, "turn/steer")
        self.assertEqual(kw["expectedTurnId"], TURN)
        self.assertIn("F9完畢", kw["input"][0]["text"])
        self.assertTrue(self.record()["steeringRequested"])
        self.server.entries.extend(
            [
                dict(type="imageView", path=self.image),
                dict(
                    type="agentMessage",
                    phase="final_answer",
                    text="unrelated conversation",
                ),
            ]
        )
        self.server.turn.update(status="completed", completedAt=1)
        self.router.poll()
        self.assertEqual(self.record()["osd"]["stage"], "interrupted")
        self.assertEqual(len(self.server.calls), 1)

    def test_idle_shared_server_starts_one_turn(self):
        self.server.mode = "steer"
        self.router.tick(True)
        self.assertEqual(self.server.calls[0][0], "turn/start")
        self.assertEqual(self.record()["turnId"], TURN)

    def test_failed_steer_does_not_queue_or_replay(self):
        self.server.mode = "steer"
        self.server.turns_status = "active"
        self.server.call = mock.Mock(side_effect=ValueError("turn_changed"))
        with self.assertRaisesRegex(ValueError, "turn_changed"):
            self.router.tick(True)
        self.router.tick(True)
        self.assertEqual(self.server.call.call_count, 1)
        self.assertEqual(receiver.uncertain(self.root, THREAD), [self.bid])

    def test_boundary_and_real_interrupt(self):
        a = flow.Answer(self.bid, TURN, self.image)
        self.server.entries.extend(
            [
                dict(type="imageView", path=self.image),
                dict(type="userMessage", content=[]),
                dict(type="agentMessage", phase="final_answer", text="private"),
            ]
        )
        self.assertEqual(a.poll(self.server), {"skip": "redirected"})
        self.server.turn.update(status="interrupted", completedAt=4)
        self.assertEqual(a.poll(self.server), {"skip": "interrupted"})

    def test_transport_methods_are_scoped(self):
        for mode, forbidden in (("steer", "thread/queue/add"), ("queue", "turn/start")):
            server = AppServer(THREAD, mode)
            for method in (
                "thread/resume",
                "thread/start",
                "turn/interrupt",
                forbidden,
            ):
                with self.assertRaisesRegex(ValueError, "unsupported_codex_method"):
                    server.call(method)

    def test_exclusion_and_readback(self):
        worker = dict(transport="direct", mode="queue", pid=42)
        lease = receiver.listen(self.root, self.p, worker=worker)
        with self.assertRaisesRegex(ValueError, "router_already_listening"):
            receiver.listen(self.root, self.p)
        with (
            mock.patch.object(receiver, "STATE", self.root),
            mock.patch.object(receiver, "HEALTH", self.root / "receiver.json"),
        ):
            self.router.tick(True)
            stats = receiver.status(self.p)
        self.assertEqual(
            (stats["defaultMode"], stats["mode"], stats["transport"]),
            ("steer", "queue", "direct"),
        )
        self.assertEqual((stats["waitingBatches"], stats["waitingFrames"]), (1, 2))
        self.assertEqual(stats["codexQueued"], [self.bid])
        self.assertFalse(stats["uncertain"])
        receiver.stop_session(self.root, lease["token"])
