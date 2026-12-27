"""Offline checks. The saved guide check only reads a profile explicitly supplied for testing."""

import copy
import hashlib
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
WORKSPACE = ROOT / "Rules/PathOfExileSteam.exe"
sys.path[:0] = [
    str(WORKSPACE / "Tools"),
    str(WORKSPACE / "Skills/poe2-player-profile/scripts"),
    str(WORKSPACE / "Skills/poe2-build-progress/scripts"),
    str(WORKSPACE / "Skills/poe2-skill-links/scripts"),
]
import poe2_ggg as ggg  # noqa: E402
import poe2_build_progress as progress  # noqa: E402
import poe2_offline as offline  # noqa: E402
import poe2_player_state as player  # noqa: E402
from poe2_evidence import read_input  # noqa: E402
from poe2_skill_links import link  # noqa: E402

START = "2026-01-01T00:00:01.1234567Z"
END = "2026-01-01T00:00:02Z"
SUBJECT = {
    "accountBinding": "binding",
    "realm": "poe2",
    "league": "Example",
    "characterRef": "example",
}


def skill(name, *supports):
    return {
        "typeLine": name,
        "sockets": [{"type": "gem"}] * 2,
        "socketedItems": [
            {"typeLine": s, "socket": i, "support": True}
            for i, s in enumerate(supports)
        ],
    }


def campaign_fixture():
    """The old one-off campaign checklist is regression data only."""
    arrow, rod, support = "Lightning Arrow", "Lightning Rod", "Elemental Armament I"
    return {
        "observedAt": START,
        "maxLevel": 13,
        "gearSlots": ["Weapon", "Offhand"],
        "skills": [
            dict(skill=arrow, support="Innervate", gemLevel=1),
            dict(skill=arrow, support=support, gemLevel=1, capacity="strength"),
            dict(skill=rod, support="Concentrated Area", gemLevel=1),
            dict(
                skill=rod,
                support=support,
                gemLevel=1,
                capacity="strength",
                swapFrom=arrow,
            ),
            dict(
                skill="Frost Bomb",
                gemLevel=1,
                minAttributes={"intelligence": 4},
                requiresSkills=[arrow, rod],
            ),
        ],
    }


class ItemCoverageTests(unittest.TestCase):
    def test_large_stash_round_trip_only(self):
        with tempfile.TemporaryDirectory() as folder:
            data = {"description": "a" * (2 << 20)}
            for name in ("stash.json", "poe_stash.json"):
                path = Path(folder) / name
                offline.save_json(path, data)
                self.assertEqual(offline.read_json(path), data)
                self.assertEqual(offline.json_limit(path), 32 << 20)
            other = Path(folder) / "snapshot.json"
            with self.assertRaisesRegex(Exception, "STATE_INPUT_TOO_LARGE"):
                offline.save_json(other, data)
            other.write_bytes(path.read_bytes())
            with self.assertRaisesRegex(Exception, "STATE_INPUT_TOO_LARGE"):
                offline.read_json(other)


    def test_detailed_legacy_and_unresolved_are_distinct(self):
        item = dict(name="Example", sections=[[], ["品質: +10%"]], fingerprint="a" * 64)
        tabs = [
            dict(index=1, result="PARTIAL", unresolved=[{"row": 4}],
                 items=[dict(item, row=1), dict(item, row=2), {"name": "Legacy"}]),
            dict(index=2, result="IMAGE", items=None),
            dict(index=3, result="COMPLETE", items=[{"name": "Legacy"}]),
        ]
        self.assertEqual(offline.item_coverage({"tabs": tabs}), [
            dict(index=1, result="PARTIAL", identified=3, detailed=2, headerOnly=1),
            dict(index=3, result="COMPLETE", identified=1, detailed=0, headerOnly=1),
        ])


