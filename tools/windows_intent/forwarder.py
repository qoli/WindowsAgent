"""Per-play-session Mac process. Desktop retains its own messaging tools.

Only a private local socket carries the bounded F9 operations. This process
never opens a Codex session, sends keyboard input, or retries a delivery.
"""

import json
import os
from pathlib import Path
import secrets
import select
import socket
import subprocess
import sys
import time
from types import SimpleNamespace

from inbox import ID, UUID, STATE, decode, load_profile, require

COMMANDS = {"wait", "claim", "ack", "answer", "pulse", "close"}
REQUEST_LIMIT = 40 << 10
RESPONSE_LIMIT = 256 << 10


def endpoint(root, instance):
    require(isinstance(instance, str) and ID.fullmatch(instance), "invalid_worker")
    require(
        not root.is_symlink()
        and root.stat().st_uid == os.getuid()
        and not root.stat().st_mode & 0o077,
        "private_state_required",
    )
    name = str(root / ("f9-" + instance[:16] + ".sock"))
    require(len(os.fsencode(name)) < 104, "worker_path_too_long")
    return name


def read_packet(stream, limit):
    data = stream.readline(limit + 1)
    require(len(data) <= limit and data.endswith(b"\n"), "incomplete_worker_packet")
    obj = decode(data)
    require(type(obj) is dict, "invalid_worker_packet")
    return obj


def packet(obj, limit):
    data = json.dumps(obj, ensure_ascii=False, allow_nan=False).encode() + b"\n"
    require(len(data) <= limit, "oversized_worker_packet")
    return data


def request(root, args, reply):
    owner = os.environ.get("CODEX_THREAD_ID", "")
    require(UUID.fullmatch(owner) and owner != args.thread, "desktop_owner_required")
    require(
        isinstance(args.thread, str) and UUID.fullmatch(args.thread), "invalid_target"
    )
    if args.command == "listen":
        require(not args.session, "unexpected_session")
        proc = subprocess.Popen(
            [sys.executable, "-B", str(Path(__file__).resolve()), "serve", args.thread],
            start_new_session=True,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            close_fds=True,
        )
        with proc.stdout as pipe:
            require(select.select([pipe], [], [], 12)[0], "worker_start_timeout")
            return read_packet(pipe, RESPONSE_LIMIT)
    require(args.command in COMMANDS, "invalid_worker_command")
    name = endpoint(root, args.session)
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
        client.settimeout(300)
        try:
            client.connect(name)
        except (FileNotFoundError, ConnectionRefusedError):
            if args.command == "close":
                return {"state": "closed"}
            if args.command in ("wait", "pulse"):
                return {"state": "paused"}
            raise ValueError("forwarder_stopped") from None
        body = dict(
            command=args.command,
            owner=owner,
            thread=args.thread,
            instance=args.session,
            seconds=args.seconds,
            id=args.id,
            turn=args.turn,
            steering=args.steering,
            reply=reply,
        )
        client.sendall(packet(body, REQUEST_LIMIT))
        with client.makefile("rb") as pipe:
            return read_packet(pipe, RESPONSE_LIMIT)


def execute(body, worker, thread, token):
    from receiver import dispatch

    require(
        body.get("owner") == worker["ownerThreadId"]
        and body.get("thread") == thread
        and body.get("instance") == worker["id"],
        "wrong_worker",
    )
    command = body.get("command")
    require(command in COMMANDS, "invalid_worker_command")
    require(
        type(body.get("seconds")) is int and type(body.get("steering")) is bool,
        "invalid_worker_request",
    )
    if command in ("claim", "ack", "answer", "pulse"):
        require(
            isinstance(body.get("id"), str) and ID.fullmatch(body["id"]),
            "invalid_batch",
        )
    if command in ("answer", "ack"):
        require(
            isinstance(body.get("turn"), str) and UUID.fullmatch(body["turn"]),
            "invalid_turn",
        )
    reply = body.get("reply")
    require(
        (type(reply) is dict) if command == "answer" else reply is None, "invalid_reply"
    )
    args = SimpleNamespace(
        command=command,
        thread=thread,
        session=token,
        id=body.get("id"),
        turn=body.get("turn"),
        seconds=body["seconds"],
        steering=body["steering"],
    )
    return dispatch(args, reply)


def serve(thread):
    import receiver

    owner = os.environ.get("CODEX_THREAD_ID", "")
    require(UUID.fullmatch(owner) and owner != thread, "desktop_owner_required")
    p = load_profile()
    require(thread == p["threadId"], "target_changed")
    require(receiver.running(), "receiver_stopped")
    worker = dict(
        id=secrets.token_hex(16),
        pid=os.getpid(),
        ownerThreadId=owner,
        startedAt=time.time(),
    )
    name = endpoint(STATE, worker["id"])
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as server:
        server.bind(name)
        lease = None
        try:
            server.listen(2)
            server.settimeout(1)
            lease = receiver.listen(STATE, p, worker=worker)
            # The request handle is public to this local owner. Keep the actual
            # lease token in the private Mac process and the 0600 lease file.
            startup = {**lease, "token": worker["id"], "worker": worker}
            sys.stdout.buffer.write(packet(startup, RESPONSE_LIMIT))
            sys.stdout.buffer.flush()
            sys.stdout.close()
            while True:
                session = receiver.current_session(STATE)
                if not session or session["token"] != lease["token"]:
                    break
                try:
                    conn, _ = server.accept()
                except TimeoutError:
                    continue
                with conn:
                    conn.settimeout(5)
                    try:
                        with conn.makefile("rb") as pipe:
                            body = read_packet(pipe, REQUEST_LIMIT)
                        result = execute(body, worker, thread, lease["token"])
                    except Exception as exc:
                        result = {"error": receiver.error_code(exc)}
                    try:
                        conn.sendall(packet(result, RESPONSE_LIMIT))
                    except OSError:
                        # Never replay a claim after the Desktop caller leaves.
                        break
        finally:
            Path(name).unlink(missing_ok=True)
            if lease:
                receiver.stop_session(STATE, lease["token"])


if __name__ == "__main__":
    import receiver

    os.umask(0o077)
    try:
        require(len(sys.argv) == 3 and sys.argv[1] == "serve", "invalid_mode")
        serve(sys.argv[2])
    except Exception as exc:
        if not sys.stdout.closed:
            print(json.dumps({"error": receiver.error_code(exc)}), flush=True)
        sys.exit(1)
