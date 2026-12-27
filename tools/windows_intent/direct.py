"""One local sender per approved F9 route. No Desktop relay turn required."""

import json
import os
from pathlib import Path
import select
import subprocess
import sys
import time

import receiver
from codex_rpc import AppServer, WRITES
from delivery import answer_deadline, queue_snapshot
from direct_delivery import (
    Answer,
    accepted_turn,
    cancel_pending,
    outstanding,
    plan,
    queue_match,
    submit,
    update,
)
from inbox import (
    STATE,
    acknowledge,
    claim,
    decode,
    get,
    load_profile,
    locked,
    pending,
    put,
    receipt,
    require,
)
from osd import deliver, queued
from transport import SFTP, TransportError


# This is the lifetime of a *waiting submission*. An accepted answer uses
# answer_deadline(), including any observation window chosen by the agent.
QUEUE_SECONDS = 150
ACK_GRACE = 15


class Router:
    def __init__(self, root, profile, server, authorized, connect=SFTP):
        require(server.thread == profile["threadId"], "target_changed")
        self.root = root
        self.p = profile
        self.server = server
        self.authorized = authorized
        self.connect = connect
        self.answer = self.awaiting = self.missing_since = None

    def recover(self, resume):
        with locked(self.root):
            held = list(outstanding(self.root, self.server.thread))
        require(len(held) <= 1, "multiple_unconfirmed_deliveries")
        if held:
            bid, r = held[0]
            d = r.get("direct", {})
            require(
                d.get("mode") == self.server.mode
                and d.get("remoteHost") == getattr(self.server, "remote_host", None)
                and d["route"]
                in {p["route"] for p in (self.p, *self.p.get("additional", []))},
                "unresolved_delivery",
            )
            self.awaiting = bid
        if resume:
            self.answer = Answer(
                resume["id"],
                resume["turnId"],
                resume["lastImage"],
                mixed=True,
                direct=get(receipt(self.root, resume["id"])).get("direct"),
            )

    def publish(self, reply):
        a = self.answer
        out = deliver(
            self.root, self.p, a.bid, a.turn, reply, self.authorized, self.connect
        )
        if reply.get("skip") or reply.get("stage") == "final":
            self.answer = None
        return out

    def follow(self, bid, turn, r):
        if self.answer:
            self.publish({"skip": "redirected"})
        image = self.root / "frames" / (r["direct"]["image"] + ".jpg")
        self.answer = Answer(
            bid, turn, str(image), mixed=r["steeringRequested"], direct=r["direct"]
        )
        self.publish({"stage": "accepted"})

    def poll(self):
        a = self.answer
        record = get(receipt(self.root, a.bid))
        if "osd" in record:
            self.answer = None
            return
        if time.time_ns() // 1_000_000 >= answer_deadline(record):
            self.publish({"skip": "timeout"})
            return
        reply = a.poll(self.server)
        if reply:
            self.publish(reply)

    def release(self, bid, d, channel, *, recovering=False):
        # A durable Codex queue entry is still cancellable. Return the marker
        # to the tray. The Mac receipt prevents any second claim of the batch.
        if recovering:
            # A disconnect might have lost only the SFTP rename reply.
            status = decode(channel.get("status.json", 4096))
            snapshot = queue_snapshot(channel, status)
            if not snapshot:
                return
            marker = snapshot["states"].get(bid)
            if marker in (None, "cancelled"):
                update(self.root, bid, d["clientId"], cancelRequested=True)
                return
            require(marker in ("waiting", "dispatching"), "unexpected_queue_state")
            if marker == "dispatching":
                channel.transition(bid, "dispatching", "waiting")
        else:
            channel.transition(bid, "dispatching", "waiting")
        update(self.root, bid, d["clientId"], released=True)
        if self.authorized():
            queued(self.root, self.p, channel, active=True, bid=bid, codex_waiting=True)

    def cancel_reservation(self, bid):
        # No input can have reached Codex before the write-ahead marker.
        with locked(self.root):
            path = receipt(self.root, bid)
            r = get(path)
            require(
                r["state"] == "dispatching" and not r["direct"].get("attempted"),
                "stale_submission",
            )
            r["direct"]["cancelledBy"] = "inactive"
            put(path, {**r, "state": "cancelled", "reserved": False})
        self.awaiting = None

    def send(self, bid):
        method, params = plan(self.server)
        with self.connect(self.p["folder"], self.root) as channel:
            if not self.authorized():
                return "paused"
            try:
                request = claim(
                    self.root,
                    self.p,
                    bid,
                    channel.transition,
                    method == "turn/steer",
                    direct=self.server.mode,
                    remote_host=getattr(self.server, "remote_host", None),
                )
            except TransportError:
                # A cancellation can win the only Windows-side reservation.
                # Nothing was submitted. Let the receiver refresh the mirror.
                return "changed"
            except ValueError as exc:
                if str(exc) == "not_next_or_already_claimed":
                    return "changed"
                raise
            self.awaiting = bid
            if not self.authorized():
                self.cancel_reservation(bid)
                return "paused"
            tid = submit(self.server, self.root, request, method, params)
            r = get(receipt(self.root, bid))
            if tid is None:
                self.release(bid, r["direct"], channel)
                return "codex_queued"
        self.awaiting = None
        self.follow(bid, tid, r)
        return "answering"

    def resolve(self, *, stopping=False):
        bid = self.awaiting
        r = get(receipt(self.root, bid))
        d = r["direct"]
        require(r["threadId"] == self.server.thread, "target_changed")
        if r["state"] != "dispatching":
            # A manual, independently verified acknowledgement won.
            self.awaiting = self.missing_since = None
            if r["state"] == "sent" and not stopping:
                self.follow(bid, r["turnId"], r)
            return "resolved"
        if not d.get("attempted"):
            self.cancel_reservation(bid)
            return "cancelled"
        missing = not (self.root / "frames" / (d["image"] + ".jpg")).is_file()
        cancelled = d.get("cancelRequested") or missing
        if self.server.mode == "queue":
            qid = queue_match(self.server.queued(), d)
            if qid:
                self.missing_since = None
                if not d.get("queuedId") or d.get("uncertain"):
                    r = update(
                        self.root, bid, d["clientId"], queuedId=qid, uncertain=False
                    )
                    d = r["direct"]
                reason = None
                if cancelled:
                    reason = "windows" if d.get("cancelRequested") else "image_removed"
                elif stopping:
                    reason = "pause"
                elif time.time() - r["at"] >= QUEUE_SECONDS:
                    reason = "expired"
                if reason:
                    if cancel_pending(self.server, self.root, bid, d, reason):
                        self.awaiting = None
                        return "cancelled"
                elif not d.get("released"):
                    with self.connect(self.p["folder"], self.root) as channel:
                        self.release(bid, d, channel, recovering=True)
                    return "codex_queued"
                else:
                    return "codex_queued"
        # A queue entry can disappear a moment before its turn is queryable.
        # If neither side has evidence, never infer success or send it again.
        tid = accepted_turn(self.server, d)
        if tid:
            acknowledge(
                self.root,
                bid,
                self.server.thread,
                tid,
                client=d["clientId"],
                late=bool(cancelled),
            )
            self.awaiting = self.missing_since = None
            if not cancelled and not stopping:
                self.follow(bid, tid, r)
            return "accepted" if not cancelled else "already_taken"
        if self.missing_since is None:
            self.missing_since = time.monotonic()
        if time.monotonic() - self.missing_since > ACK_GRACE:
            update(self.root, bid, d["clientId"], uncertain=True)
            raise ValueError("unconfirmed_delivery")
        return "checking_receipt"

    def tick(self, connected):
        state = "listening" if connected else "receiver_offline"
        if self.awaiting:
            state = self.resolve()
        if self.answer:
            self.poll()
        # Keep at most one unreconciled Codex submission. Later batches remain
        # in the Windows queue, where a single long press can still cancel them.
        if connected and not self.awaiting:
            with locked(self.root):
                todo = pending(self.root, self.p)
            if todo:
                return self.send(todo[0]["id"])
        if self.answer and not self.awaiting:
            return "answering"
        return state


