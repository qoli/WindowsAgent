"""Synthetic PoE2 market and one-shot travel tests. No browser, PC or live HTTP."""

import io
import json
import os
import ssl
import subprocess
import sys
import tempfile
import unittest
from email.message import Message
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
RULE = ROOT / "Rules/PathOfExileSteam.exe"
TOOLS = RULE / "Tools"
CLI = str(TOOLS / "harness.sh")
sys.path[:0] = [str(TOOLS)] + [
    str(RULE / "Skills" / name / "scripts")
    for name in ("poe2-market", "poe2-travel-to-hideout")
]

import poe2_cookie_cdp as cookie_cdp  # noqa: E402
import poe2_market as market  # noqa: E402
import poe2_travel as travel  # noqa: E402
from poe2_evidence import StateError  # noqa: E402
from poe2_trade_client import AGENT, HOST, TradeSession  # noqa: E402
from poe2_trade_limits import locked_ledger  # noqa: E402

LEAGUE = "Example League"
ID = "a" * 64
OTHER = "b" * 64
LOOKUP = {"league": LEAGUE, "id": ID, "searchId": "sample"}
QUERY = {
    "league": LEAGUE,
    "query": {"status": {"option": "securable"}, "type": "Example Helm"},
}


def listing(key=ID):
    return {
        "id": key,
        "item": {
            "realm": "poe2",
            "league": LEAGUE,
            "id": key,
            "name": "Example",
            "typeLine": "Example Helm",
            "ilvl": 27,
            "identified": True,
            "properties": [{"name": "Evasion", "values": [["32", 0]]}],
            "explicitMods": [
                {"description": "+10 to maximum Life", "domain": "desecrated"}
            ],
            "runeMods": ["+3% to Fire Resistance"],
            "note": "sensitive_note",
            "extended": {"ar": 24, "text": "sensitive_extended"},
        },
        "listing": {
            "indexed": "2026-01-01T00:00:00Z",
            "account": {"name": "sensitive_seller"},
            "price": {"amount": 1, "currency": "exalted", "type": "~b/o"},
            "fee": 1200,
            "hideout_token": "sensitive_action",
            "whisper_token": "sensitive_whisper",
            "whisper": "sensitive_text",
            "stash": {"name": "sensitive_stash"},
        },
    }


class Reply:
    will_close = False

    def isclosed(self):
        return self.body.tell() == len(self.body.getvalue())

    def __init__(self, data=None, status=200, **headers):
        self.status = status
        self.headers = Message()
        for name, value in (
            {"Content-Type": "application/json", "X-Rate-Limit-Rules": "Ip,Account"}
            | headers
        ).items():
            self.headers[name] = value
        self.body = io.BytesIO(
            data if isinstance(data, bytes) else json.dumps(data).encode()
        )

    def read(self, n):
        return self.body.read(n)

    def getheader(self, key, default=None):
        return self.headers.get(key, default)

    def info(self):
        return self.headers


class TradeTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name).resolve() / "windowsagent/poe2"
        self.home = root / "trade"
        self.env_file = root / "config/market.env"
        for folder in (self.home, self.env_file.parent):
            folder.mkdir(parents=True, mode=0o700)
        self.env = patch.dict(
            os.environ,
            {
                "XDG_STATE_HOME": temp.name,
                "POE_COOKIE": "",
                "POESESSID": "",
                "POE_CF_CLEARANCE": "",
                "POE2_CDP_BASE": "http://127.0.0.1:1",
            },
        )
        self.env.start()
        self.addCleanup(self.env.stop)
        self.issue()
        self.responses = []
        self.calls = []
        fake = patch("http.client.HTTPSConnection")
        self.connect = fake.start()
        self.addCleanup(fake.stop)
        conn = self.connect.return_value
        conn.request.side_effect = lambda *args, **kw: self.calls.append((args, kw))
        conn.getresponse.side_effect = self.reply

    def reply(self):
        self.assertTrue(self.responses, "Unexpected network request")
        result = self.responses.pop(0)
        if isinstance(result, Exception):
            raise result
        return result

    def write_env(self, value, clearance, path=None):
        target = Path(path) if path else self.env_file
        target.write_text(
            f'POESESSID="{value}"\n'
            f'POE_CF_CLEARANCE="{clearance}"\n'
            f'POE_COOKIE="POESESSID={value}; cf_clearance={clearance}"\n',
            encoding="utf-8",
        )

        target.chmod(0o600)

    def issue(self, value="sensitive_session", clearance="sensitive_cf"):
        self.write_env(value, clearance)

    def refresh_to(self, value="sensitive_session", clearance="sensitive_cf"):
        def refresh(env_path=None, cdp_base=None, recover_challenge=False):
            self.write_env(value, clearance, env_path)
            return {
                "envPath": str(env_path or self.env_file),
                "cookieCount": 0,
                "cfClearance": bool(clearance),
            }

        return refresh

    def command(self, command, data):
        return subprocess.run(
            [CLI, command],
            input=json.dumps(data),
            text=True,
            capture_output=True,
            cwd=self.home,
            timeout=5,
        )

    def quote(self):
        self.responses.append(Reply({"result": [listing()]}))
        report = market.run(LOOKUP)
        self.assertNotIn("sensitive_", json.dumps(report))
        return report["listings"][0]["travelRef"]

    def test_private_cookie_path_is_shared_across_processes(self):
        target = self.env_file
        self.assertNotEqual(target.parent, self.home)
        self.assertEqual(cookie_cdp.cookie_env_path(), target)
        self.write_env("private_session", "private_cf", target)
        target.chmod(0o600)
        self.assertEqual(TradeSession().revision, TradeSession(target).revision)
        result = self.command("market", {"mode": "STATUS"})
        self.assertEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout)["session"], "PRESENT_UNVERIFIED")
        target.chmod(0o644)
        with self.assertRaisesRegex(StateError, "PRIVATE_TRADE_FILE_REQUIRED"):
            TradeSession()

    def test_gold_fee_is_output_only(self):
        sample = RULE / "Skills/poe2-market/references/search.json"
        request = json.loads(sample.read_text(encoding="utf-8"))
        filters = request["query"]["filters"]["trade_filters"]["filters"]
        self.assertNotIn("fee", filters)
        filters["fee"] = {"max": 30000}
        with self.assertRaises(StateError):
            market.run(request)
        self.assertFalse(self.calls)
        del filters["fee"]
        self.responses.extend([
            Reply({"id": "sample", "total": 1, "result": [ID]}),
            Reply({"result": [listing()]}),
        ])
        report = market.run(request)
        sent = json.loads(self.calls[0][1]["body"])
        self.assertEqual(sent["query"]["filters"]["trade_filters"]["filters"], filters)
        self.assertEqual(report["listings"][0]["fee"], 1200)

    def test_spread_fetches_one_batch_without_exporting_sellers(self):
        ids = [f"{n:064x}" for n in range(1, 101)]
        ranks = [1, 2, 14, 26, 39, 51, 63, 76, 88, 100]
        rows = [listing(ids[i - 1]) for i in ranks]
        del rows[1]["listing"]["account"]
        rows[-1]["listing"]["account"] = {"name": "another_seller"}
        self.responses.extend([
            Reply({"id": "sample", "total": 9731, "result": ids}),
            Reply({"result": rows[::-1]}),
        ])
        out = market.run(dict(QUERY, limit=10, sample="spread"))
        self.assertEqual(len(self.calls), 2)
        self.assertEqual(out["sample"], {"mode": "spread", "window": 100, "ranks": ranks})
        self.assertEqual([r["id"] for r in out["listings"]], [r["id"] for r in rows])
        groups = [r["sellerGroup"] for r in out["listings"]]
        self.assertEqual(groups[0], groups[2])
        self.assertEqual(groups[1], 0)
        self.assertNotEqual(groups[0], groups[-1])
        self.assertNotIn("seller", json.dumps(out).replace("sellerGroup", ""))

    def test_spread_requires_explicit_shape_and_handles_empty_window(self):
        for fields in (dict(sample="bogus"), dict(sample="spread", limit=4),
                       dict(sample="spread", sort={"price": "desc"})):
            with self.assertRaises(StateError):
                market.run(dict(QUERY, **fields))
        self.assertFalse(self.calls)
        self.responses.append(Reply({"id": "sample", "total": 0, "result": []}))
        out = market.run(dict(QUERY, sample="spread"))
        self.assertEqual(out["sample"], {"mode": "spread", "window": 0, "ranks": []})
        self.assertEqual(len(self.calls), 1)

    def test_search_and_fetch_session_projection_order_and_partial(self):
        self.responses.extend(
            [
                Reply({"id": "sample", "total": 4, "result": [ID, OTHER, "d" * 64]}),
                Reply({"result": [listing(OTHER), None, listing()]}),
            ]
        )
        report = market.run(QUERY)
        self.assertEqual(report["coverage"], "partial")
        self.assertEqual(report["missingIds"], ["d" * 64])
        self.assertEqual([r["id"] for r in report["listings"]], [ID, OTHER])
        self.assertEqual(report["quota"], {"fetch": "account", "search": "account"})
        item = report["listings"][0]["item"]
        self.assertEqual(item["explicitMods"][0]["domain"], "desecrated")
        self.assertEqual(item["metrics"], {"ar": 24})
        self.assertNotIn("sensitive_", json.dumps(report))
        self.assertEqual(
            self.calls[0][0], ("POST", "/api/trade2/search/poe2/Example%20League")
        )
        self.assertEqual(self.calls[1][0][0], "GET")
        self.connect.assert_called_once_with(HOST, timeout=5)
        self.connect.return_value.close.assert_called_once()
        for _, kw in self.calls:
            headers = {k.lower(): v for k, v in kw["headers"].items()}
            self.assertIn("sensitive_session", headers["cookie"])
            self.assertEqual(headers["x-requested-with"], "XMLHttpRequest")
            self.assertEqual(headers["referer"], "https://www.pathofexile.com/trade2")
            self.assertEqual(headers["user-agent"], AGENT)
            self.assertIn("Chrome/156.0.0.0 Safari/537.36", headers["user-agent"])

    def test_empty_results_skip_fetch(self):
        self.responses.append(Reply({"id": "sample", "total": 0, "result": []}))
        report = market.run(QUERY)
        self.assertEqual(report["listings"], [])
        self.assertEqual(report["goneIds"], [])
        self.assertEqual(len(self.calls), 1)
        self.connect.return_value.close.assert_called_once()

    def test_server_close_requires_new_connection_for_details(self):
        search = Reply({"id": "sample", "total": 1, "result": [ID]})
        search.will_close = True
        self.responses.extend([search, Reply({"result": [listing()]})])
        self.assertEqual(market.run(QUERY)["returned"], 1)
        self.assertEqual(self.connect.call_count, 2)
        self.assertEqual(self.connect.return_value.close.call_count, 2)

    def test_dropped_keepalive_does_not_replay_fetch(self):
        self.responses.extend([
            Reply({"id": "sample", "total": 1, "result": [ID]}),
            ConnectionResetError(),
        ])
        with self.assertRaisesRegex(StateError, "MARKET_UNAVAILABLE"):
            market.run(QUERY)
        self.assertEqual(len(self.calls), 2)
        self.connect.assert_called_once()
        self.connect.return_value.close.assert_called_once()

    def test_gone_detail_revokes_all_previous_searches_without_post(self):
        first = self.quote()
        self.responses.append(Reply({"result": [listing()]}))
        second = market.run({**LOOKUP, "searchId": "different"})["listings"][0][
            "travelRef"
        ]
        self.calls.clear()
        self.responses.append(Reply({"result": [dict(listing(), gone=True)]}))
        report = market.run(LOOKUP)
        self.assertEqual(report["goneIds"], [ID])
        self.assertEqual(report["missingIds"], [])
        self.assertEqual(report["coverage"], "complete")
        self.assertEqual(report["returned"], 0)
        self.assertEqual(report["listings"], [])
        self.assertNotIn("sensitive_", json.dumps(report))
        for quote in (first, second):
            with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
                travel.run(quote)
        self.assertEqual([args[0] for args, _ in self.calls], ["GET"])
        with locked_ledger(self.home) as ledger:
            self.assertEqual(
                ledger.db.execute("SELECT count(*) FROM hideouts").fetchone(), (0,)
            )

    def test_gone_missing_and_available_are_distinct_in_a_batch(self):
        old = self.quote()
        missing = "d" * 64
        self.responses.extend(
            [
                Reply({"id": "sample", "total": 3, "result": [ID, OTHER, missing]}),
                Reply(
                    {
                        "result": [
                            {"id": OTHER, "gone": True},
                            None,
                            dict(listing(), gone=False),
                        ]
                    }
                ),
                Reply({"success": True}),
            ]
        )
        report = market.run(QUERY)
        self.assertEqual(report["goneIds"], [OTHER])
        self.assertEqual(report["missingIds"], [missing])
        self.assertEqual(report["coverage"], "partial")
        self.assertEqual(report["returned"], 1)
        self.assertIn("travelRef", report["listings"][0])
        self.assertEqual(travel.run(old)["status"], "ACKNOWLEDGED")

    def test_malformed_batch_cannot_revoke_an_existing_ticket(self):
        old = self.quote()
        for bad in [
            listing(),
            dict(listing(OTHER), gone="true"),
            dict(listing(OTHER), gone=1),
        ]:
            self.responses.extend(
                [
                    Reply({"id": "sample", "total": 2, "result": [ID, OTHER]}),
                    Reply({"result": [dict(listing(), gone=True), bad]}),
                ]
            )
            with self.assertRaisesRegex(StateError, "MARKET_INVALID_RESPONSE"):
                market.run(QUERY)
        self.responses.append(Reply({"success": True}))
        self.assertEqual(travel.run(old)["status"], "ACKNOWLEDGED")

    def test_gone_clears_unbound_legacy_tickets_after_migration(self):
        with locked_ledger(self.home) as ledger:
            ledger.db.executescript("""
                DROP TABLE hideouts;
                CREATE TABLE hideouts (ref TEXT PRIMARY KEY, ticket BLOB, expires REAL);
                INSERT INTO hideouts VALUES ('old',zeroblob(64),9999999999);
            """)
        with locked_ledger(self.home) as ledger:
            ledger.remember_hideouts([], [])
            self.assertEqual(
                ledger.db.execute("SELECT ref FROM hideouts").fetchone(), ("old",)
            )
            ledger.remember_hideouts([], ["gone-key"])
            self.assertIsNone(ledger.db.execute("SELECT ref FROM hideouts").fetchone())

    def test_query_validation_before_network(self):
        query = QUERY["query"]
        for value in (
            {**LOOKUP, "id": ID[:8]},
            {**LOOKUP, "searchId": "../bad"},
            {**LOOKUP, "cookie": "sensitive_cookie"},
            {**QUERY, "league": "a/b"},
            {**QUERY, "query": {**query, "status": {"option": "online"}}},
            {**QUERY, "query": {**query, "term": "foo"}},
            {**QUERY, "limit": True},
            {**QUERY, "limit": 11},
            {**QUERY, "sort": {"x": "desc"}},
            {**QUERY, "query": {**query, "stats": [{"type": "count", "filters": []}]}},
            {
                **QUERY,
                "query": {
                    **query,
                    "filters": {
                        "req_filters": {"filters": {"lvl": {"min": 25, "max": 20}}}
                    },
                },
            },
        ):
            with self.subTest(keys=value.keys()), self.assertRaises(StateError):
                market.run(value)
        self.connect.assert_not_called()

    def test_wrong_realm_and_listing_identity_rejected(self):
        for k, v in [("realm", "pc"), ("id", OTHER), ("league", "Different")]:
            bad = listing()
            bad["item"][k] = v
            self.responses.append(Reply({"result": [bad]}))
            with self.assertRaisesRegex(StateError, "MARKET_LISTING_MISMATCH"):
                market.run(LOOKUP)
        for rows in [[listing(), listing()], [listing(OTHER)], [{}], ["sensitive_bad"]]:
            self.responses.append(Reply({"result": rows}))
            with self.assertRaisesRegex(StateError, "MARKET_INVALID_RESPONSE"):
                market.run(LOOKUP)

    def test_missing_session_auto_refreshes_from_browser(self):
        self.env_file.unlink()
        self.responses.append(Reply({"result": [listing()]}))
        with patch(
            "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
        ) as refresh:
            report = market.run(LOOKUP)
        refresh.assert_called_once()
        self.assertEqual(report["listings"][0]["id"], ID)
        self.assertEqual(len(self.calls), 1)
        self.assertIn("sensitive_session", self.calls[0][1]["headers"]["Cookie"])

    def test_browser_login_missing_requires_relogin(self):
        self.env_file.unlink()
        failure = cookie_cdp.CookieRefreshError("BROWSER_LOGIN_MISSING", "missing")
        with patch("poe2_cookie_cdp.refresh", side_effect=failure):
            with self.assertRaisesRegex(StateError, "TRADE_LOGIN_REQUIRED") as raised:
                market.run(LOOKUP)
            self.assertEqual(raised.exception.detail["reason"], "BROWSER_LOGIN_MISSING")
            self.connect.assert_not_called()
            self.assertEqual(
                market.run({"mode": "STATUS"})["session"], "TRADE_LOGIN_REQUIRED"
            )

    def test_unreachable_cdp_does_not_make_network_trade_request(self):
        self.env_file.unlink()
        cli = self.command("market", LOOKUP)
        self.assertFalse(cli.stdout)
        self.assertEqual(
            json.loads(cli.stderr)["error"]["code"], "TRADE_COOKIE_REFRESH_FAILED"
        )
        status = json.loads(self.command("market", {"mode": "STATUS"}).stdout)
        self.assertEqual(status["session"], "TRADE_COOKIE_REFRESH_FAILED")
        self.assertEqual(status["network"], False)

    def test_invalid_cookie_environment_auto_refreshes_from_browser(self):
        for header in (
            "POE_COOKIE=sensitive_corrupt",
            "POE_COOKIE=POESESSID=",
            'POE_COOKIE=POESESSID="has space"',
            'POE_COOKIE=POESESSID="sensitive_session; other=sensitive_extra"',
            'POE_COOKIE=POESESSID="sensitive_session; cf_clearance=bad value"',
        ):
            with self.subTest(header=header):
                self.env_file.write_text(header + "\n", encoding="utf-8")
                self.responses.append(Reply({"result": [listing()]}))
                with patch(
                    "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
                ) as refresh:
                    report = market.run(LOOKUP)
                refresh.assert_called_once()
                self.assertEqual(report["listings"][0]["id"], ID)
        self.env_file.write_text("POE_COOKIE=bad value\n", encoding="utf-8")
        cli = self.command("market", {"mode": "STATUS"})
        self.assertNotIn("sensitive_", cli.stderr + cli.stdout)
        self.assertEqual(
            json.loads(cli.stdout)["session"], "TRADE_COOKIE_REFRESH_FAILED"
        )

    def test_invalid_browser_cookie_requires_relogin(self):
        self.env_file.unlink()
        failure = cookie_cdp.CookieRefreshError("COOKIE_INVALID", "bad")
        with patch("poe2_cookie_cdp.refresh", side_effect=failure):
            with self.assertRaisesRegex(StateError, "TRADE_LOGIN_REQUIRED") as raised:
                market.run(LOOKUP)
        self.assertEqual(raised.exception.detail["reason"], "COOKIE_INVALID")
        self.connect.assert_not_called()

    def test_missing_account_quota_refreshes_stale_cookie_and_retries(self):
        self.responses.extend(
            [
                Reply(
                    b"unexpected",
                    status=200,
                    **{"X-Rate-Limit-Rules": "ip"},
                ),
                Reply({"result": [listing()]}),
            ]
        )
        with patch(
            "poe2_cookie_cdp.refresh",
            side_effect=self.refresh_to("sensitive_session_2"),
        ) as refresh:
            report = market.run(LOOKUP)
        refresh.assert_called_once()
        self.assertEqual(report["listings"][0]["id"], ID)
        self.assertEqual(len(self.calls), 2)
        self.assertIn("sensitive_session", self.calls[0][1]["headers"]["Cookie"])
        self.assertIn("sensitive_session_2", self.calls[1][1]["headers"]["Cookie"])
        self.assertIn("sensitive_session_2", self.env_file.read_text())

    def test_missing_account_quota_after_refresh_is_unconfirmed(self):
        self.responses.extend(
            [
                Reply(
                    b"unexpected",
                    status=200,
                    **{"X-Rate-Limit-Rules": "ip"},
                ),
                Reply(
                    b"unexpected",
                    status=200,
                    **{"X-Rate-Limit-Rules": "ip"},
                ),
            ]
        )
        with patch(
            "poe2_cookie_cdp.refresh",
            side_effect=self.refresh_to("sensitive_session_2"),
        ) as refresh:
            with self.assertRaisesRegex(
                StateError, "TRADE_ACCOUNT_QUOTA_UNCONFIRMED"
            ):
                market.run(QUERY)
        refresh.assert_called_once()
        self.assertEqual(len(self.calls), 2)

    def test_missing_account_quota_with_unchanged_cookie_requires_relogin(self):
        self.responses.append(
            Reply(
                b"unexpected",
                status=200,
                **{"X-Rate-Limit-Rules": "ip"},
            )
        )
        with patch(
            "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
        ) as refresh:
            with self.assertRaisesRegex(StateError, "TRADE_LOGIN_REQUIRED") as raised:
                market.run(QUERY)
        refresh.assert_called_once()
        self.assertEqual(raised.exception.detail["reason"], "COOKIE_UNCHANGED")
        self.assertEqual(len(self.calls), 1)

    def test_server_set_cookie_is_ignored_and_file_is_not_rewritten(self):
        response = Reply({"result": [listing()]})
        response.headers.add_header(
            "Set-Cookie", "POESESSID=sensitive_new; Path=/; Secure; HttpOnly"
        )
        response.headers.add_header(
            "Set-Cookie", "other=sensitive_extra; Path=/; Secure"
        )
        self.responses.extend([response, Reply({"result": [listing()]})])
        before = self.env_file.read_text(encoding="utf-8")
        first = market.run(LOOKUP)
        second = market.run(LOOKUP)
        # Every successful fetch issues a distinct reference. The quote and
        # the outgoing cookie must remain identical across these requests.
        self.assertNotEqual(
            first["listings"][0]["travelRef"].pop("fingerprint"),
            second["listings"][0]["travelRef"].pop("fingerprint"),
        )
        self.assertEqual(first["listings"], second["listings"])
        self.assertEqual(
            self.calls[0][1]["headers"]["Cookie"], self.calls[1][1]["headers"]["Cookie"]
        )
        self.assertEqual(self.env_file.read_text(encoding="utf-8"), before)
        self.assertIn("sensitive_session", self.calls[1][1]["headers"]["Cookie"])
        self.assertNotIn("sensitive_new", self.calls[1][1]["headers"]["Cookie"])
        self.assertNotIn("sensitive_extra", self.env_file.read_text(encoding="utf-8"))
        self.assertNotIn(b"sensitive_", (self.home / "trade.sqlite3").read_bytes())
        result = self.command("market", {"mode": "STATUS"})
        self.assertEqual(json.loads(result.stdout)["session"], "PRESENT_UNVERIFIED")
        self.assertNotIn("sensitive_", result.stderr + result.stdout)

    def test_market_tls_stage_and_category_only(self):
        for request, bucket, error, category in [
            (QUERY, "search", ssl.SSLCertVerificationError, "CERTIFICATE_VERIFICATION"),
            (LOOKUP, "fetch", ssl.SSLEOFError, "CONNECTION_CLOSED"),
            (LOOKUP, "fetch", ssl.SSLError, "OTHER"),
        ]:
            self.responses.append(error("sensitive_host"))
            before = len(self.calls)
            with (
                patch("poe2_trade_client._refresh_session") as refresh,
                self.assertRaises(StateError) as caught,
            ):
                market.run(request)
            self.assertEqual(
                caught.exception.detail,
                dict(code="MARKET_TLS_ERROR", bucket=bucket, tlsCategory=category),
            )
            self.assertEqual(len(self.calls), before + 1)
            refresh.assert_not_called()
    def test_challenge_retry_failure_omits_malformed_cf_ray(self):
        self.responses.extend(
            [
                Reply(status=403, **{"cf-mitigated": "challenge"}),
                Reply(
                    status=403,
                    **{"cf-mitigated": "challenge", "CF-Ray": "malformed"},
                ),
            ]
        )
        with patch(
            "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
        ) as refresh:
            with self.assertRaises(StateError) as caught:
                market.run(LOOKUP)
        detail = caught.exception.detail
        self.assertEqual(detail["code"], "MARKET_CHALLENGE")
        self.assertEqual(detail["bucket"], "fetch")
        self.assertNotIn("tlsCategory", detail)
        self.assertNotIn("cfRay", detail)
        self.assertFalse(detail["reusedSearchConnection"])
        refresh.assert_called_once()
        self.assertTrue(refresh.call_args.kwargs["recover_challenge"])
        self.assertEqual(len(self.calls), 2)

    def test_fetch_challenge_recovers_via_arc_clearance_and_retries(self):
        self.responses.extend(
            [
                Reply({"id": "sample", "total": 7, "result": [ID, OTHER]}),
                Reply(
                    status=403,
                    **{"cf-mitigated": "challenge", "CF-Ray": "0123456789abcdef-ABC"},
                ),
                Reply({"result": [listing()]}),
            ]
        )
        with patch(
            "poe2_cookie_cdp.refresh",
            side_effect=self.refresh_to("sensitive_session_2", "sensitive_cf_2"),
        ) as refresh:
            report = market.run(dict(QUERY, limit=1))
        refresh.assert_called_once()
        self.assertTrue(refresh.call_args.kwargs["recover_challenge"])
        self.assertEqual(report["returned"], 1)
        self.assertEqual([c[0][0] for c in self.calls], ["POST", "GET", "GET"])
        self.assertIn("sensitive_session", self.calls[1][1]["headers"]["Cookie"])
        self.assertIn("sensitive_session_2", self.calls[2][1]["headers"]["Cookie"])
        self.assertEqual(self.connect.call_count, 2)

    def test_fetch_challenge_retry_failure_preserves_completed_search(self):
        self.responses.extend(
            [
                Reply({"id": "sample", "total": 7, "result": [ID, OTHER]}),
                Reply(
                    status=403,
                    **{"cf-mitigated": "challenge", "CF-Ray": "0123456789abcdef-ABC"},
                ),
                Reply(
                    status=403,
                    **{"cf-mitigated": "challenge", "CF-Ray": "fedcba9876543210-ABC"},
                ),
            ]
        )
        with patch(
            "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
        ) as refresh:
            with self.assertRaisesRegex(StateError, "MARKET_CHALLENGE") as caught:
                market.run(dict(QUERY, limit=1))
        detail = caught.exception.detail
        self.assertEqual((detail["bucket"], detail["httpStatus"]), ("fetch", 403))
        self.assertFalse(detail["reusedSearchConnection"])
        self.assertEqual(detail["cfRay"], "fedcba9876543210-ABC")
        summary = detail["completedSearch"]
        self.assertTrue(summary.pop("searchedAt"))
        self.assertEqual(summary, {"total": 7, "requested": 1, "quota": "account"})
        self.assertNotIn(ID, json.dumps(detail))
        refresh.assert_called_once()
        self.assertEqual(len(self.calls), 3)

    def test_other_failures_are_terminal_and_do_not_invalidate_login(self):
        for status, headers, code in [
            (403, {}, "MARKET_ACCESS_DENIED"),
            (302, {"Location": "https://example.invalid"}, "MARKET_HTTP_ERROR"),
            (200, {"Content-Type": "text/html"}, "MARKET_NOT_JSON"),
            (200, {"X-Rate-Limit-Rules": "ip"}, "TRADE_LOGIN_REQUIRED"),
            (200, {}, "MARKET_INVALID_RESPONSE"),
        ]:
            if code == "TRADE_LOGIN_REQUIRED":
                with self.subTest(code=code), patch(
                    "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
                ):
                    self.responses.append(Reply({"result": [listing()]}, **headers))
                    prev = len(self.calls)
                    with self.assertRaisesRegex(StateError, code):
                        market.run(QUERY)
                    self.assertEqual(len(self.calls), prev + 1)
                    self.assertEqual(
                        market.run({"mode": "STATUS"})["session"],
                        "PRESENT_UNVERIFIED",
                    )
                continue
            self.responses.append(
                Reply(b"sensitive_unexpected", status=status, **headers)
            )
            prev = len(self.calls)
            with self.assertRaisesRegex(StateError, code):
                market.run(QUERY)
            self.assertEqual(len(self.calls), prev + 1)
            self.assertEqual(
                market.run({"mode": "STATUS"})["session"], "PRESENT_UNVERIFIED"
            )

    def test_401_auto_refreshes_cookie_and_retries_once(self):
        self.responses.extend([Reply(status=401), Reply({"result": [listing()]})])
        with patch(
            "poe2_cookie_cdp.refresh",
            side_effect=self.refresh_to("sensitive_session_2"),
        ) as refresh:
            report = market.run(LOOKUP)
        refresh.assert_called_once()
        self.assertEqual(report["listings"][0]["id"], ID)
        self.assertEqual(len(self.calls), 2)
        self.assertIn("sensitive_session", self.calls[0][1]["headers"]["Cookie"])
        self.assertIn("sensitive_session_2", self.calls[1][1]["headers"]["Cookie"])
        self.assertIn("sensitive_session_2", self.env_file.read_text())
        self.assertEqual(
            market.run({"mode": "STATUS"})["session"], "PRESENT_UNVERIFIED"
        )

    def test_401_with_unchanged_browser_cookie_requires_relogin(self):
        self.responses.append(Reply(status=401))
        with patch(
            "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
        ) as refresh:
            with self.assertRaisesRegex(StateError, "TRADE_LOGIN_REQUIRED") as raised:
                market.run(LOOKUP)
        refresh.assert_called_once()
        self.assertEqual(raised.exception.detail["reason"], "COOKIE_UNCHANGED")
        self.assertEqual(raised.exception.detail["httpStatus"], 401)
        self.assertEqual(len(self.calls), 1)
        with patch(
            "poe2_cookie_cdp.refresh", side_effect=self.refresh_to()
        ) as refresh:
            status = market.run({"mode": "STATUS"})
        refresh.assert_called_once()
        self.assertEqual(status["session"], "TRADE_LOGIN_REQUIRED")
        self.env_file.unlink()
        self.issue("sensitive_session_2")
        self.assertEqual(
            market.run({"mode": "STATUS"})["session"], "PRESENT_UNVERIFIED"
        )
        self.assertEqual(len(self.calls), 1)

    def test_rate_limit_survives_restart_and_prevents_wasted_search(self):
        self.responses.append(
            Reply(
                status=429,
                **{
                    "X-Rate-Limit-Policy": "trade-fetch",
                    "Retry-After": "11",
                    "X-Rate-Limit-Account": "4:3:10,12:30:50",
                    "X-Rate-Limit-Account-State": "5:3:10,11:30:0",
                },
            )
        )
        with self.assertRaisesRegex(StateError, "MARKET_RATE_LIMITED") as first:
            market.run(LOOKUP)
        self.assertEqual(first.exception.detail["retryAfterSeconds"], 11)
        blocked = self.command("market", QUERY)
        error = json.loads(blocked.stderr)["error"]
        self.assertEqual(error["bucket"], "fetch")
        self.assertEqual(error["code"], "TRADE_COOLDOWN")
        self.assertGreater(error["retryAfterSeconds"], 0)
        self.assertEqual(len(self.calls), 1)

    def test_ledger_shares_policy_longest_window_and_penalty(self):
        with patch("poe2_trade_limits.time.time", return_value=1000) as clock:
            with locked_ledger(self.home) as ledger:
                shared = {"X-Rate-Limit-Policy": "shared"}
                ledger.observe("travel", 200, shared)
                ledger.observe(
                    "fetch",
                    200,
                    {
                        **shared,
                        "X-Rate-Limit-Rules": "ip, account",
                        "X-Rate-Limit-ip": "5:5:10",
                        "X-Rate-Limit-ip-State": "1:5:9",
                        "X-Rate-Limit-account": "2:4:10,5:15:20",
                        "X-Rate-Limit-account-State": "5:15:0,2:4:0",
                    },
                )
                self.assertEqual(ledger.remaining("travel"), 15)
                self.assertEqual(ledger.remaining("search"), 0)
                clock.return_value = 1015
                ledger.check("travel", "fetch")
                ledger.observe("search", 429, {})
                self.assertEqual(ledger.remaining("fetch"), 60)

    def test_concurrent_command_fails_without_waiting(self):
        with locked_ledger(self.home):
            busy = self.command("market", {"mode": "STATUS"})
            self.assertEqual(json.loads(busy.stderr)["error"]["code"], "TRADE_BUSY")
        self.assertEqual(self.command("market", {"mode": "STATUS"}).returncode, 0)

    def test_travel_consumes_private_ticket_with_one_post_and_no_lookup(self):
        quote = self.quote()
        self.assertNotIn(b"sensitive_", (self.home / "trade.sqlite3").read_bytes())
        self.calls.clear()
        self.responses.append(Reply({"success": True}))
        with patch("poe2_cookie_cdp.refresh") as refresh:
            result = travel.run(quote)
        refresh.assert_not_called()
        self.assertEqual(
            result, {"id": ID, "status": "ACKNOWLEDGED", "arrival": "UNVERIFIED"}
        )
        self.assertEqual([c[0] for c in self.calls], [("POST", "/api/trade2/whisper")])
        self.assertEqual(
            json.loads(self.calls[0][1]["body"]), {"token": "sensitive_action"}
        )
        headers = {k.lower(): v for k, v in self.calls[0][1]["headers"].items()}
        self.assertEqual(headers["x-requested-with"], "XMLHttpRequest")
        self.assertEqual(
            headers["referer"],
            "https://www.pathofexile.com/trade2/search/poe2/Example%20League/sample",
        )
        replay = self.command("travel", quote)
        self.assertEqual(
            json.loads(replay.stderr)["error"]["code"], "TRAVEL_UNAVAILABLE"
        )

    def test_an_identical_lookup_cannot_restore_a_consumed_reference(self):
        first = self.quote()
        self.responses.append(Reply({"success": True}))
        self.assertEqual(travel.run(first)["status"], "ACKNOWLEDGED")
        second = self.quote()
        self.assertNotEqual(first["fingerprint"], second["fingerprint"])
        self.calls.clear()
        with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
            travel.run(first)
        self.assertFalse(self.calls)
        self.responses.append(Reply({"success": True}))
        self.assertEqual(travel.run(second)["status"], "ACKNOWLEDGED")
        self.assertEqual(len(self.calls), 1)

    def test_travel_batch_selects_issued_hideout_only(self):
        other = listing(OTHER)
        del other["listing"]["hideout_token"]
        self.responses.extend(
            [
                Reply({"id": "sample", "total": 2, "result": [ID, OTHER]}),
                Reply({"result": [other, listing()]}),
                Reply({"success": True}),
            ]
        )
        first, second = market.run(QUERY)["listings"]
        self.assertNotIn("travelRef", second)
        self.calls.clear()
        self.assertEqual(travel.run(first["travelRef"])["status"], "ACKNOWLEDGED")
        self.assertEqual(len(self.calls), 1)
        self.assertEqual(
            json.loads(self.calls[0][1]["body"]), {"token": "sensitive_action"}
        )

    def test_uncertain_delivery_and_rejection_never_retry(self):
        for reply, status in [
            (TimeoutError("sensitive_body"), "DELIVERY_UNKNOWN"),
            (Reply(b"unexpected"), "DELIVERY_UNKNOWN"),
            (Reply({}), "DELIVERY_UNKNOWN"),
            (Reply({"error": {"message": "sensitive_error"}}), "REJECTED"),
            (Reply({"success": False}), "REJECTED"),
            (Reply(status=403, **{"cf-mitigated": "challenge"}), "REJECTED"),
        ]:
            quote = self.quote()
            self.responses.append(reply)
            before = len(self.calls)
            outcome = travel.run(quote)
            self.assertEqual(outcome["status"], status)
            self.assertNotIn("sensitive_", json.dumps(outcome))
            with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
                travel.run(quote)
            self.assertEqual(len(self.calls), before + 1)

    def test_hot_listing_uses_same_token_and_one_signed_continuation(self):
        challenge = -1234567890123
        quote = self.quote()
        self.calls.clear()
        self.responses.extend(
            [Reply({"success": False, "continue": challenge}), Reply({"success": True})]
        )
        with patch("poe2_cookie_cdp.refresh") as refresh:
            outcome = travel.run(quote)
        refresh.assert_not_called()
        self.assertEqual(outcome["status"], "ACKNOWLEDGED")
        self.assertEqual(
            [c[0] for c in self.calls], [("POST", "/api/trade2/whisper")] * 2
        )
        self.assertEqual(
            [json.loads(c[1]["body"]) for c in self.calls],
            [
                {"token": "sensitive_action"},
                {"token": "sensitive_action", "continue": challenge},
            ],
        )
        self.assertEqual(self.calls[0][1]["headers"], self.calls[1][1]["headers"])
        self.assertNotIn(str(challenge), json.dumps(outcome))
        with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
            travel.run(quote)

    def test_ambiguous_prompt_never_dispatches_second_post(self):
        for body in [
            *[
                {"success": False, "continue": x}
                for x in (True, None, 0, 1.25, "7", 2**53, -(2**53))
            ],
            {"success": False, "continue": -7, "error": {}},
            {"success": True, "continue": -7},
            {"continue": -7},
        ]:
            quote = self.quote()
            self.calls.clear()
            self.responses.append(Reply(body))
            self.assertNotEqual(travel.run(quote)["status"], "ACKNOWLEDGED")
            self.assertEqual(len(self.calls), 1)

    def test_continuation_cannot_loop_or_retry_on_failure(self):
        for end, status, code in [
            (Reply({"success": False, "continue": 13}), "REJECTED", "TRAVEL_IN_DEMAND"),
            (TimeoutError(), "DELIVERY_UNKNOWN", "MARKET_TIMEOUT"),
            (Reply(status=404), "REJECTED", "MARKET_HTTP_ERROR"),
        ]:
            quote = self.quote()
            self.calls.clear()
            self.responses.extend([Reply({"success": False, "continue": 7}), end])
            result = travel.run(quote)
            self.assertEqual(result["status"], status)
            self.assertEqual(result["error"]["code"], code)
            self.assertEqual(len(self.calls), 2)

    def test_code_one_invalidates_all_references_for_one_listing(self):
        first, second = self.quote(), self.quote()
        self.calls.clear()
        self.responses.append(Reply({"error": {"code": 1}}, status=404))
        self.assertTrue(travel.run(first)["error"]["listingInvalidated"])
        with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
            travel.run(second)
        self.assertEqual(len(self.calls), 1)

    def test_travel_404_preserves_only_bounded_diagnostics_without_retry(self):
        for data, mime, expected in [
            (
                {"error": {"code": 1, "message": "Token expired."}},
                "application/json",
                {
                    "responseKind": "apiError",
                    "apiCode": 1,
                    "reason": "TOKEN_EXPIRED",
                    "listingInvalidated": True,
                },
            ),
            (
                {"error": {"code": 2, "message": "sensitive_action"}},
                "application/json",
                {"responseKind": "apiError", "apiCode": 2},
            ),
            (b"sensitive_body", "text/html", {"responseKind": "html"}),
            (b"{", "application/json", {"responseKind": "unreadable"}),
            (b"x" * 16385, "application/json", {"responseKind": "oversized"}),
        ]:
            quote = self.quote()
            self.responses.append(Reply(data, status=404, **{"Content-Type": mime}))
            self.calls.clear()
            result = travel.run(quote)
            self.assertEqual(result["status"], "REJECTED")
            self.assertEqual(
                result["error"],
                {
                    "code": "MARKET_HTTP_ERROR",
                    "httpStatus": 404,
                    "bucket": "travel",
                    "declaredTtlSeconds": None,
                    **expected,
                },
            )
            self.assertEqual(len(self.calls), 1)
            self.assertNotIn("sensitive_", json.dumps(result))

    def test_travel_404_reports_declared_ttl_at_dispatch(self):
        import base64
        import time

        row = listing()
        body = json.dumps({"exp": int(time.time()) + 60}).encode()
        token = base64.urlsafe_b64encode(body).decode().rstrip("=")
        row["listing"]["hideout_token"] = f"header.{token}.signature"
        self.responses.extend([Reply({"result": [row]}), Reply(status=404)])
        quote = market.run(LOOKUP)["listings"][0]["travelRef"]
        result = travel.run(quote)
        self.assertIn(result["error"]["declaredTtlSeconds"], range(55, 61))
        self.assertNotIn(token, json.dumps(result))

    def test_travel_never_refreshes_or_reposts_on_401(self):
        quote = self.quote()
        self.responses.append(Reply(status=401))
        self.calls.clear()
        with patch("poe2_cookie_cdp.refresh") as refresh:
            result = travel.run(quote)
            with self.assertRaisesRegex(StateError, "MARKET_AUTH_REQUIRED"):
                travel.run(quote)
            refresh.assert_not_called()
        self.assertEqual(result["status"], "REJECTED")
        self.assertEqual(result["error"]["httpStatus"], 401)
        self.assertEqual([c[0][0] for c in self.calls], ["POST"])

    def test_travel_cannot_inject_rebind_or_revive_a_ticket(self):
        quote = self.quote()
        self.calls.clear()
        for invalid in [
            {"mode": "PREVIEW", "quote": quote},
            {"mode": "APPLY", "quote": quote},
            {**quote, "token": "override"},
            {**quote, "id": OTHER},
            {**quote, "searchId": "other"},
            {**quote, "fee": True},
            {**quote, "fee": 0},
            {**quote, "price": {**quote["price"], "amount": 2}},
        ]:
            with self.assertRaises(StateError):
                travel.run(invalid)
        self.env_file.unlink()
        with patch("poe2_cookie_cdp.refresh") as refresh:
            with self.assertRaisesRegex(StateError, "TRADE_SESSION_MISSING"):
                travel.run(quote)
            refresh.assert_not_called()
        self.issue("sensitive_session_2")
        with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
            travel.run(quote)
        self.assertFalse(self.calls)

    def test_expiry_tampering_and_cooldown_end_locally(self):
        quote = self.quote()
        with patch("poe2_trade_limits.time.time", return_value=10**10):
            with self.assertRaisesRegex(StateError, "TRAVEL_EXPIRED"):
                travel.run(quote)
        quote = self.quote()
        with locked_ledger(self.home) as ledger:
            ledger.db.execute("UPDATE hideouts SET ticket = zeroblob(64)")
        with self.assertRaisesRegex(StateError, "TRAVEL_UNAVAILABLE"):
            travel.run(quote)
        quote = self.quote()
        with locked_ledger(self.home) as ledger:
            ledger.observe("travel", 429, {"Retry-After": "11"})
        with self.assertRaisesRegex(StateError, "TRADE_COOLDOWN"):
            travel.run(quote)
        self.assertTrue(all(call[0][0] == "GET" for call in self.calls))


