"""Exercise F9 over loopback HTTPS and WSS. No Desktop or real user accounts."""

import asyncio
import importlib.util
import json
import os
from pathlib import Path
import pty
import select
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

import direct
import inbox
import receiver
import remote_client as remote
from test_delivery import Link
from test_receiver import THREAD, TURN, batch, ident

OWNER = "fixture-local"
OTHER = ident(93)


class Fixture:
    def __init__(self, base, controller):
        from aiohttp import web
        from remote_test_fixture import tls_fixture, profile

        self.loop = asyncio.new_event_loop()
        self.web = web
        self.flags = set()
        self.log = []
        self.errors = []
        self.home = base / "owner"
        self.file = None
        from remote_test_service import ProofService

        self.service = ProofService()
        self.server = web.Application()
        self.service.mount(self.server)
        self.server.router.add_get("/control/clients/f9-test/environments", self.hosts)
        self.server.router.add_get("/control/client", self.stream)
        self.server.router.add_get("/mock/clients/f9-test/environments", self.hosts)
        self.server.router.add_post("/pair", self.pair)
        self.server.router.add_get("/stream", self.stream)
        self.runner = web.AppRunner(self.server, access_log=None)
        self.loop.run_until_complete(self.runner.setup())
        site = web.TCPSite(
            self.runner, "127.0.0.1", 0, ssl_context=tls_fixture(base, controller)
        )
        self.loop.run_until_complete(site.start())
        profile(controller, self.runner.addresses[0][1])
        self.thread = threading.Thread(target=self.loop.run_forever, daemon=True)
        self.thread.start()

    def close(self):
        asyncio.run_coroutine_threadsafe(self.runner.cleanup(), self.loop).result(
            timeout=5
        )
        self.loop.call_soon_threadsafe(self.loop.stop)
        self.thread.join(5)
        self.loop.close()
        if self.errors:
            raise AssertionError(self.errors)

    async def hosts(self, request):
        if request.path.startswith("/control/"):
            self.service.auth(request)
        self.log.append("hosts")
        assert request.transport.get_extra_info("peercert")
        if "auth" in self.flags:
            raise self.web.HTTPForbidden()
        if "redirect" in self.flags:
            raise self.web.HTTPFound("/pair")
        if "oversize" in self.flags:
            return self.web.Response(body=b"x" * 262145)
        if "cursor" not in request.query:
            return self.web.json_response(
                dict(items=[dict(env_id="other", online=True)], cursor="next/#")
            )
        assert request.query["cursor"] == "next/#"
        entry = dict(
            env_id=OWNER, display_name="Mac test", online="offline" not in self.flags
        )
        return self.web.json_response(
            dict(items=[] if "new" in self.flags else [entry])
        )

    async def pair(self, request):
        if self.service.access:
            self.service.auth(request)
        self.log.append("pair")
        assert await request.json() == dict(
            client_id="f9-test", manual_pairing_code="TEST-ONLY"
        )
        if "noChange" not in self.flags:
            self.flags.discard("new")
        return self.web.Response(status=204)

    def result(self, name, p):
        if name == "initialize":
            assert p["clientInfo"]["name"] == "windows_intent"
            return dict(
                platformOs="macos",
                codexHome="elsewhere" if "anotherMac" in self.flags else str(self.home),
            )
        if name == "remoteControl/status/read":
            return dict(
                status="connected",
                environmentId="other" if "wrongOwner" in self.flags else OWNER,
            )
        assert p["threadId"] == THREAD
        if name == "thread/read":
            return dict(
                thread=dict(
                    id=THREAD,
                    path="other" if "wrongPath" in self.flags else str(self.file),
                    status={
                        "type": "notLoaded" if "unloaded" in self.flags else "active"
                    },
                )
            )
        if name == "thread/turns/list":
            return {"data": [dict(id=TURN, status="inProgress")]}
        if name == "turn/steer":
            assert p["expectedTurnId"] == TURN
            assert len(p["input"]) == 1 and "F9" in p["input"][0]["text"]
            return dict(turnId="changed" if "turnChanged" in self.flags else TURN)
        raise AssertionError(name)

    async def stream(self, request):
        if "wsRedirect" in self.flags:
            self.log.append("redirect")
            raise self.web.HTTPFound("/mock/clients/f9-test/environments")
        socket = self.web.WebSocketResponse()
        await socket.prepare(request)
        self.log.append("open")
        seq = 0
        stream = None

        async def output(message):
            nonlocal seq
            seq += 1
            await socket.send_json(
                dict(
                    type="server_message",
                    seq_id=seq,
                    client_id="f9-test",
                    env_id="other" if "wrongHost" in self.flags else OWNER,
                    stream_id=stream,
                    message=message,
                )
            )

        try:
            if request.path.startswith(
                "/control/"
            ) and not await self.service.handshake(request, socket):
                return socket
            client_seq = 0
            async for frame in socket:
                v = frame.json()
                client_seq += 1
                stream = stream or v["stream_id"]
                assert v["client_id"] == "f9-test" and v["env_id"] == OWNER
                assert v["seq_id"] == client_seq and v["stream_id"] == stream
                if v["type"] == "client_closed":
                    break
                assert v["type"] == "client_message" and v["skip_history"] is False
                m = v["message"]
                name = m.get("method", "unsolicited_response")
                self.log.append(name)
                if name == "initialized":
                    continue
                if name == "turn/steer" and "disconnected" in self.flags:
                    break
                if name == "remoteControl/status/read" and "approval" in self.flags:
                    await output(
                        dict(id=123, method="item/commandExecution/requestApproval")
                    )
                reply = self.result(name, m["params"])
                await output(
                    dict(id=0 if "wrongId" in self.flags else m["id"], result=reply)
                )
                if name == "remoteControl/status/read" and "approval" in self.flags:
                    await output(dict(id=456, method="item/tool/requestUserInput"))
        except Exception as e:
            self.errors.append(type(e).__name__)
        finally:
            await socket.close()
        return socket