@unittest.skipUnless(
    os.environ.get("POE2_TEST_PROFILE"), "requires a private saved snapshot and guide"
)
class SavedGuideTests(unittest.TestCase):
    def test_real_gem_coverage_keeps_the_footer_separate(self):
        folder = Path(os.environ["POE2_TEST_PROFILE"]).resolve()
        self.assertFalse(folder.is_relative_to(ROOT))
        stash = offline.read_json(folder / "data/poe_stash.json")
        tabs = [tab for tab in stash["tabs"] if tab["layout"] == "GEMS_VISIBLE"]
        if not tabs:
            self.skipTest("no gem tab in this snapshot")
        pages = offline.gem_coverage(stash)
        self.assertEqual(len(pages), len(tabs))
        for page, tab in zip(pages, tabs):
            total = tab["reportedCount"]
            self.assertEqual(page["reportedCount"], total)
            self.assertEqual(page["identified"], len(tab["items"]))
            if total is None or total < page["identified"]:
                self.assertIsNone(page["unidentified"])
            else:
                self.assertEqual(page["identified"] + page["unidentified"], total)
            if total != page["identified"]:
                self.assertEqual(page["result"], "PARTIAL")
                with self.assertRaisesRegex(offline.StateError, "SNAPSHOT_GEM_COUNTS"):
                    offline.gem_coverage({"tabs": [dict(tab, result="COMPLETE")]})

    def test_saved_ggg_export_is_reusable_without_a_login(self):
        folder = Path(os.environ["POE2_TEST_PROFILE"]).resolve()
        self.assertFalse(folder.is_relative_to(ROOT))
        path = folder / "data/poe_profile.json"
        if not path.exists():
            self.skipTest("no saved GGG export")
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        export = offline.read_json(path)
        self.assertTrue(ggg.scrub(export) == export)
        with (
            patch.object(ggg, "request", side_effect=AssertionError),
            patch.object(ggg, "consent", side_effect=AssertionError),
        ):
            state = offline.compose(export)
        self.assertTrue(state["character"]["name"] == folder.name)
        self.assertEqual(state["profile"]["source"], "ggg.character")
        for key in ("skills", "equipment"):
            self.assertTrue(state[key] == export["profile"]["sections"][key])
        if "passives" in export["profile"]:
            self.assertTrue(state["passives"] == export["profile"]["passives"])

    def test_reimport_real_guide_and_resume_offline(self):
        folder = Path(os.environ["POE2_TEST_PROFILE"]).resolve()
        self.assertFalse(folder.is_relative_to(ROOT))
        snapshot = offline.read_json(folder / "snapshot.json")
        guide = offline.read_json(folder / "build.json")
        origin = (folder / guide["metadata"]["source_file"]).resolve()
        self.assertTrue(origin.is_relative_to(folder / "GuideReport"))
        source = offline.read_json(origin)
        self.assertEqual(snapshot["character"]["name"], folder.name)
        stash = offline.read_json(folder / "data/poe_stash.json")
        self.assertTrue(
            stash == offline.read_json(Path(snapshot["stash"]["json_path"]))
        )
        for image in (snapshot["characterImage"], stash["currencyImage"]):
            if image:
                self.assertEqual(image["invocationId"], stash["invocationId"])
                digest = hashlib.sha256(Path(image["image_path"]).read_bytes())
                self.assertEqual(digest.hexdigest(), image["sha256"])

        with tempfile.TemporaryDirectory() as temp:
            env = {**os.environ, "XDG_STATE_HOME": temp}
            dest = Path(temp) / "windowsagent/poe2/userProfile" / folder.name
            dest.parent.mkdir(parents=True, mode=0o700)
            dest.mkdir(mode=0o700)
            offline.save_json(dest / "snapshot.json", snapshot)

            def invoke(data):
                output = subprocess.check_output(
                    [str(WORKSPACE / "Tools/harness.sh"), "build-progress"],
                    input=json.dumps(data),
                    text=True,
                    env=env,
                )
                return json.loads(output)["build"]["guide"]

            imported = invoke(
                {**snapshot, "guideSource": source, "notes": guide["notes"]}
            )
            self.assertTrue(imported == invoke(snapshot) == guide)
            tree = imported["passive_tree"]
            self.assertEqual(tree["active_spec"]["id"], source["activeId"])
            specs = {v["id"]: v for v in [tree["active_spec"], *tree["other_specs"]]}
            for variant in source["values"]:
                spec = specs[variant["id"]]
                nodes = []
                for branch, key in (
                    ("mainTree", "main"),
                    ("set1Tree", "weapon_set_1"),
                    ("set2Tree", "weapon_set_2"),
                    ("ascendancyTree", "ascendancy"),
                ):
                    slugs = variant["passiveTree"][branch]["selectedSlugs"] or []
                    ids = spec["node_groups"][key]
                    self.assertEqual(slugs, [f"node-{i}" for i in ids])
                    nodes.extend(ids)
                self.assertEqual(spec["allocated_node_ids"], list(dict.fromkeys(nodes)))
                self.assertEqual(spec["allocated_node_count"], len(set(nodes)))


