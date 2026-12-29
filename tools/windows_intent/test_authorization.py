import contextlib
import io
import json
import unittest
from unittest import mock
from urllib.parse import urlencode

import authorization


class HarnessTests(unittest.TestCase):
    def setUp(self):
        self.channel = mock.Mock()
        self.request = "b" * 32
        self.params = dict(
            response_type="code",
            client_id="app_EMoamEEZ73f0CkXaXp7hrann",
            originator="WindowsAgent",
            code_challenge_method="S256",
            code_challenge="x" * 43,
            state="a" * 43,
            redirect_uri="http://127.0.0.1:1455/auth/callback",
            scope="openid profile email offline_access api.connectors.read api.connectors.invoke",
        )
        self.origin = "https://auth.openai.com/oauth/authorize?"
        self.notice = {
            "id": self.request,
            "action": "setup-remote",
            "status": "authorization_required",
            "authorizationUrl": self.origin + urlencode(sorted(self.params.items())),
            "expiresAt": 200,
        }
        self.complete = {"status": "completed", "controller": "login"}
        self.output = io.StringIO()

    def run_exchange(self, statuses):
        self.channel.notice.side_effect = statuses
        with (
            contextlib.redirect_stdout(self.output),
            mock.patch.object(authorization.time, "time", return_value=100),
            mock.patch.object(authorization.time, "sleep"),
        ):
            authorization.exchange(self.channel, self.request, "setup-remote")

    def test_notify_only_once_without_local_transport(self):
        self.run_exchange(
            [{"status": "starting"}, self.notice, self.notice, self.complete]
        )
        self.channel.finish.assert_called_once()
        self.assertEqual(
            set(x[0] for x in self.channel.mock_calls), {"notice", "finish"}
        )
        lines = self.output.getvalue().splitlines()
        self.assertEqual(len(lines), 2)
        self.assertNotIn(self.request, self.output.getvalue())
        self.assertEqual(
            json.loads(lines[0]), {k: v for k, v in self.notice.items() if k != "id"}
        )

    def test_enrollment_has_its_own_purpose(self):
        q = dict(
            self.params,
            scope="codex.remote_control.enroll",
            reauth="remote_control",
            max_age="0",
        )
        valid = dict(
            self.notice,
            action="enroll-remote",
            authorizationUrl=self.origin + urlencode(sorted(q.items())),
        )
        self.assertEqual(
            authorization.public_notice(valid, 100)["action"], "enroll-remote"
        )
        with self.assertRaisesRegex(ValueError, "invalid_authorization_notice"):
            authorization.public_notice(dict(valid, action="setup-remote"), 100)

    def test_optional_page_is_only_on_the_configured_pc(self):
        data = dict(self.notice, pastePort=51407)
        for host, expected in (
            ("workstation", "workstation"),
            ("fd00::3", "[fd00::3]"),
        ):
            notice = authorization.public_notice(data, 100, host)
            self.assertEqual(notice["pasteUrl"], f"http://{expected}:51407/f9")
            self.assertEqual(
                notice["authorizationUrl"], self.notice["authorizationUrl"]
            )
            self.assertNotIn("id", notice)
            self.assertNotIn("pastePort", notice)
        for invalid in (
            self.notice,
            dict(data, pastePort=True),
            dict(data, pastePort="51407"),
            dict(data, pastePort=0),
            dict(data, pastePort=65536),
            dict(data, pasteUrl="https://other.invalid"),
        ):
            with self.assertRaisesRegex(ValueError, "invalid_authorization_notice"):
                authorization.public_notice(invalid, 100, "workstation")
        with self.assertRaisesRegex(ValueError, "invalid_authorization_notice"):
            authorization.public_notice(data, 100)

    def test_lan_mode_does_not_create_a_harness_listener_or_relay(self):
        with (
            mock.patch.dict(
                authorization.os.environ,
                WINDOWS_AGENT_HTTP_ORIGIN="http://Workstation:8787",
            ),
            mock.patch.object(authorization.socket, "getaddrinfo") as resolve,
            mock.patch.object(authorization, "AuthorizationChannel") as ch,
            mock.patch.object(authorization, "pc") as launch,
            mock.patch.object(authorization, "exchange") as exchange,
            mock.patch.object(
                authorization.secrets, "token_hex", return_value=self.request
            ),
            mock.patch("socket.socket", side_effect=AssertionError("listener")),
            mock.patch("subprocess.Popen", side_effect=AssertionError("local helper")),
        ):
            for ip in ("127.0.0.1", "192.0.2.9", "::", "fe80::1"):
                resolve.return_value = [(None, None, None, None, (ip, 8787))]
                with self.assertRaisesRegex(ValueError, "invalid_remote_lan_address"):
                    authorization.authorize(
                        "/C:/WindowsIntent",
                        "private",
                        "windows-intent.exe",
                        "setup-remote",
                        lan=True,
                    )
                launch.assert_not_called()
            resolve.return_value = [(None, None, None, None, ("10.1.2.3", 8787))]
            authorization.authorize(
                "/C:/WindowsIntent",
                "private",
                "windows-intent.exe",
                "enroll-remote",
                lan=True,
            )
            self.assertEqual(
                launch.call_args.args[-1],
                f"--arg=--enroll-remote={self.request},workstation,10.1.2.3",
            )
            exchange.assert_called_once_with(
                ch.return_value.__enter__.return_value,
                self.request,
                "enroll-remote",
                "workstation",
            )

    def test_unexpected_notice_never_published(self):
        url = self.notice["authorizationUrl"]
        for invalid in [
            dict(self.notice, code="test"),
            dict(self.notice, expiresAt=99),
            *[
                dict(self.notice, authorizationUrl=v)
                for v in (
                    url.replace("auth.openai.com", "untrusted.invalid"),
                    url.replace("S256", "plain"),
                    url.replace("127.0.0.1", "elsewhere.invalid"),
                    url + "&code_verifier=secret",
                    url + "&state=a",
                )
            ],
        ]:
            with self.assertRaisesRegex(ValueError, "invalid_authorization_notice"):
                self.run_exchange([invalid])
            self.assertEqual("", self.output.getvalue())

    def test_device_review_never_accepts_a_code_or_untrusted_url(self):
        data = dict(
            id=self.request,
            action="pair-remote",
            status="review_required",
            reviewId="z" * 22,
            pastePort=50912,
            expiresAt=200,
        )
        for action in ("pair-remote", "bind-remote"):
            result = authorization.public_notice(dict(data, action=action), 100, "pc")
            self.assertEqual(result["reviewUrl"], "http://pc:50912/f9/" + "z" * 22)
            self.assertNotIn("authorizationUrl", result)
        for bad in (
            dict(data, code="fixture"),
            dict(data, reviewId="../redirect"),
            dict(data, reviewUrl="https://other.invalid"),
            dict(data, expiresAt=99),
            dict(data, status="authorization_required"),
        ):
            with self.assertRaisesRegex(ValueError, "invalid_authorization_notice"):
                authorization.public_notice(bad, 100, "pc")
        with self.assertRaisesRegex(ValueError, "invalid_remote_thread"):
            authorization.authorize(
                "/C:/WindowsIntent",
                "private",
                "windows-intent.exe",
                "bind-remote",
                lan=True,
                thread="invalid",
            )

    def test_connect_emits_one_link_for_all_steps(self):
        notice = {
            "id": self.request,
            "action": "connect-remote",
            "status": "review_required",
            "pastePort": 50123,
            "reviewId": "x" * 22,
            "expiresAt": 1000,
        }
        self.channel.notice.side_effect = [
            {"status": "starting"},
            notice,
            notice,
            notice,
            {"status": "completed", "controller": "enrolled"},
        ]
        with (
            contextlib.redirect_stdout(self.output),
            mock.patch.object(authorization.time, "time", return_value=100),
            mock.patch.object(authorization.time, "sleep"),
        ):
            authorization.exchange(self.channel, self.request, "connect-remote", "pc")
        self.channel.finish.assert_called_once()
        event, completed = map(json.loads, self.output.getvalue().splitlines())
        self.assertEqual(event["reviewUrl"], "http://pc:50123/f9/" + "x" * 22)
        self.assertNotIn("authorizationUrl", event)
        self.assertEqual(completed["status"], "completed")

    def test_notice_from_another_request_is_invalid(self):
        self.channel.prefix = "F9/auth-" + self.request
        self.channel.get.return_value = json.dumps(self.notice).encode()
        with self.assertRaisesRegex(ValueError, "wrong_authorization_notice"):
            authorization.AuthorizationChannel.notice(
                self.channel, "c" * 32, "setup-remote"
            )

    def test_check_verifies_without_a_link_or_lan_listener(self):
        self.channel.notice.side_effect = [
            {"status": "starting"},
            {"status": "completed", "controller": "enrolled"},
            {"status": "review_required"},
        ]
        with (
            contextlib.redirect_stdout(self.output),
            mock.patch.object(authorization.time, "sleep"),
        ):
            authorization.exchange(self.channel, self.request, "check-remote")
            with self.assertRaisesRegex(ValueError, "unexpected_authorization_state"):
                authorization.exchange(self.channel, self.request, "check-remote")
        result = json.loads(self.output.getvalue())
        self.assertEqual(
            result,
            {"action": "check-remote", "status": "completed", "controller": "enrolled"},
        )
        with self.assertRaisesRegex(ValueError, "invalid_authorization_action"):
            authorization.authorize("", "", "", "check-remote", lan=True)

    def test_only_windows_decides_the_outcome(self):
        for error in ("remote_request_failed", "remote_authorization_timeout"):
            with self.assertRaisesRegex(ValueError, error):
                self.run_exchange([dict(status="failed", error=error)])
            self.assertEqual("", self.output.getvalue())
        with self.assertRaisesRegex(ValueError, "invalid_authorization_result"):
            self.run_exchange([self.complete])

    def test_harness_starts_only_the_pc_management_process(self):
        with (
            mock.patch.object(authorization, "AuthorizationChannel") as ch,
            mock.patch.object(authorization, "pc") as launch,
            mock.patch.object(authorization, "exchange"),
            mock.patch.object(
                authorization.secrets, "token_hex", return_value=self.request
            ),
            mock.patch("socket.socket", side_effect=AssertionError("listener")),
            mock.patch("subprocess.Popen", side_effect=AssertionError("local helper")),
        ):
            authorization.authorize(
                "/C:/WindowsIntent", "private", "windows-intent.exe", "setup-remote"
            )
            launch.assert_called_once_with(
                "exec",
                "start",
                "--executable",
                r"C:\WindowsIntent\windows-intent.exe",
                "--window",
                "hidden",
                "--arg=--setup-remote=" + self.request,
                quiet=True,
            )
            ch.return_value.__enter__.return_value.wait_for_file.assert_called_once()


if __name__ == "__main__":
    unittest.main()