@unittest.skipUnless(
    all(
        importlib.util.find_spec(name)
        for name in ("aiohttp", "cryptography", "websockets")
    ),
    "install the remote integration test dependencies",
)
class RemoteTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()
        self.root = self.base / ".local/state/windowsagent/intent"
        inbox.prepare(self.root)
        self.home = self.base / "owner"
        self.controller = self.root / "remote-controller"
        from remote_test_fixture import LoopbackAccess

        self.loopback = mock.patch("remote_client.RelayAccess", LoopbackAccess)
        self.loopback.start()
        self.addCleanup(self.loopback.stop)
        self.peer = Fixture(self.base, self.controller)
        self.addCleanup(self.peer.close)
        config = inbox.get(self.controller / "profile.json")
        self.key = remote.host_key(config["origin"], "f9-test", OWNER)
        self.file = (
            self.home / "sessions" / f"rollout-2026-12-01T02-03-04-{THREAD}.jsonl"
        )
        self.file.parent.mkdir(parents=True)
        self.file.touch()
        self.p = dict(
            version=1,
            threadId=THREAD,
            route=ident(0),
            executable="Game.exe",
            folder="/C:/Synthetic/WindowsIntent",
            prompt="Advice only.",
        )
        inbox.put(self.root / "profile.json", self.p)
        env = mock.patch.dict(
            os.environ,
            HOME=str(self.base),
            CODEX_HOME=str(self.home),
        )
        env.start()
        self.addCleanup(env.stop)
        self.configure()

    def configure(self, *flags):
        self.peer.file = self.file
        self.peer.flags = set(flags)
        self.peer.log.clear()

    def events(self):
        return self.peer.log[:]

    def client(self, key=...):
        return remote.RemoteClient(self.root, THREAD, self.key if key is ... else key)

    def game(self, server):
        b = batch(1)
        b["frames"][0].update(
            pressedMs=int(time.time() * 1000), observedMs=int(time.time() * 1000)
        )
        link = Link(b)
        inbox.receive(self.root, self.p, link)
        router = direct.Router(self.root, self.p, server, lambda: True, lambda *_: link)
        return router, inbox.receipt(self.root, b["id"])

    def test_remote_steers_actual_batch_on_pinned_host(self):
        with self.client() as server:
            self.assertEqual(direct.verify_server(server)["transport"], "remote")
            router, path = self.game(server)
            self.assertEqual(router.tick(True), "answering")
            r = inbox.get(path)
            self.assertEqual((r["turnId"], r["direct"]["remoteHost"]), (TURN, self.key))
            self.assertEqual(self.events().count("turn/steer"), 1)
            self.assertEqual(
                receiver.last_delivery(self.root, self.p)["transport"], "remote"
            )
            for method in (
                "thread/resume",
                "thread/queue/add",
                "turn/interrupt",
                "remoteControl/enable",
                "remoteControl/pairing/start",
            ):
                with self.assertRaisesRegex(ValueError, "unsupported_codex_method"):
                    server.call(method)
        self.assertFalse(server.ready)
        self.assertIsNone(server.proc)

    def test_strict_control_protocol_and_local_owner(self):
        for flag, error in (
            ("wrongId", "rpc_response_mismatch"),
            ("redirect", "remote_hosts_unavailable"),
            ("oversize", "remote_hosts_too_large"),
            ("auth", "remote_authorization_required"),
            ("offline", "remote_host_offline"),
            ("wrongHost", "remote_host_mismatch"),
            ("wrongOwner", "remote_host_mismatch"),
            ("anotherMac", "remote_requires_same_mac"),
            ("wrongPath", "remote_local_thread_unverified"),
            ("unloaded", "shared_target_not_loaded"),
        ):
            with self.subTest(flag=flag):
                self.configure(flag)
                with self.assertRaisesRegex(ValueError, error), self.client() as server:
                    direct.verify_server(server)
                if flag not in ("unloaded", "wrongPath"):
                    self.assertNotIn("thread/read", self.events())
                self.assertNotIn("turn/steer", self.events())

    def test_thread_and_rollout_identifiers_cannot_be_interchanged(self):
        for suffix, valid in (
            (f"{THREAD}_{TURN}.jsonl", True),
            (f"{THREAD}_{TURN}.jsonl.zst", True),
            (f"{TURN}_{THREAD}.jsonl", False),
            (f"{THREAD}_bad.jsonl", False),
            (f"{THREAD}.jsonl.bak", False),
        ):
            with self.subTest(suffix=suffix):
                self.file = self.file.with_name("rollout-2026-12-01T02-03-04-" + suffix)
                self.file.touch()
                self.configure()
                with self.client() as server:
                    if valid:
                        self.assertEqual(server.status(), "active")
                    else:
                        with self.assertRaisesRegex(
                            ValueError, "remote_local_thread_unverified"
                        ):
                            server.status()

    def test_desktop_approvals_stay_with_desktop(self):
        self.configure("approval")
        with self.client() as server:
            server.drain()
            self.assertEqual(server.status(), "active")
            self.assertNotIn("unsolicited_response", self.events())

    def test_no_auto_select_or_ambient_controller(self):
        with (
            self.assertRaisesRegex(ValueError, "remote_host_not_found"),
            self.client(OTHER),
        ):
            self.fail()
        self.assertNotIn("open", self.events())
        with self.client(None) as server:
            with self.assertRaisesRegex(ValueError, "remote_host_unverified"):
                server.status()
        key = self.controller / "client-key.pem"
        key.chmod(0o644)
        with (
            self.assertRaisesRegex(ValueError, "private_remote_profile_required"),
            self.client(),
        ):
            self.fail()
        key.unlink()
        with (
            self.assertRaisesRegex(ValueError, "remote_controller_not_provisioned"),
            self.client(),
        ):
            self.fail()

    def test_http_ack_without_host_change_is_not_pairing_proof(self):
        self.configure("new", "noChange")
        self.assertEqual(self.pair_tty(b"TEST-ONLY")["state"], "check_hosts")
        self.assertEqual(self.events().count("pair"), 1)

    def test_lost_ack_is_not_retried_or_recovered_on_wrong_host(self):
        self.configure("disconnected")
        with self.client() as server:
            router, path = self.game(server)
            with self.assertRaisesRegex(ValueError, "remote_connection_lost"):
                router.tick(True)
        r = inbox.get(path)
        self.assertTrue(r["direct"]["attempted"])
        self.assertEqual(r["state"], "dispatching")
        self.assertEqual(self.events().count("turn/steer"), 1)
        for host in (None, OTHER):
            w = dict(
                transport="direct" if host is None else "remote", mode="steer", pid=42
            )
            if host:
                w["remoteHost"] = host
            with self.assertRaisesRegex(ValueError, "unresolved_delivery"):
                receiver.listen(self.root, self.p, worker=w)
        lease = receiver.listen(
            self.root,
            self.p,
            worker=dict(transport="remote", remoteHost=self.key, mode="steer", pid=42),
        )
        receiver.stop_session(self.root, lease["token"])

    def test_turn_change_no_fallback(self):
        self.configure("turnChanged")
        with self.client() as server:
            router, path = self.game(server)
            with self.assertRaisesRegex(ValueError, "steer_turn_changed"):
                router.tick(True)
        self.assertEqual(self.events()[-1], "turn/steer")
        self.assertEqual(inbox.get(path)["state"], "dispatching")

    def command(self, action, *args):
        return [
            sys.executable,
            "-B",
            str(Path(receiver.__file__).resolve().with_name("remote_test_fixture.py")),
            "receiver",
            action,
            "--thread",
            THREAD,
            *args,
        ]

    def invoke(self, action, *args, ok=True):
        r = subprocess.run(
            self.command(action, *args),
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            cwd=self.base,
            timeout=12,
        )
        self.assertEqual(r.returncode == 0, ok, r.stdout)
        return json.loads(r.stdout)

    def pair_tty(self, data):
        master, slave = pty.openpty()
        try:
            with subprocess.Popen(
                self.command("pair-remote"),
                stdin=slave,
                stdout=subprocess.PIPE,
                stderr=slave,
                cwd=self.base,
            ) as proc:
                try:
                    self.assertTrue(select.select([master], [], [], 5)[0])
                    prompt = os.read(master, 1024)
                    self.assertIn(b"hidden", prompt)
                    os.write(master, data + b"\n")
                    reply = proc.communicate(timeout=5)[0]
                    transcript = b""
                    while select.select([master], [], [], 0.03)[0]:
                        transcript += os.read(master, 1024)
                    self.assertNotIn(data, reply + transcript)
                    self.assertNotIn(OWNER.encode(), reply)
                    return json.loads(reply)
                finally:
                    if proc.poll() is None:
                        proc.kill()
        finally:
            os.close(slave)
            os.close(master)

    def test_hidden_pairing_is_separate_from_open_or_send(self):
        self.configure("new")
        self.assertEqual(
            self.invoke("pair-remote", ok=False)["error"], "local_terminal_required"
        )
        self.assertEqual(self.pair_tty(b"no$")["error"], "invalid_pairing_code")
        result = self.pair_tty(b"test-only")
        self.assertEqual(result["state"], "host_added")
        self.assertEqual([e["host"] for e in result["hosts"] if e["added"]], [self.key])
        self.assertEqual(self.events().count("pair"), 1)
        self.assertNotIn("open", self.events())
        self.assertFalse((self.root / "router.json").exists())

    def test_check_start_pause_and_exclusive_worker(self):
        import fcntl

        args = ("--host", self.key)
        self.assertEqual(self.invoke("remote-hosts")["state"], "listed")
        self.assertEqual(
            self.invoke("check-remote", *args),
            dict(state="ready", transport="remote", mode="steer", localStatus="active"),
        )
        self.assertFalse((self.root / "router.json").exists())
        self.assertEqual(
            self.invoke("remote", ok=False)["error"], "invalid_remote_host"
        )
        self.assertEqual(
            self.invoke("remote", *args, "--mode", "queue", ok=False)["error"],
            "invalid_mode",
        )
        inbox.put(self.root / "receiver.json", dict(at=time.time(), state="connected"))
        inbox.put(
            self.root / "inbox.json", dict(version=1, revision=ident(55), batches=[])
        )
        with (self.root / "receiver.lock").open("a") as receiver_lock:
            fcntl.flock(receiver_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            op = self.invoke("remote", *args)
            try:
                self.assertEqual(os.getpgid(op["pid"]), op["pid"])
                stats = self.invoke("status")
                self.assertEqual(stats["forwarder"]["remoteHost"], self.key)
                self.assertEqual(stats["transport"], "remote")
                self.assertTrue(stats["direct"]["active"])
                self.assertEqual(
                    self.invoke("direct", ok=False)["error"], "router_already_listening"
                )
                self.assertEqual(
                    self.invoke("remote", *args, ok=False)["error"],
                    "router_already_listening",
                )
            finally:
                self.invoke("pause")
        self.assertEqual(self.invoke("status")["router"], "idle")
        self.assertNotIn("turn/steer", self.events())

    def configure_grants(self):
        self.loopback.stop()
        self.peer.service.configure(self.controller, self.peer.runner.addresses[0][1])
        fixtures = self.peer.service.patched()
        fixtures.__enter__()
        self.addCleanup(fixtures.__exit__, None, None, None)

    def enroll(self):
        from remote_access import RelayAccess

        self.configure_grants()
        with mock.patch("remote_grant.sys.stderr") as terminal:
            terminal.isatty.return_value = True
            self.assertEqual(
                RelayAccess(self.root, enrolling=True).enroll(),
                dict(state="enrolled", protocol=3),
            )
        return self.peer.service

    def test_enroll_refresh_connect_and_sign_grants(self):
        service = self.enroll()
        initial = service.saved
        self.assertEqual(initial, service.refresh)
        self.assertEqual(
            service.steps, ["login", "enroll-start", "step-up", "enroll-finish"]
        )
        with self.client() as server:
            self.assertEqual(server.status(), "active")
        self.assertNotEqual(service.saved, initial)
        self.assertEqual(service.saved, service.refresh)
        self.assertEqual(
            service.steps[4:],
            ["renew", "refresh-start", "refresh-finish", "challenge", "verified"],
        )
        self.assertEqual(
            service.key.signed,
            ["remoteControlClientEnrollment"] * 2 + ["remoteControlClientConnection"],
        )
        state = (self.controller / "enrollment.json").read_text()
        for secret in (
            initial,
            service.stepup,
            service.access,
            service.session,
            service.saved,
        ):
            self.assertNotIn(secret, state)
        from remote_access import RelayAccess

        with self.assertRaisesRegex(ValueError, "remote_enrollment_exists"):
            RelayAccess(self.root, enrolling=True).enroll()

    def test_mismatched_challenges_never_reach_initialize(self):
        service = self.enroll()
        for stage, changes, expected in (
            ("refresh", dict(device_identity_hash="wrong"), "remote_device_mismatch"),
            (
                "refresh",
                dict(account_user_id="else"),
                "invalid_remote_enrollment_challenge",
            ),
            (
                "refresh",
                dict(challenge_expires_at=1),
                "invalid_remote_enrollment_challenge",
            ),
            ("session", dict(scopes=["extra"]), "invalid_remote_session"),
            (
                "connection",
                dict(tokenSha256Base64url="wrong"),
                "invalid_remote_connection_challenge",
            ),
            (
                "connection",
                dict(accountUserId="other"),
                "invalid_remote_connection_challenge",
            ),
            (
                "connection",
                dict(targetOrigin="https://other.invalid"),
                "invalid_remote_connection_challenge",
            ),
            ("connection", dict(nonce="short"), "invalid_remote_connection_challenge"),
            (
                "connection",
                dict(tokenExpiresAt=1),
                "invalid_remote_connection_challenge",
            ),
        ):
            service.changed = {stage: changes}
            with (
                self.subTest(stage=stage, fields=list(changes)),
                self.assertRaisesRegex(ValueError, expected),
                self.client(),
            ):
                self.fail()
        self.assertNotIn("remoteControlClientConnection", service.key.signed)
        self.assertNotIn("initialize", self.events())

    def test_changed_profile_stops_before_credential_access(self):
        service = self.enroll()
        inbox.put(
            self.controller / "profile.json", dict(service.config, appId="changed")
        )
        with (
            self.assertRaisesRegex(ValueError, "remote_profile_changed"),
            self.client(),
        ):
            self.fail()
        self.assertNotIn("renew", service.steps)
        self.assertNotIn("open", self.events())

    def test_lost_enrollment_ack_reconciles_same_key_without_resending(self):
        from remote_access import RelayAccess, local_status

        self.configure_grants()
        access = RelayAccess(self.root, enrolling=True)
        service = self.peer.service
        real = access._request

        def lose_response(*args, **kwargs):
            result = real(*args, **kwargs)
            if args[1].endswith("/enroll/finish"):
                raise ValueError("remote_request_unconfirmed")
            return result

        with (
            mock.patch.object(access, "_request", side_effect=lose_response),
            mock.patch("remote_grant.sys.stderr") as terminal,
        ):
            terminal.isatty.return_value = True
            with self.assertRaisesRegex(ValueError, "remote_request_unconfirmed"):
                access.enroll()
        self.assertEqual(local_status(self.root)["state"], "enrollment_unconfirmed")
        with self.assertRaisesRegex(ValueError, "remote_enrollment_unconfirmed"):
            RelayAccess(self.root)
        with self.assertRaisesRegex(ValueError, "remote_enrollment_exists"):
            RelayAccess(self.root, enrolling=True).enroll()
        service.changed = {"refresh": dict(device_identity_hash="different")}
        with self.assertRaisesRegex(ValueError, "remote_device_mismatch"):
            RelayAccess(self.root, enrolling=True).verify_pending()
        self.assertEqual(local_status(self.root)["state"], "enrollment_unconfirmed")
        service.changed = {}
        self.assertEqual(
            RelayAccess(self.root, enrolling=True).verify_pending()["state"], "enrolled"
        )
        self.assertEqual(local_status(self.root)["state"], "enrolled")
        self.assertEqual(service.steps.count("login"), 1)
        self.assertEqual(service.steps.count("enroll-finish"), 1)
        self.assertNotIn("challenge", service.steps)
        self.assertNotIn("open", self.events())
        self.assertNotIn("pair", self.events())

    def test_inspection_records_only_previous_host_count(self):
        from remote_access import local_status

        self.enroll()
        self.assertNotIn("lastListing", local_status(self.root))
        with (
            self.client(None) as server,
            mock.patch("remote_client.sys.stderr.isatty", return_value=False),
        ):
            self.assertEqual(server.inspect()["state"], "listed")
        self.assertEqual(local_status(self.root)["lastListing"]["count"], 2)
        saved = (self.controller / "listing.json").read_text()
        self.assertNotIn(OWNER, saved)
        self.assertNotIn(self.key, saved)
        with self.client() as server:
            with self.assertRaisesRegex(ValueError, "remote_local_thread_unverified"):
                server.call("turn/start")
        self.assertNotIn("turn/start", self.events())

    def test_v3_pair_then_steer_with_a_fresh_device_proof(self):
        service = self.enroll()
        self.configure("new")
        with (
            self.client(None) as server,
            mock.patch(
                "remote_client.read_pairing_code", return_value="TESTONLY"
            ) as prompt,
            mock.patch("remote_client.sys.stderr.isatty", return_value=False),
        ):
            result = server.inspect(pair=True)
        prompt.assert_called_once_with(service.authority)
        self.assertEqual(result["state"], "host_added")
        self.assertEqual([h["host"] for h in result["hosts"] if h["added"]], [self.key])
        self.assertNotIn("open", self.events())
        with self.client() as server:
            self.assertEqual(direct.verify_server(server)["localStatus"], "active")
            router, path = self.game(server)
            self.assertEqual(router.tick(True), "answering")
            self.assertEqual(inbox.get(path)["turnId"], TURN)
        self.assertEqual(service.steps.count("verified"), 1)
        self.assertEqual(self.events().count("pair"), 1)
        self.assertEqual(self.events().count("turn/steer"), 1)
        self.assertNotIn("thread/resume", self.events())

    def test_expired_enrollment_never_requests_second_grant(self):
        from remote_access import RelayAccess

        self.configure_grants()
        self.peer.service.changed = {"enroll": dict(challenge_expires_at=1)}
        with mock.patch("remote_grant.sys.stderr") as terminal:
            terminal.isatty.return_value = True
            with self.assertRaisesRegex(
                ValueError, "invalid_remote_enrollment_challenge"
            ):
                RelayAccess(self.root, enrolling=True).enroll()
        self.assertEqual(self.peer.service.steps, ["login", "enroll-start"])
        self.assertIsNone(self.peer.service.saved)
        self.assertFalse((self.controller / "enrollment.json").exists())

    def test_wss_redirect_never_forwards_authorization(self):
        self.enroll()
        self.configure("wsRedirect")
        with (
            self.assertRaisesRegex(ValueError, "remote_relay_unavailable"),
            self.client(),
        ):
            self.fail()
        self.assertEqual(self.events(), ["hosts", "hosts", "redirect"])
        self.assertNotIn("initialize", self.events())

    def test_nonblocking_drain_preserves_receive_and_closes_transport(self):
        self.enroll()
        with self.client() as server:
            sock = server.ws
            for _ in range(5):
                server.drain()
                self.assertEqual(server.status(), "active")
            server.drain()
            self.assertIsNotNone(sock.pending)
        self.assertTrue(sock.loop.is_closed())
        self.assertTrue(sock.pending.done())
        self.assertTrue(sock.ws.transport.is_closing())