class Exports:
    def __init__(self):
        self.char = {
            "name": "Example",
            "league": "Example",
            "class": "Ranger",
            "level": 8,
            "characterRef": "example",
        }
        self.roster = [self.char]
        self.skills = {
            "coverage": "returned",
            "items": [
                skill("Lightning Arrow", "Innervate", "Elemental Armament I"),
                skill("Lightning Rod", "Concentrated Area"),
            ],
        }
        self.gear = {
            "coverage": "returned",
            "items": [
                {"inventoryId": "Weapon", "rarity": "Magic"},
                {"inventoryId": "Offhand", "rarity": "Rare"},
            ],
        }
        self.time = "2026-01-01T00:01:00Z"
        self.binding = "binding"

    def evidence(self):
        return {
            "roster": {
                "source": "fixture.roster",
                "characters": self.roster,
                "accountBinding": "binding",
                "realm": "poe2",
                "requestId": "roster",
            },
            "profile": {
                "source": "fixture.character",
                "fetchedAt": self.time,
                "accountBinding": self.binding,
                "character": self.char,
                "sections": {"skills": self.skills, "equipment": self.gear},
                "realm": "poe2",
                "requestId": "profile",
            },
        }


def report(kind="stash", layout="GEMS_FIRST_ROW", mode="COPY"):
    widths, n = player.LAYOUTS[kind][layout]
    cells = [
        {"row": i, "column": j, "state": "EMPTY"}
        for i, width in enumerate(widths, 1)
        for j in range(1, width + 1)
    ]
    cells[0]["state"] = "OCCUPIED"
    if mode == "COPY":
        cells[0].update(
            copy="FRESH",
            itemClass="未切割的技能寶石",
            name="未切割的技能寶石（等級 1）",
            rarity="通貨",
        )
    output = {
        "source": "resident-wgc",
        "schemaVersion": 1,
        "processId": 7,
        "layout": layout,
        "result": "COMPLETE",
        "mode": mode,
        "cells": cells,
        "times": [START] * n,
        "verifiedTimes": [END] * n,
        "occupied": 1,
        "copied": int(mode == "COPY"),
        "unknown": 0,
        "empty": len(cells) - 1,
    }
    return {
        "invocationId": "act_" + "a" * 32,
        "runtime": "windows-streaming-action-v1",
        "ruleId": "PathOfExileSteam.exe",
        "actionId": "poe2/" + kind + "-scan",
        "state": "COMPLETED",
        "output": output,
    }


class GGGResponseTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.path = Path(folder.name) / "profile-cooldown.json"
        clock = patch.object(ggg.time, "time", return_value=1000)
        self.now = clock.start()
        self.addCleanup(clock.stop)

    def response(self, status, headers, body=b""):
        response = io.BytesIO(body)
        response.status = status
        response.headers = ggg.http.client.HTTPMessage()
        for name, value in headers.items():
            response.headers[name] = value
        response.getheader = response.headers.get
        return response

    def failure(self, response, endpoint="roster"):
        with self.assertRaises(ggg.StateError) as caught:
            ggg.observe_response(response, endpoint, self.path)
        return caught.exception.detail

    def test_challenge_and_gateway_do_not_disclose_body(self):
        for status in (403, 502):
            headers = {
                "Content-Type": "text/html; charset=UTF-8",
                "CF-Ray": "abcdef1234567890-TPE",
                "Set-Cookie": "secret",
            }
            if status == 403:
                headers["cf-mitigated"] = "challenge"
            error = self.failure(self.response(status, headers, b"secret"))
            self.assertEqual(error["code"], f"GGG_HTTP_{status}")
            self.assertEqual(error["cfRay"], headers["CF-Ray"])
            self.assertEqual(error.get("cfMitigated"), headers.get("cf-mitigated"))
            self.assertNotIn("secret", json.dumps(error))

    def test_api_error_and_oauth_error(self):
        headers = {"Content-Type": "application/json; charset=utf-8"}
        error = self.failure(
            self.response(403, headers, b'{"error":{"code":6,"message":"secret"}}')
        )
        self.assertEqual(error["gggCode"], 6)
        self.assertNotIn("secret", json.dumps(error))
        error = self.failure(
            self.response(400, headers, b'{"error":"invalid_grant"}'), "token"
        )
        self.assertEqual(error["code"], "GGG_INVALID_GRANT")
        self.assertEqual(
            self.failure(self.response(403, headers, b"{"))["code"], "GGG_HTTP_403"
        )

    def test_success_blocks_next_request_until_longest_window_expires(self):
        response = self.response(
            200,
            {
                "X-Rate-Limit-Rules": "client, ip",
                "X-Rate-Limit-Client": "2:5:20,10:60:90",
                "X-Rate-Limit-Client-State": "9:60:0,2:5:0",
                "X-Rate-Limit-IP-State": "1:10:12",
            },
        )
        ggg.observe_response(response, "roster", self.path)
        self.assertEqual(self.path.stat().st_mode & 0o077, 0)
        self.now.return_value = 1003
        with patch.object(ggg.http.client, "HTTPSConnection") as connect:
            with self.assertRaises(ggg.StateError) as caught:
                ggg.request(
                    {"limit_path": self.path}, ggg.ROSTER + "/sample", access="fixture"
                )
            connect.assert_not_called()
        self.assertEqual(
            caught.exception.detail, {"code": "GGG_COOLDOWN", "retryAfterSeconds": 9}
        )
        self.now.return_value = 1012
        ggg.check_limit(self.path)

    def test_retry_after_and_penalty(self):
        for value, wait in (("invalid", 60), ("21", 21), ("2", 15)):
            error = self.failure(
                self.response(
                    429,
                    {
                        "Retry-After": value,
                        "X-Rate-Limit-Policy": "characters",
                        "X-Rate-Limit-Rules": "account",
                        "X-Rate-Limit-Account-State": "2:5:15",
                    },
                )
            )
            self.assertEqual(error["code"], "GGG_RATE_LIMITED")
            self.assertEqual(error["rateLimitPolicy"], "characters")
            self.assertEqual(error["retryAfterSeconds"], wait)


class GGGAccessTests(unittest.TestCase):
    def test_read_without_a_grant_cannot_launch_consent(self):
        from unittest.mock import Mock

        store = Mock()
        store.get_password.return_value = None
        with (
            patch.object(ggg, "consent", side_effect=AssertionError),
            patch.object(ggg, "request", side_effect=AssertionError),
        ):
            session = ggg.Session({"clientId": "unconfigured"}, store)
            self.assertFalse(session.status()["accessValid"])
            self.assertFalse(session.status()["refreshAvailable"])
            with self.assertRaisesRegex(offline.StateError, "GGG_AUTH_REQUIRED"):
                session.read(ggg.ROSTER)
            store.set_password.assert_not_called()

    def test_invalid_profile_input_never_touches_a_grant(self):
        with patch.object(ggg, "registration", side_effect=AssertionError):
            for data in (
                {},
                {"mode": "AUTHORIZE", "name": ""},
                {"name": ".."},
                {"mode": "REFRESH"},
            ):
                with self.assertRaises(offline.StateError):
                    ggg.run(data)


