"""Mac session receiver and narrow CLI for an authorized Desktop router."""

import argparse
import fcntl
import json
import os
import secrets
import subprocess
import sys
import time
from pathlib import Path

from inbox import (
    STATE,
    ID,
    UUID,
    acknowledge,
    claim,
    decode,
    for_batch,
    get,
    load_profile,
    pending,
    prepare,
    put,
    receive,
    receipt,
    validate,
    require,
    locked,
)
from transport import SFTP, TransportError
from osd import deliver, queued
from delivery import queue_snapshot, reconcile, reconnect_answer

HEALTH = STATE / "receiver.json"
STOP = STATE / "stop"


def report(**data):
    put(HEALTH, dict(pid=os.getpid(), at=time.time(), **data))


def error_code(e):
    if (
        isinstance(e, (TransportError, ValueError))
        and str(e).replace("_", "").isalnum()
        and len(str(e)) <= 48
    ):
        return str(e)
    return type(e).__name__


def watch():
    with (STATE / "receiver.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        STOP.unlink(missing_ok=True)
        delay = 1
        report(state="starting")
        try:
            while not STOP.exists():
                try:
                    p = load_profile()
                    with SFTP(p["folder"], STATE) as channel:
                        revision = None
                        queue = None
                        last = None
                        while not STOP.exists() and p == load_profile():
                            status = decode(channel.get("status.json", 4096))
                            require(
                                status["version"] == 1
                                and ID.fullmatch(status["last"]["revision"]),
                                "bad_status",
                            )
                            stamp = status["updatedMs"]
                            require(
                                type(stamp) is int
                                and abs(stamp / 1000 - time.time()) < 35
                                and status["registration"] != "stopped",
                                "windows_offline",
                            )
                            changed = revision != status["last"]["revision"]
                            if (
                                changed
                                or queue is None
                                or queue["revision"] != status["queue"]["revision"]
                            ):
                                queue = queue_snapshot(channel, status)
                                if queue is None:
                                    time.sleep(0.15)
                                    continue
                                revision = receive(STATE, p, channel, queue)
                                if revision is None:
                                    time.sleep(0.15)
                                    continue
                                reconcile(STATE, p, channel, queue)
                                if changed and not current_session(STATE):
                                    queued(STATE, p, channel, active=False)
                            elif any(
                                state in ("answering", "dispatching")
                                for state in queue["states"].values()
                            ):
                                reconcile(STATE, p, channel, queue)
                            if status != last:
                                report(
                                    state="connected", windows=status, revision=revision
                                )
                                last = status
                            delay = 1
                            time.sleep(0.28 if status["registration"] == "armed" else 1)
                except (
                    OSError,
                    TransportError,
                    KeyError,
                    ValueError,
                    TypeError,
                    RecursionError,
                ) as exc:
                    report(state="offline", error=error_code(exc))
                    for _ in range(delay * 4):
                        if STOP.exists():
                            break
                        time.sleep(0.25)
                    delay = min(delay * 2, 15)
        finally:
            report(state="stopped")


def running():
    with (STATE / "receiver.lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return True
    return False


def start():
    if running():
        return {"state": "already_running"}
    child = subprocess.Popen(
        [sys.executable, "-B", str(Path(__file__).resolve()), "watch"],
        start_new_session=True,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    for _ in range(100):
        if child.poll() is not None:
            raise RuntimeError("receiver_exited")
        if HEALTH.exists():
            h = get(HEALTH)
            if h["pid"] == child.pid and h["state"] != "starting":
                return h
        time.sleep(0.1)
    return {"state": "starting", "pid": child.pid}


def uncertain(root, thread):
    ids = []
    for path in (root / "receipts").glob("*.json"):
        r = get(path)
        if r["state"] == "dispatching" and r["threadId"] == thread:
            ids.append(path.stem)
    return ids


def current_session(root):
    path = root / "router.json"
    if not path.exists():
        return None
    session = get(path)
    return session if 0 <= time.time() - session["at"] < 40 else None


def listen(root, p):
    require(os.environ.get("CODEX_THREAD_ID") != p["threadId"], "self_routing")
    with locked(root):
        require(not current_session(root), "router_already_listening")
        resume = reconnect_answer(root, p)
        token = secrets.token_hex(16)
        put(
            root / "router.json",
            dict(token=token, threadId=p["threadId"], route=p["route"], at=time.time()),
        )
        return {"state": "listening", "token": token, "resume": resume}


def stop_session(root, token=None):
    with locked(root):
        session = current_session(root)
        if token is None or (session and token == session["token"]):
            (root / "router.json").unlink(missing_ok=True)


def heartbeat(root, p, token):
    with locked(root):
        session = current_session(root)
        if not session or session["token"] != token:
            return False
        require(
            session["threadId"] == p["threadId"] and session["route"] == p["route"],
            "profile_changed",
        )
        if time.time() - session["at"] >= 6:
            put(root / "router.json", {**session, "at": time.time()})
        return True


def last_delivery(root, p):
    # Windows last can refer to an earlier binding, even after a hot switch.
    # Present only the most recent batch belonging to this exact Mac route.
    if not (root / "inbox.json").exists():
        return None
    batches = validate(get(root / "inbox.json"))["batches"]
    for b in reversed(batches):
        if for_batch(b, p) is None:
            continue
        info = {"id": b["id"], "frames": len(b["frames"]), "capture": b["state"]}
        path = receipt(root, b["id"])
        if path.exists():
            r = get(path)
            require(r["threadId"] == p["threadId"], "receipt_target_mismatch")
            info["delivery"] = r["state"]
            if r["state"] == "sent":
                info["turnId"] = r["turnId"]
                for field in (
                    "steeringRequested",
                    "progress",
                    "streamed",
                    "osd",
                    "watch",
                ):
                    if field in r:
                        info[field] = r[field]
        else:
            info["delivery"] = "queued" if b["state"] == "ready" else "not_sent"
        return info
    return None


def status(p):
    h = get(HEALTH) if HEALTH.exists() else {}
    alive = running()
    if h.get("state") == "connected" and (
        not alive or abs(time.time() - h["at"]) >= 35
    ):
        h["state"] = "stale"
    with locked(STATE):
        todo = pending(STATE, p)
        active = current_session(STATE)
        listening = (
            active
            and active["threadId"] == p["threadId"]
            and active["route"] == p["route"]
        )
        return dict(
            receiver=h,
            running=alive,
            router="listening" if listening else "idle",
            threadId=p["threadId"],
            executable=p["executable"],
            executables=[b["executable"] for b in (p, *p.get("additional", []))],
            lastDelivery=last_delivery(STATE, p),
            waitingBatches=len(todo),
            waitingFrames=sum(len(b["frames"]) for b in todo),
            pending=[
                {
                    "id": b["id"],
                    "executable": b["rule"]["id"],
                    "frames": len(b["frames"]),
                    "pressedMs": b["frames"][0]["pressedMs"],
                }
                for b in todo
            ],
            uncertain=uncertain(STATE, p["threadId"]),
        )


def wait(p, seconds, token):
    deadline = time.monotonic() + seconds
    last = None
    while True:
        if not heartbeat(STATE, p, token):
            return {"state": "paused"}
        # A prompt refresh or a second executable on the same route is
        # safe during a long poll. Switching thread or owner ends this lease.
        current = load_profile()
        if current != p:
            require(
                all(
                    current[key] == p[key]
                    for key in ("route", "threadId", "folder", "executable")
                ),
                "profile_changed",
            )
            p = current
            last = None
        require(running(), "receiver_stopped")
        health = get(HEALTH)
        if health["state"] == "connected" and time.time() - health["at"] < 35:
            version = (health["revision"], health["at"])
            if version != last:
                with locked(STATE):
                    require(not uncertain(STATE, p["threadId"]), "unconfirmed_delivery")
                    todo = pending(STATE, p)
                if todo:
                    return {
                        "state": "pending",
                        "id": todo[0]["id"],
                        "latest": todo[-1]["id"],
                        "threadId": p["threadId"],
                    }
                last = version
        if time.monotonic() >= deadline:
            return {"state": "idle", "receiver": health["state"]}
        time.sleep(0.20)


def main():
    os.umask(0o077)
    ap = argparse.ArgumentParser()
    ap.add_argument(
        "command",
        choices=[
            "status",
            "start",
            "stop",
            "watch",
            "pause",
            "listen",
            "close",
            "wait",
            "claim",
            "ack",
            "answer",
            "pulse",
            "queued",
        ],
    )
    ap.add_argument("--seconds", type=int, default=120)
    ap.add_argument("--id")
    ap.add_argument("--thread")
    ap.add_argument("--turn")
    ap.add_argument("--steering", action="store_true")
    ap.add_argument("--session")
    a = ap.parse_args()
    prepare(STATE)
    if a.command == "stop":
        stop_session(STATE)
        STOP.touch()
        for _ in range(160):
            if not running():
                return {"state": "stopped"}
            time.sleep(0.1)
        raise RuntimeError("receiver_stop_timeout")
    if a.command == "pause":
        stop_session(STATE)
        return {"state": "paused"}
    if a.command == "close":
        require(a.session and ID.fullmatch(a.session), "invalid_session")
        stop_session(STATE, a.session)
        return {"state": "closed"}
    if a.command == "ack":
        acknowledge(STATE, a.id, a.thread, a.turn)
        return {"state": "sent", "id": a.id}
    p = load_profile()
    if a.command == "start":
        return start()
    if a.command == "watch":
        return watch()
    if a.command == "status":
        return status(p)
    require(a.thread == p["threadId"] and UUID.fullmatch(a.thread), "target_changed")
    if a.command == "listen":
        require(running(), "receiver_stopped")
        return listen(STATE, p)
    if a.command == "wait":
        require(0 <= a.seconds <= 260, "invalid_duration")
        return wait(p, a.seconds, a.session)
    if a.command == "pulse":
        if not heartbeat(STATE, p, a.session):
            return {"state": "paused"}
        r = get(receipt(STATE, a.id))
        require(
            r["threadId"] == p["threadId"] and r["state"] == "sent", "invalid_pulse"
        )
        return {"state": "listening", "watchUntilMs": r.get("watch", {}).get("untilMs")}
    require(heartbeat(STATE, p, a.session) and ID.fullmatch(a.id), "invalid_claim")
    if a.command == "queued":
        with SFTP(p["folder"], STATE) as channel:
            return queued(STATE, p, channel, active=True, bid=a.id)
    if a.command == "answer":
        # Read the final over a no-echo pipe/TTY. It is never a shell argument.
        raw = sys.stdin.buffer.readline(32769)
        require(raw.endswith(b"\n") and len(raw) <= 32768, "invalid_reply_size")
        reply = decode(raw)
        require(type(reply) is dict, "invalid_reply")
        return deliver(
            STATE,
            p,
            a.id,
            a.turn,
            reply,
            lambda: load_profile() == p and heartbeat(STATE, p, a.session),
        )
    try:
        with SFTP(p["folder"], STATE) as channel:
            return claim(STATE, p, a.id, channel.transition, a.steering)
    except TransportError:
        # A competing cancellation can win the rename. The next fresh
        # projection will show it. Never send based on an old snapshot.
        return {"state": "changed"}
    except ValueError as exc:
        if str(exc) == "not_next_or_already_claimed":
            return {"state": "changed"}
        raise


if __name__ == "__main__":
    try:
        print(json.dumps(main(), ensure_ascii=False), flush=True)
    except Exception as exc:
        print(json.dumps({"error": error_code(exc)}), flush=True)
        sys.exit(1)
