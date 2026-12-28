"""End-to-end loopback checks for setup-remote, pending login reuse and callbacks."""

import http.client
import json
from pathlib import Path
import stat
import tempfile
import threading
import time
import unittest
from urllib.parse import parse_qs, urlencode, urlsplit
from unittest import mock

import inbox
import receiver
import remote_access
from remote_access import RelayAccess, local_status, prepare_profile
from remote_grant import interactive_grant
from test_remote_client import Fixture


class RemoteSetupTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()
        self.root = self.base / ".local/state/windowsagent/intent"
        inbox.prepare(self.root)
        self.home = self.base / "owner"
        self.controller = self.root / "remote-controller"
        self.peer = Fixture(self.base, self.controller)
        self.addCleanup(self.peer.close)
        self.service = self.peer.service
        self.service.configure(self.controller, self.peer.runner.addresses[0][1])

    def enter_service_patches(self):
        ctx = self.service.patched()
        ctx.__enter__()
        self.addCleanup(ctx.__exit__, None, None, None)

    def run_receiver(self, argv):
        old = list(receiver.sys.argv)
        try:
            receiver.sys.argv = ["receiver.py", *argv]
            with mock.patch("receiver.STATE", self.root):
                return receiver.main()
        finally:
            receiver.sys.argv = old

    def test_setup_remote_cli_writes_profile_and_reuses_login(self):
        self.enter_service_patches()
        draft = dict(self.service.config)
        draft.pop("accountUserId")
        draft.pop("workspaceId")
        draft["accountUserId"] = "pending"
        draft["workspaceId"] = "pending"
        with mock.patch("remote_access.codex_public_profile", return_value=draft):
            out = self.run_receiver(["setup-remote"])
        self.assertEqual(out["state"], "enrollment_required")
        self.assertEqual(out["next"], "enroll-remote")
        self.assertEqual(self.service.steps, ["login"])
        cfg = inbox.get(self.controller / "profile.json")
        self.assertEqual(cfg["accountUserId"], "subject")
        self.assertEqual(cfg["workspaceId"], "test")
        self.assertEqual(
            stat.S_IMODE((self.controller / "profile.json").stat().st_mode), 0o600
        )
        self.assertEqual(stat.S_IMODE(self.controller.stat().st_mode), 0o700)
        self.assertTrue(self.service.pending_saved)
        self.assertFalse((self.controller / "enrollment.json").exists())
        self.assertNotIn("Bearer", json.dumps(out))

        # Fixture F9 profile differs from THREAD here; call RelayAccess for clarity.
        self.assertEqual(
            RelayAccess(self.root, enrolling=True).enroll(),
            dict(state="enrolled", protocol=3),
        )
        self.assertEqual(self.service.steps.count("login"), 1)
        self.assertIn("renew", self.service.steps)
        self.assertEqual(
            self.service.steps,
            ["login", "renew", "enroll-start", "step-up", "enroll-finish"],
        )
        self.assertIsNone(self.service.pending_saved)
        self.assertEqual(local_status(self.root)["state"], "enrolled")

    def test_keychain_preflight_stops_before_any_browser_page(self):
        self.enter_service_patches()
        with mock.patch.object(
            remote_access.Credentials,
            "check",
            side_effect=ValueError("remote_keychain_unavailable"),
        ):
            with self.assertRaisesRegex(ValueError, "remote_keychain_unavailable"):
                prepare_profile(self.root, cfg=dict(self.service.config))
            with self.assertRaisesRegex(ValueError, "remote_keychain_unavailable"):
                RelayAccess(self.root, enrolling=True).enroll()
        self.assertEqual(self.service.steps, [])
        self.assertEqual(self.service.browser_threads, [])
        self.assertIsNone(self.service.pending_saved)
        self.assertIsNone(self.service.saved)

    def test_stepup_cancel_keeps_login_and_retry_opens_only_stepup(self):
        self.enter_service_patches()
        real_visit = self.service.visit

        def cancel_stepup(url, new=2):
            params = parse_qs(urlsplit(url).query, keep_blank_values=True)
            if params.get("scope") != ["codex.remote_control.enroll"]:
                return real_visit(url, new)
            target = urlsplit(params["redirect_uri"][0])
            query = urlencode(
                dict(
                    error="access_denied",
                    state=params["state"][0],
                    iss=self.service.authority,
                )
            )

            def deliver():
                conn = http.client.HTTPConnection(
                    target.hostname, target.port, timeout=5
                )
                conn.request("GET", "/auth/callback?" + query)
                reply = conn.getresponse()
                body = reply.read().decode()
                try:
                    self.assertEqual(reply.status, 400)
                    self.assertIn("Callback rejected", body)
                    self.assertNotIn("Return to the WindowsAgent terminal", body)
                except Exception as exc:
                    self.service.errors.append(repr(exc))
                finally:
                    conn.close()

            t = threading.Thread(target=deliver, daemon=True)
            self.service.browser_threads.append(t)
            t.start()
            return True

        with mock.patch("webbrowser.open", side_effect=cancel_stepup):
            with self.assertRaisesRegex(ValueError, "remote_authorization_required"):
                RelayAccess(self.root, enrolling=True).enroll()
        self.assertEqual(self.service.steps, ["login", "enroll-start"])
        self.assertEqual(local_status(self.root)["state"], "enrollment_required")
        self.assertIsNone(self.service.saved)
        self.assertTrue(self.service.pending_saved)

        # Retry: ordinary login is renewed from Keychain; only step-up opens.
        self.assertEqual(
            RelayAccess(self.root, enrolling=True).enroll(),
            dict(state="enrolled", protocol=3),
        )
        self.assertEqual(self.service.steps.count("login"), 1)
        self.assertEqual(
            self.service.steps,
            [
                "login",
                "enroll-start",
                "renew",
                "enroll-start",
                "step-up",
                "enroll-finish",
            ],
        )
        self.assertEqual(local_status(self.root)["state"], "enrolled")

    def test_callback_success_ignores_old_tab_and_accepts_optional_fields(self):
        import urllib.error
        import urllib.request

        cfg = dict(self.service.config)
        holder = {}

        def fetch(target, path):
            url = f"http://{target.hostname}:{target.port}{path}"
            try:
                with urllib.request.urlopen(url, timeout=10) as r:
                    return r.status, r.read().decode()
            except urllib.error.HTTPError as e:
                return e.code, e.read().decode()

        def visit_capture(url, new=2):
            params = parse_qs(urlsplit(url).query)
            state = params["state"][0]
            target = urlsplit(params["redirect_uri"][0])

            def deliver():
                try:
                    r1 = fetch(target, "/callback?code=old&state=" + state)
                    r2 = fetch(
                        target,
                        "/auth/callback?"
                        + urlencode(
                            dict(
                                code="ok-code-123456",
                                state=state,
                                iss=cfg["issuer"],
                            )
                        ),
                    )
                    holder["res"] = (r1, r2)
                except Exception as e:
                    holder["err"] = repr(e)

            threading.Thread(target=deliver, daemon=True).start()
            return True

        def exchange(fields):
            self.assertEqual(fields["client_id"], cfg["appId"])
            self.assertTrue(fields["redirect_uri"].endswith("/auth/callback"))
            # Token JSON omits scope and expires_in (allowed by RFC 6749 when unchanged).
            return dict(
                access_token="A" * 32 + "a1",
                token_type="Bearer",
                refresh_token="B" * 32 + "b1",
            )

        with mock.patch("webbrowser.open", side_effect=visit_capture):
            with (
                mock.patch("sys.stdin.isatty", return_value=True),
                mock.patch("sys.stderr.isatty", return_value=True),
            ):
                out = interactive_grant(cfg, exchange)
        self.assertEqual(out["access_token"], "A" * 32 + "a1")
        deadline = time.monotonic() + 5
        while "res" not in holder and time.monotonic() < deadline:
            time.sleep(0.05)
        self.assertNotIn("err", holder, holder.get("err"))
        (s1, b1), (s2, b2) = holder["res"]
        self.assertEqual((s1, s2), (404, 200))
        self.assertNotIn("Return to the WindowsAgent terminal", b1)
        self.assertIn("Return to the WindowsAgent terminal", b2)

    def test_prepare_profile_never_overwrites_enrollment(self):
        self.enter_service_patches()
        prepare_profile(self.root, cfg=dict(self.service.config))
        RelayAccess(self.root, enrolling=True).enroll()
        before = list(self.service.steps)
        with self.assertRaisesRegex(ValueError, "remote_enrollment_exists"):
            prepare_profile(self.root, cfg=dict(self.service.config))
        self.assertEqual(self.service.steps, before)


if __name__ == "__main__":
    unittest.main()
