"""Registration metadata, native login callback and key isolation."""

from pathlib import Path
import shutil
import sys
import tempfile
import unittest
from unittest.mock import patch

import inbox
from remote_access import local_status, parse_profile, RelayAccess
from remote_grant import callback_result, native, validated_grant, interactive_grant


def profile():
    return dict(
        version=3,
        origin="https://relay.invalid",
        issuer="https://login.invalid",
        accountUserId="fixture",
        workspaceId="fixture",
        appId="fixture",
        control="/control",
        pair="/claim",
        authorize="/login",
        token="/token",
        redirectPort=0,
        scope="offline_access fixture",
    )


class GrantTests(unittest.TestCase):
    def test_only_registered_origins_and_declared_scopes(self):
        cfg = profile()
        self.assertEqual(parse_profile(cfg).netloc, "relay.invalid")
        for change in (
            dict(version=1),
            dict(origin="http://relay.invalid"),
            dict(issuer="https://login.invalid:99999"),
            dict(origin="https://other@relay.invalid"),
            dict(origin="https://relay.invalid/path"),
            dict(token="//outside.invalid"),
            dict(pair="/a/../claim"),
            dict(control="/api?other"),
            dict(authorize="/token"),
            dict(token="/token#fragment"),
            dict(redirectPort=True),
            dict(redirectPort=80),
            dict(redirectPort=65536),
            dict(scope="codex.remote_control.enroll"),
            dict(extra="rejected"),
            dict(workspaceId="wrong\nheader"),
        ):
            with self.subTest(fields=change), self.assertRaises(ValueError):
                parse_profile(dict(cfg, **change))

    def test_exact_callback_and_no_ambiguous_fields(self):
        issuer = "https://login.invalid"
        self.assertEqual(
            callback_result("/auth/callback?code=abc&state=abc", "abc", issuer), "abc"
        )
        for value in (
            "/other?code=one&state=abc",
            "/auth/callback?state=abc&code=one&code=two",
            "/auth/callback?state=abc&code=one&iss=https://other.invalid",
            "/auth/callback?code=one&state=another",
            "/auth/callback?code=one&state=abc&error=denied",
            "/auth/callback?state=abc&code=one#fragment",
            "/auth/callback?state=abc&code=",
            "https://bad.invalid/auth/callback?code=one&state=abc",
        ):
            with self.subTest(path=value), self.assertRaises(ValueError):
                callback_result(value, "abc", issuer)

    def test_no_interactive_login_from_background(self):
        with (
            patch("remote_grant.sys.stdin.isatty", return_value=False),
            patch("remote_grant.webbrowser.open") as launch,
        ):
            with self.assertRaisesRegex(ValueError, "local_terminal_required"):
                interactive_grant(profile(), lambda _: self.fail())
            launch.assert_not_called()

    def test_no_silent_authority_change(self):
        data = dict(
            token_type="Bearer", access_token="fixture", scope="one two", expires_in=60
        )
        self.assertIs(validated_grant(data, "two one"), data)
        for fields in (
            dict(access_token="A B"),
            dict(expires_in=0),
            dict(expires_in=True),
            dict(token_type="other"),
            dict(scope="one"),
            dict(scope="two one three"),
        ):
            with (
                self.subTest(fields=list(fields)),
                self.assertRaisesRegex(ValueError, "remote_authorization_required"),
            ):
                validated_grant(dict(data, **fields), "two one")

    def test_status_without_credential_network_or_pairing(self):
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch("remote_access.Credentials") as creds,
            patch("remote_access.http") as request,
        ):
            root = Path(tmp)
            directory = root / "remote-controller"
            expected = dict(
                protocol=3,
                client="windowsagent",
                liveCheck=False,
                state="profile_missing",
                next="configure_controller",
            )
            self.assertEqual(local_status(root), expected)
            self.assertFalse(directory.exists())
            with self.assertRaisesRegex(
                ValueError, "remote_controller_not_provisioned"
            ):
                RelayAccess(root)
            directory.mkdir(mode=0o700)
            self.assertEqual(local_status(root), expected)
            inbox.put(directory / "profile.json", profile())
            self.assertEqual(local_status(root)["state"], "enrollment_required")
            with self.assertRaisesRegex(ValueError, "remote_enrollment_required"):
                RelayAccess(root)
            (directory / "profile.json").chmod(0o644)
            with self.assertRaisesRegex(ValueError, "private_remote_profile_required"):
                local_status(root)
            creds.assert_not_called()
            request.assert_not_called()

    @unittest.skipUnless(
        sys.platform == "darwin" and shutil.which("swiftc"), "macOS Swift toolchain"
    )
    def test_native_signature_round_trip_without_persistent_keys(self):
        self.assertEqual(native("self-test"), {"self-test": "ok"})