def verify_server(server):
    status = server.status()
    server.turns(1)
    if server.mode == "queue":
        server.queued()
    return dict(
        state="ready", mode=server.mode, transport=server.transport, localStatus=status
    )


def check_direct(thread, mode):
    with AppServer(thread, mode) as server:
        return verify_server(server)


def start_direct(thread, mode, host=None):
    args = [thread, mode] if host is None else [thread, mode, host]
    child = subprocess.Popen(
        [sys.executable, "-B", str(Path(__file__).resolve()), *args],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
    )
    with child.stdout as pipe:
        if not select.select([pipe], [], [], 75 if host is not None else 25)[0]:
            child.terminate()
            child.wait(timeout=5)
            raise ValueError("direct_start_timeout")
        line = pipe.readline(4097)
        require(line.endswith(b"\n") and len(line) <= 4096, "direct_start_failed")
        info = decode(line)
    require(not info.get("error"), info.get("error"))
    require(
        info["pid"] == child.pid and info["state"] == "listening", "direct_start_failed"
    )
    return info


def notify(data):
    print(json.dumps(data), flush=True)
    sys.stdout.close()


def serve(thread, mode, host=None):
    require(mode in WRITES, "invalid_delivery_mode")
    p = load_profile()
    require(p["threadId"] == thread, "target_changed")
    require(receiver.running(), "receiver_stopped")
    if host is None:
        connection = AppServer(thread, mode)
    else:
        from remote_client import RemoteClient

        require(mode == "steer", "invalid_delivery_mode")
        connection = RemoteClient(STATE, thread, host)
    worker = dict(
        pid=os.getpid(),
        startedAt=time.time(),
        mode=mode,
        transport=connection.transport,
    )
    if host is not None:
        worker["remoteHost"] = host
    health = STATE / "direct.json"
    previous = None

    def report(state, **fields):
        nonlocal previous
        if previous != (state, fields):
            put(
                health,
                dict(**worker, threadId=thread, at=time.time(), state=state, **fields),
            )
            previous = state, fields

    with connection as server:
        verify_server(server)
        lease = receiver.listen(STATE, p, worker=worker)
        token = lease["token"]

        def authorized():
            session = receiver.current_session(STATE)
            return bool(
                session
                and session["token"] == token
                and not session.get("stopRequested")
                and load_profile() == router.p
                and receiver.heartbeat(STATE, router.p, token)
            )

        router = Router(STATE, p, server, authorized)
        try:
            router.recover(lease["resume"])
            report("listening")
            notify(dict(state="listening", **worker))
            while receiver.heartbeat(STATE, p, token):
                require(server.proc is None or server.proc.poll() is None, "rpc_closed")
                session = receiver.current_session(STATE)
                if not session or session["token"] != token:
                    break
                if session.get("stopRequested"):
                    if not router.awaiting:
                        break
                    report(router.resolve(stopping=True))
                    time.sleep(0.25)
                    continue
                if host is not None:
                    server.drain()
                current = load_profile()
                require(
                    all(
                        current[k] == p[k]
                        for k in ("route", "threadId", "folder", "executable")
                    ),
                    "profile_changed",
                )
                router.p = current
                h = get(receiver.HEALTH)
                connected = (
                    h["state"] == "connected"
                    and abs(time.time() - h["at"]) < 35
                    and receiver.running()
                )
                try:
                    state = router.tick(connected)
                    report(state)
                except TransportError as exc:
                    report("windows_transport_error", error=receiver.error_code(exc))
                    time.sleep(1)
                time.sleep(0.55 if router.awaiting or router.answer else 0.25)
            report("paused")
        except Exception as exc:
            report("failed", error=receiver.error_code(exc))
            raise
        finally:
            receiver.stop_session(STATE, token)


if __name__ == "__main__":
    os.umask(0o077)
    try:
        require(len(sys.argv) in (3, 4), "invalid_arguments")
        serve(*sys.argv[1:])
    except Exception as exc:
        if not sys.stdout.closed:
            notify(dict(error=receiver.error_code(exc)))
        sys.exit(1)