class CookieTests(unittest.TestCase):
    def test_pick_cookie_ignores_other_realm_and_prefers_specific_domain(self):
        cookies = [
            {"name": "POESESSID", "value": "wrong_realm", "domain": ".pathofexile2.com", "path": "/"},
            {"name": "POESESSID", "value": "shared", "domain": ".pathofexile.com", "path": "/"},
            {"name": "POESESSID", "value": "specific", "domain": "www.pathofexile.com", "path": "/"},
            {"name": "cf_clearance", "value": "clearance", "domain": ".pathofexile.com", "path": "/"},
        ]
        self.assertEqual(cookie_cdp.pick_cookie(cookies, "POESESSID"), "specific")
        self.assertEqual(cookie_cdp.pick_cookie(cookies, "cf_clearance"), "clearance")
        self.assertEqual(cookie_cdp.pick_cookie(cookies, "missing"), "")

    def test_update_dotenv_preserves_other_keys_and_sets_private_mode(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / ".env"
            path.write_text("# local\nOTHER=keep\n", encoding="utf-8")
            header = "POESESSID=abc123; cf_clearance=cf-456"
            cookie_cdp._update_dotenv(
                path,
                {
                    "POESESSID": "abc123",
                    "POE_CF_CLEARANCE": "cf-456",
                    "POE_COOKIE": header,
                },
            )
            text = path.read_text(encoding="utf-8")
            self.assertIn("# local\n", text)
            self.assertIn("OTHER=keep\n", text)
            self.assertIn('POE_COOKIE="POESESSID=abc123; cf_clearance=cf-456"\n', text)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            with patch.dict(
                os.environ,
                {"POE_COOKIE": "", "POESESSID": "", "POE_CF_CLEARANCE": ""},
            ):
                session = TradeSession(path)
                self.assertEqual(session.header, header)