class PlayerStateTests(unittest.TestCase):
    def test_nested_skill_needs_evidence_under_the_right_parent(self):
        step = {"skill": "Archer", "socketedActive": "Shot"}
        child = {"typeLine": "Shot", "support": True}
        parent = {"typeLine": "Archer", "socketedItems": [child]}
        self.assertEqual(progress.status([child], step), "skill-not-listed")
        self.assertEqual(progress.status([parent], step), "links-unknown")
        child["support"] = False
        self.assertEqual(progress.status([parent], step), "linked")

    def test_harness_requires_an_explicit_character_before_connecting(self):
        with tempfile.TemporaryDirectory() as tmp:
            config = Path(tmp) / "pc.env"
            config.write_text("WINDOWS_AGENT_HOST=127.0.0.1\n")
            result = subprocess.run(
                [str(WORKSPACE / "Tools/harness.sh"), "player-state"],
                cwd=tmp,
                env={
                    **os.environ,
                    "WINDOWS_AGENT_PC_ENV": str(config),
                    "XDG_STATE_HOME": tmp,
                },
                text=True,
                capture_output=True,
                input='{"selector":{}}',
                timeout=10,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(
                json.loads(result.stderr), {"error": {"code": "INVALID_SELECTOR"}}
            )
            self.assertFalse((Path(tmp) / "windowsagent").exists())

    def setUp(self):
        self.exports = Exports()
        self.scan = report()
        self.screen = {
            "captureId": "cap_stats",
            "capturedAt": END,
            "processId": 7,
            "intelligence": 4,
            "strengthCapacity": {"used": 1, "limit": 1},
        }
        identity = {
            "name": "Example",
            "level": 8,
            "league": "Example",
            "captureId": "cap_identity",
            "processId": 7,
            "capturedAt": START,
        }
        self.obs = {
            "subject": SUBJECT.copy(),
            "processId": 7,
            "identity": identity,
            "scans": [self.scan],
            "screens": [self.screen],
        }
        self.request = {
            "selector": {"class": "Ranger"},
            "build": "working-profile",
            "observation": self.obs,
        }
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        env = patch.dict(os.environ, {"XDG_STATE_HOME": home.name})
        env.start()
        self.addCleanup(env.stop)
        offline.compose(
            {
                **self.exports.evidence(),
                "selector": self.request["selector"],
                "build": campaign_fixture(),
            },
            "build-progress",
        )

    def state(self):
        return offline.compose({**self.request, **self.exports.evidence()})

    def test_profile_identity_comes_from_evidence(self):
        for name in ("", "../escape", "a/b", "a\\b"):
            with self.assertRaisesRegex(player.StateError, "INVALID_CHARACTER_NAME"):
                offline.compose({"name": name}, "build-progress")
        self.request.pop("observation")
        self.request["selector"] = {"characterRef": "example"}
        self.exports.char.update({"class": "Monk", "level": 42, "name": "Second"})
        self.assertIsNone(self.state()["build"]["guide"])
        self.exports.char["name"] = "Example"
        self.assertEqual(self.state()["build"]["guide"], campaign_fixture())

    def test_profile_has_no_guide_or_implicit_recommendations(self):
        request = {**self.request, **self.exports.evidence()}
        original = copy.deepcopy(request)
        with self.assertRaisesRegex(player.StateError, "INVALID_STATE_INPUT"):
            player.compose(request)
        combined = offline.compose(request)
        self.assertEqual(request, original)
        self.assertEqual(combined.pop("build")["guide"], campaign_fixture())
        request.pop("build")
        self.assertEqual(player.compose(request), combined)
        self.assertEqual(offline.compose(request), combined)
        self.assertNotIn("build", combined)

    def test_only_an_explicit_working_profile_enables_progress(self):
        request = {**self.request, **self.exports.evidence()}
        for build in ("working-profile", "ice-shot-act1", "another-guide"):
            with self.subTest(build=build):
                run = subprocess.run(
                    [str(WORKSPACE / "Tools/harness.sh"), "player-state"],
                    cwd=ROOT.parent,
                    input=json.dumps({**request, "build": build}),
                    env={**os.environ, "WINDOWS_AGENT_PC_ENV": "/nonexistent"},
                    text=True,
                    capture_output=True,
                    timeout=10,
                )
                if build == "working-profile":
                    self.assertEqual(run.returncode, 0, run.stderr)
                    self.assertEqual(json.loads(run.stdout), self.state())
                else:
                    self.assertNotEqual(run.returncode, 0)
                    self.assertEqual(
                        json.loads(run.stderr)["error"]["code"], "UNSUPPORTED_BUILD"
                    )
                    self.assertFalse(run.stdout)

    def test_link_evidence_does_not_require_a_guide(self):
        main = skill("Example", "A")
        self.assertEqual(link([main], "Example", "A"), "linked")
        self.assertEqual(link([main], "Example", "B"), "not-linked")
        self.assertEqual(link([main, main], "Example", "A"), "ambiguous-skill")
        for index in (True, 0.0, None, -1, 2):
            main["socketedItems"][0]["socket"] = index
            self.assertEqual(link([main], "Example", "B"), "socket-evidence-needed")
        del main["socketedItems"]
        self.assertEqual(link([main], "Example", "A"), "links-unknown")

    def test_exports_required_and_no_pc_configuration_needed(self):
        with self.assertRaisesRegex(player.StateError, "CHARACTER_EXPORT_REQUIRED"):
            offline.compose(self.request)
        example = (
            ROOT
            / "Rules/PathOfExileSteam.exe/Skills/poe2-player-profile/references/evidence.json"
        )
        result = subprocess.check_output(
            [str(ROOT / "Rules/PathOfExileSteam.exe/Tools/harness.sh"), "player-state"],
            env={**os.environ, "WINDOWS_AGENT_PC_ENV": "/nonexistent"},
            text=True,
            input=example.read_text(),
        )
        self.assertEqual(
            json.loads(result)["profile"]["profileRequestId"], "example-profile"
        )

    def test_link_priority_and_observed_capacity(self):
        plan = self.state()["build"]
        self.assertEqual(self.state()["profile"]["source"], "fixture.character")
        self.assertEqual(plan["next"]["skill"], "Frost Bomb")
        self.assertEqual(plan["bossOption"]["to"], "Lightning Rod")
        self.assertIn("strength-capacity-full", plan["candidates"][0]["checks"])
        self.assertEqual(
            plan["candidates"][0]["material"]["availability"], "unconfirmed"
        )
        self.screen["strengthCapacity"]["limit"] = 2
        self.screen["uncut"] = {"kind": "support", "level": 1, "location": "inventory"}
        next_step = self.state()["build"]["next"]
        self.assertEqual(
            (next_step["skill"], next_step["support"]),
            ("Lightning Rod", "Elemental Armament I"),
        )

    def test_missing_evidence_is_not_empty(self):
        del self.request["observation"]
        state = self.state()
        self.assertIsNone(state["inventory"])
        self.assertEqual(state["stash"], [])
        self.assertIsNone(state["build"]["next"])
        self.exports.skills = {"coverage": "unknown"}
        self.assertEqual(self.state()["build"]["status"], "skills-unknown")

    def test_no_swap_for_unverified_links_or_full_slots(self):
        for children in [
            None,
            [{"typeLine": "Example"}],
            skill("X", "A", "B")["socketedItems"],
        ]:
            self.exports.skills["items"][1]["socketedItems"] = children
            self.assertNotIn("bossOption", self.state()["build"])

    def test_no_recommendation_for_wrong_stage_or_existing_skill(self):
        self.exports.skills["items"].append(skill("Frost Bomb"))
        self.assertIsNone(self.state()["build"]["next"])
        self.exports.char["level"] = self.obs["identity"]["level"] = 14
        self.assertEqual(self.state()["build"]["status"], "outside-stage")

    def test_grid_partial_and_stale(self):
        for kind, layouts in player.LAYOUTS.items():
            for layout in layouts:
                self.obs["scans"] = [report(kind, layout, "GRID")]
                self.assertIsNone(self.state()["build"]["next"])
        self.obs["scans"] = [self.scan]
        out = self.scan["output"]
        out["cells"][1]["state"] = "UNKNOWN"
        out.update(unknown=1, empty=10, result="PARTIAL")
        self.assertEqual(self.state()["stash"][0]["coverage"], "PARTIAL")
        self.exports.time = "2026-01-01T00:12:00Z"
        self.assertEqual(self.state()["stash"][0]["freshness"], "stale")
        self.assertIsNone(self.state()["build"]["next"])

    def test_currency_counts_only_explicit_stacks(self):
        r = report("stash", "CURRENCY")
        self.obs["scans"] = [r]
        cell = r["output"]["cells"][0]
        cell.update(
            itemClass="Stackable Currency",
            name="Orb of Augmentation",
            stackSize=3,
            stackLimit=40,
        )
        gear = self.state()["build"]["equipment"]["checks"]
        self.assertEqual(gear[0]["material"]["evidence"][0]["stackSize"], 3)
        self.assertEqual(gear[1]["status"], "skip-basic-currency")
        cell["stackSize"] = 41
        with self.assertRaisesRegex(player.StateError, "INVALID_STACK"):
            self.state()

    def test_stash_frame_batches_keep_their_real_capture_order(self):
        for layout in player.LAYOUTS["stash"]:
            with self.subTest(layout=layout):
                r = report("stash", layout)
                self.obs["scans"] = [r]
                self.state()  # Archived per-strip result.
                out = r["output"]
                out["schemaVersion"] = 2
                with self.assertRaisesRegex(player.StateError, "INVALID_SWEEP"):
                    self.state()
                out["times"] = [START]
                out["verifiedTimes"] = [END]
                if layout == "QUAD":
                    out["times"].append("2026-01-01T00:00:01.5Z")
                    out["verifiedTimes"].insert(0, "2026-01-01T00:00:01.8Z")
                    self.state()
                    out["times"].reverse()
                    with self.assertRaisesRegex(player.StateError, "INVALID_SWEEP"):
                        self.state()
                    out["times"].reverse()
                self.state()
                out["verifiedTimes"][0] = START
                with self.assertRaisesRegex(player.StateError, "INVALID_SWEEP"):
                    self.state()

    def test_two_cells_do_not_prove_two_items(self):
        r = report("inventory", "KEYBOARD")
        self.obs["scans"] = [r]
        out = r["output"]
        out["cells"][0].update(name="Example", itemClass="Quest Item")
        out["cells"][1] = dict(out["cells"][0], column=2)
        out.update(occupied=2, empty=58, copied=2)
        block = self.state()["inventory"]
        self.assertEqual(len(block["observations"]), 2)
        self.assertTrue(all("stackSize" not in c for c in block["observations"]))
        self.assertNotIn("itemCount", block)

    def test_fail_closed(self):
        for key, value in (
            ("state", "FAILED"),
            ("ruleId", "Other.exe"),
            ("runtime", "other"),
            ("invocationId", "bad"),
        ):
            self.obs["scans"] = [dict(self.scan, **{key: value})]
            with self.assertRaises(player.StateError):
                self.state()
        for key, value in (
            ("processId", 4),
            ("source", "cached"),
            ("mode", "other"),
            ("copied", 2),
            ("verifiedTimes", [START] * 2),
        ):
            self.obs["scans"] = [
                dict(self.scan, output=dict(self.scan["output"], **{key: value}))
            ]
            with self.assertRaises(player.StateError):
                self.state()
        self.obs["scans"] = [self.scan, copy.deepcopy(self.scan)]
        with self.assertRaisesRegex(player.StateError, "DUPLICATE_SCAN_SCOPE"):
            self.state()

    def test_identity_checks(self):
        self.exports.roster.append(self.exports.char.copy())
        with self.assertRaisesRegex(player.StateError, "AMBIGUOUS_CHARACTER"):
            self.state()
        self.exports.roster.pop()
        self.obs["identity"]["name"] = "Different"
        with self.assertRaisesRegex(player.StateError, "SCREEN_CHARACTER_MISMATCH"):
            self.state()
        self.obs["identity"]["name"] = "Example"
        self.exports.binding = "other"
        with self.assertRaisesRegex(player.StateError, "SUBJECT_MISMATCH"):
            self.state()

    def test_stale_or_wrong_gem_and_stats(self):
        self.screen["intelligence"] = 3
        self.assertIsNone(self.state()["build"]["next"])
        self.screen["intelligence"] = 5
        self.scan["output"]["cells"][0]["name"] = "未切割的技能寶石（等級 3）"
        self.assertIsNone(self.state()["build"]["next"])
        self.screen["uncut"] = {"kind": "skill", "level": 1, "location": "stash"}
        self.assertEqual(self.state()["build"]["next"]["skill"], "Frost Bomb")
        self.screen["capturedAt"] = "2026-01-01T00:10:00Z"
        with self.assertRaisesRegex(player.StateError, "EVIDENCE_TIME_MISMATCH"):
            self.state()

    def test_strict_input(self):
        for data in [b'{"build":1,"build":2}', b"x" * (2**21 + 1), b"not json"]:
            with self.assertRaises(player.StateError):
                read_input(io.BytesIO(data))
