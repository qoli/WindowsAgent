"""Private, synthetic macOS forwarding process. Never contact a PC or Desktop."""

import fcntl
import json
import os
import pty
import select
import termios
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

from forwarder import endpoint, execute, packet
from inbox import prepare, put, receipt
from test_receiver import THREAD, TURN, ident

CLI = Path(__file__).with_name("receiver.py").resolve()
OTHER = "00000000-0000-0000-0000-000000000003"


class WorkerTest(unittest.TestCase):
    def setUp(self):
        # Use a short private home to stay below macOS's sun_path limit.
        d = tempfile.TemporaryDirectory(dir="/tmp")
        self.addCleanup(d.cleanup)
        self.home = Path(d.name)
        self.root = self.home / ".local/state/windowsagent/intent"
        prepare(self.root)
        put(
            self.root / "profile.json",
            dict(
                version=1,
                route=ident(91),
                executable="Game.exe",
                threadId=THREAD,
                prompt="Synthetic",
                folder="/C:/Private/WindowsIntent",
            ),
        )
        put(
            self.root / "receiver.json",
            dict(state="connected", at=time.time(), revision=ident(3)),
        )
        lock = (self.root / "receiver.lock").open("a")
        self.addCleanup(lock.close)
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        self.addCleanup(self.stop)

    def call(self, command, *args, owner=TURN, thread=THREAD, worker=True):
        argv = [sys.executable, "-B", str(CLI), command, *args]
        if worker:
            argv.extend(["--worker", "--thread", thread])
        result = subprocess.run(
            argv,
            env={**os.environ, "HOME": str(self.home), "CODEX_THREAD_ID": owner},
            capture_output=True,
            timeout=12,
            check=False,
        )
        return json.loads(result.stdout)

    def stop(self):
        self.call("pause", worker=False)
        deadline = time.monotonic() + 3
        while list(self.root.glob("f9-*.sock")) and time.monotonic() < deadline:
            time.sleep(0.05)
        self.assertFalse(list(self.root.glob("f9-*.sock")))

    def test_detached_lifetime_owner_and_pause(self):
        opened = self.call("listen")
        self.assertEqual(opened.get("state"), "listening", opened)
        handle = opened["token"]
        self.assertEqual(opened["worker"]["ownerThreadId"], TURN)
        self.assertEqual(os.getpgid(opened["worker"]["pid"]), opened["worker"]["pid"])
        name = Path(endpoint(self.root, handle))
        self.assertTrue(name.is_socket())
        self.assertFalse(name.stat().st_mode & 0o077)
        self.assertEqual(
            self.call("status", worker=False)["forwarder"]["pid"],
            opened["worker"]["pid"],
        )
        self.assertEqual(self.call("listen")["error"], "router_already_listening")
        args = ["--session", handle, "--seconds", "0"]
        self.assertEqual(self.call("wait", *args, owner=OTHER)["error"], "wrong_worker")
        self.assertEqual(
            self.call("wait", *args, thread=OTHER)["error"], "wrong_worker"
        )
        self.assertEqual(self.call("wait", *args)["state"], "idle")
        self.stop()
        self.assertEqual(self.call("wait", *args)["state"], "paused")
        self.assertEqual(self.call("close", "--session", handle)["state"], "closed")

    def test_reply_uses_one_approved_command_and_no_terminal_echo(self):
        handle = self.call("listen")["token"]
        bid = ident(70)
        put(self.root / "inbox.json", dict(version=1, revision=ident(71), batches=[]))
        put(receipt(self.root, bid), dict(state="sent", threadId=THREAD, turnId=OTHER))
        master, slave = pty.openpty()
        self.addCleanup(os.close, master)
        self.addCleanup(os.close, slave)
        args = [
            sys.executable,
            "-B",
            str(CLI),
            "answer",
            "--worker",
            "--handshake",
            "--thread",
            THREAD,
            "--turn",
            OTHER,
            "--id",
            bid,
            "--session",
            handle,
        ]
        with subprocess.Popen(
            args,
            stdin=slave,
            stdout=slave,
            stderr=subprocess.PIPE,
            env={**os.environ, "HOME": str(self.home), "CODEX_THREAD_ID": TURN},
        ) as cmd:
            try:
                self.assertTrue(select.select([master], [], [], 4)[0])
                self.assertEqual(os.read(master, 256), b"F9_READY\n")
                self.assertFalse(termios.tcgetattr(slave)[3] & termios.ECHO)
                body = packet(dict(stage="final", text="示例" * 1300), 32768)
                self.assertEqual(os.write(master, body), len(body))
                self.assertEqual(cmd.wait(timeout=5), 0)
                # A superseded test batch is terminal and never contacts a PC.
                self.assertEqual(
                    json.loads(os.read(master, 8192)), {"phase": "superseded"}
                )
            finally:
                if cmd.poll() is None:
                    cmd.terminate()

    def test_self_routing_and_wrong_destination(self):
        self.assertEqual(
            self.call("listen", owner=THREAD)["error"], "desktop_owner_required"
        )
        self.assertEqual(self.call("listen", thread=OTHER)["error"], "target_changed")
        self.assertFalse((self.root / "router.json").exists())

    def test_public_handle_cannot_change_operation_or_destination(self):
        worker = dict(ownerThreadId=TURN, id=ident(14))
        req = dict(
            command="claim",
            owner=TURN,
            thread=THREAD,
            instance=ident(14),
            id=ident(12),
            turn=None,
            seconds=0,
            reply=None,
            steering=True,
        )
        with mock.patch("receiver.dispatch") as fn:
            execute(req, worker, THREAD, "private")
            action, _ = fn.call_args.args
            self.assertEqual(
                (action.command, action.thread, action.session, action.steering),
                ("claim", THREAD, "private", True),
            )
            for change in (
                dict(command="watch"),
                dict(thread=OTHER),
                dict(id="other"),
                dict(instance=ident(22)),
                dict(reply={}),
                dict(steering=1),
            ):
                with self.assertRaises(ValueError):
                    execute({**req, **change}, worker, THREAD, "private")
            fn.assert_called_once()
        with self.assertRaises(ValueError):
            packet({"message": "long"}, 5)
