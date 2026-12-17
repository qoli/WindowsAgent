"""PoE2 Build search tests use synthetic pages, private temporary homes and no network."""

import copy
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
RULE = ROOT / "Rules/PathOfExileSteam.exe"
SKILL = RULE / "Skills/poe2-build-search"
SCRIPTS = SKILL / "scripts"
CLI = [str(RULE / "Tools/harness.sh"), "build-search"]
sys.path[:0] = [str(RULE / "Tools"), str(SCRIPTS)]

from poe2_build_search import run  # noqa: E402
from poe2_build_sources import identity, passive_spec, skill_targets, source  # noqa: E402
from poe2_evidence import StateError  # noqa: E402

EXAMPLE = json.loads((SKILL / "references/search.json").read_text())
GUIDE, PLAYER, OLD = EXAMPLE["entries"]
NOW = GUIDE["observedAt"]
SELECTED = (
    GUIDE["url"] + "?ws-example=activeVariantId%2C00000000-1111-2222-3333-444444444444"
)
PROFILE = {
    "id": "poe2.player-state",
    "version": "2.0.0",
    "subject": {"realm": "poe2", "league": "Example", "characterRef": "synthetic-only"},
    "character": {
        "characterRef": "synthetic-only",
        "class": "Ranger",
        "level": 19,
        "league": "Example",
        "name": "PrivateName",
    },
    "profile": {"fetchedAt": NOW},
    "skills": {"coverage": "returned", "items": [{"typeLine": "Example Arrow"}]},
    "equipment": {"coverage": "returned", "items": [{"name": "Example Bow"}]},
}


def search(entries, query=None, **kwargs):
    return run(
        {
            "op": "search",
            "query": query or {"mode": "discover"},
            "entries": entries,
            **kwargs,
        }
    )


def inspect(url, text):
    return run({"op": "inspect", "url": url, "observedAt": NOW, "text": text})["hints"]


def invoke(raw):
    return subprocess.run(
        CLI,
        input=raw,
        env={**os.environ, "WINDOWS_AGENT_PC_ENV": "/absent"},
        text=True,
        capture_output=True,
        timeout=10,
    )


class BuildSearchTests(unittest.TestCase):
    def test_optional_third_set_preserves_selected_nodes(self):
        tree = {k: {"selectedSlugs": None} for k in (
            "mainTree", "set1Tree", "set2Tree", "ascendancyTree", "set3Tree"
        )}
        tree["mainTree"]["selectedSlugs"] = ["node-1"]
        variant = {"id": "a", "passiveTree": tree}
        self.assertEqual(passive_spec(variant, "A")["node_groups"]["weapon_set_3"], [])
        tree["set3Tree"]["selectedSlugs"] = ["node-2"]
        self.assertEqual(passive_spec(variant, "A")["allocated_node_ids"], [1, 2])
        del tree["set1Tree"]
        with self.assertRaisesRegex(StateError, "INCOMPLETE_PASSIVE_TREE"):
            passive_spec(variant, "A")

    def test_nested_active_gem_is_not_a_support(self):
        child = {"gemSlug": "shot", "gemType": "ACTIVE", "parentActiveSkillGemSlug": "archer"}
        group = {"activeSkill": {"name": "Archer", "gemSlug": "archer"},
                 "weaponSet": None, "subSkills": [child]}
        gems = {"gems": [group], "priorityGems": [dict(child, name="Shot")]}
        self.assertEqual(skill_targets(gems), [
            {"skill": "Archer", "socketedActive": "Shot", "priority": 1}
        ])
        child["gemType"] = "SUPPORT"
        with self.assertRaisesRegex(StateError, "INVALID_GUIDE_LINK"):
            skill_targets(gems)

    def test_example_offline_cli(self):
        result = invoke(json.dumps(EXAMPLE))
        self.assertEqual(result.returncode, 0, result.stderr)
        report = json.loads(result.stdout)
        self.assertEqual(report["verification"]["targetPatch"], "series")
        self.assertEqual(
            report["guides"][0]["matches"], ["stage", "skill", "level-range"]
        )
        self.assertEqual(report["guides"][0]["patchChanges"], ["example arrow"])
        self.assertEqual(report["players"][0]["levelDistance"], 4)
        self.assertEqual(report["excluded"][0]["excludedBy"], ["withdrawn"])
        self.assertEqual(report["gaps"], EXAMPLE["gaps"])
        self.assertFalse(report["collectionRead"])

    def test_plan_only_uses_public_terms(self):
        query = {
            "mode": "character",
            "skill": "Example Arrow",
            "owned": ["Secret Quiver"],
            "budget": {"amount": 2399, "currency": "Secret Unit"},
        }
        output = run({"op": "plan", "query": query, "profile": PROFILE})
        self.assertEqual(
            {q["source"] for q in output["searches"]},
            {"mobalytics", "maxroll", "vault", "ninja", "top", "ggg", "db"},
        )
        for private in ("PrivateName", "Secret", "2399", "Example Bow"):
            self.assertNotIn(private, json.dumps(output))
        self.assertEqual(output["collection"], "local-only")
        with self.assertRaisesRegex(StateError, "INVALID_SEARCH_TERM"):
            run(
                {
                    "op": "plan",
                    "query": {"mode": "discover", "author": "site:wrong.example"},
                }
            )

    def test_sources_are_typed_and_variant_preserved(self):
        for url in (
            "http://mobalytics.gg/poe-2/builds/example",
            "https://mobalytics.gg@other.example/poe-2/builds/example",
            "https://mobalytics.gg.other.example/poe-2/builds/example",
            "https://poe.ninja/poe1/builds/league/character/one/two",
            "https://poe.ninja/poe2/builds/example",
            "https://maxroll.gg/poe2/build-guides/%2e%2e",
            "https://reddit.com/r/example",
            GUIDE["url"] + "?token=abc",
            SELECTED + "&other=x",
            "https://youtube.com/watch?v=example",
        ):
            with self.subTest(url=url), self.assertRaises(StateError):
                source(url)
        entry = dict(GUIDE, url=SELECTED + "#gems")
        self.assertEqual(search([entry])["guides"][0]["entry"], entry)
        self.assertEqual(
            identity(entry), identity(dict(entry, url=SELECTED.replace("%2C", ",")))
        )
        self.assertNotEqual(identity(entry), identity(dict(entry, variant="Endgame")))
        self.assertNotEqual(identity(entry), identity(dict(entry, patch="1.1")))
        with self.assertRaisesRegex(StateError, "VARIANT_LABEL_REQUIRED"):
            search([{"url": SELECTED, "title": "Example", "observedAt": NOW}])

    def test_inspect_variants_and_withdrawal(self):
        result = inspect(
            SELECTED,
            "[1.0] Leveling Guide\nlvl 1-14\nlvl 15-27\nlvl 53+\nlvl 1-14\nTwink",
        )
        self.assertEqual(result["patch"], "1.0")
        self.assertEqual(len(result["variants"]), 3)
        self.assertEqual(result["variants"][1]["maxLevel"], 27)
        self.assertNotIn("maxLevel", result["variants"][2])
        self.assertNotIn("status", result)
        self.assertEqual(
            inspect(OLD["url"], "We do not recommend playing this build")["status"],
            "withdrawn",
        )
        self.assertEqual(inspect(PLAYER["url"], "Level 78 Deadeye")["level"], 78)
        for text in (
            "Just a moment...",
            "This page requires JavaScript",
            "正在執行安全驗證",
        ):
            with self.assertRaisesRegex(StateError, "SOURCE_BLOCKED"):
                inspect(GUIDE["url"], text)
        with self.assertRaisesRegex(StateError, "PLAYER_ROW_NEEDED"):
            inspect(PLAYER["url"], "Level 50 Deadeye\nLevel 54 Deadeye")

    def test_character_match_and_private_fields(self):
        query = {"mode": "character", "skill": "Example Arrow"}
        result = search([GUIDE, PLAYER], query, profile=PROFILE)
        self.assertEqual(result["guides"][0]["observedOwned"], ["example bow"])
        self.assertEqual(result["guides"][0]["sharedSkills"], ["example arrow"])
        self.assertEqual(result["players"][0]["levelDistance"], 3)
        self.assertNotIn("PrivateName", json.dumps(result))
        missing = copy.deepcopy(PROFILE)
        missing["equipment"]["coverage"] = "unknown"
        result = search([GUIDE], query, profile=missing)
        self.assertEqual(result["profileCoverage"]["equipment"], "unknown")
        self.assertEqual(result["guides"][0]["requiredUnconfirmed"], ["example bow"])
        with self.assertRaisesRegex(StateError, "PROFILE_CONFLICT"):
            search([GUIDE], dict(query, level=21), profile=PROFILE)
        with self.assertRaisesRegex(StateError, "PROFILE_MODE_MISMATCH"):
            search([GUIDE], query)
        with self.assertRaisesRegex(StateError, "PROFILE_CONFLICT"):
            search(
                [GUIDE],
                query,
                profile=dict(
                    PROFILE, subject=dict(PROFILE["subject"], characterRef="wrong")
                ),
            )

    def test_player_state_output_passes_directly_to_search(self):
        sample = RULE / "Skills/poe2-player-profile/references/evidence.json"
        result = subprocess.run(
            [CLI[0], "player-state"],
            input=sample.read_text(),
            text=True,
            capture_output=True,
            check=True,
            timeout=10,
        )
        report = invoke(
            json.dumps(
                {
                    "op": "search",
                    "query": {"mode": "character"},
                    "profile": json.loads(result.stdout),
                    "entries": [GUIDE],
                }
            )
        )
        self.assertEqual(report.returncode, 0, report.stderr)
        self.assertEqual(
            json.loads(report.stdout)["excluded"][0]["excludedBy"], ["level-range"]
        )
        self.assertNotIn("example-binding", report.stdout)

    def test_similar_requires_overlap_and_skips_reference(self):
        other = dict(
            GUIDE,
            url="https://maxroll.gg/poe2/build-guides/example",
            skill="Other",
            skills=["Example Arrow"],
            required=[],
        )
        unrelated = dict(other, variant="unrelated", skills=[])
        report = search([GUIDE, other, unrelated], {"mode": "similar"}, reference=GUIDE)
        self.assertEqual([row["source"] for row in report["guides"]], ["maxroll"])
        self.assertEqual(
            [row["excludedBy"] for row in report["excluded"]],
            [["reference-itself"], ["no-shared-skill-or-item"]],
        )

    def test_version_stage_budget_and_unknowns(self):
        query = {
            "mode": "discover",
            "patch": "1.0",
            "stage": "campaign",
            "level": 15,
            "budget": {"amount": 20, "currency": "Example"},
        }
        entries = [
            dict(GUIDE, variant="old", patch="0.4"),
            dict(GUIDE, variant="future", minLevel=20),
            dict(GUIDE, variant="late", stage="endgame"),
            dict(GUIDE, variant="price", cost={"amount": 21, "currency": "Example"}),
            dict(GUIDE, variant="unknown", cost={"amount": 1, "currency": "Other"}),
            dict(GUIDE, variant="budget", cost={"amount": 20, "currency": "Example"}),
        ]
        result = search(entries, query)
        self.assertEqual(
            [r["excludedBy"][0] for r in result["excluded"]],
            ["patch", "level-range", "stage", "over-budget"],
        )
        self.assertEqual(result["guides"][0]["entry"]["variant"], "budget")
        self.assertIn("cost", result["guides"][1]["unknown"])
        self.assertIn("official-patch", result["guides"][0]["unknown"])

    def test_player_sample_is_not_a_guide(self):
        top = dict(
            PLAYER, url="https://mobalytics.gg/poe-2/top-characters", row="example-1"
        )
        query = {"mode": "discover", "level": 22, "league": "Example"}
        report = search(
            [dict(top, row="example-2", level=35), top, dict(PLAYER, league="SSF")],
            query,
        )
        self.assertFalse(report["guides"])
        self.assertEqual([r["levelDistance"] for r in report["players"]], [0, 13])
        self.assertEqual(report["excluded"][0]["excludedBy"], ["league"])
        with self.assertRaises(StateError):
            search([dict(PLAYER, required=["Unknown"])])

    def test_patch_notes_and_item_checks_are_separate_evidence(self):
        ggg, db = EXAMPLE["checks"]
        self.assertEqual(
            inspect(ggg["url"], "Content Update 1.0.0 — Path of Exile 2")["patch"],
            "1.0.0",
        )
        self.assertEqual(
            inspect(db["url"], "範例箭\nExample Arrow")["englishName"], "Example Arrow"
        )
        check = dict(
            db,
            url="https://poe2db.tw/tw/Example_Bow",
            localized="範例弓",
            item="Example Bow",
            minLevel=25,
        )
        del check["skill"]
        result = search(
            [GUIDE],
            {"mode": "discover", "level": 19, "owned": ["範例弓"]},
            checks=[check, dict(db, minLevel=22)],
        )
        self.assertEqual(
            set(result["excluded"][0]["excludedBy"]),
            {"item-min-level", "skill-min-level"},
        )
        self.assertEqual(result["excluded"][0]["observedOwned"], ["example bow"])
        with self.assertRaisesRegex(StateError, "POE2_PATCH_NEEDED"):
            search([], checks=[dict(ggg, game="poe1")])
        with self.assertRaisesRegex(StateError, "DB_NAME_MISMATCH"):
            search([], checks=[dict(db, skill="Other")])
        with self.assertRaisesRegex(StateError, "INVALID_VERIFICATION_SOURCE"):
            search([], checks=[GUIDE])

    def test_duplicate_evidence_is_not_an_extra_vote(self):
        navigation = dict(GUIDE, url=GUIDE["url"] + "#equipment")
        self.assertEqual(len(search([GUIDE, navigation])["guides"]), 1)
        newer = dict(GUIDE, observedAt="2026-01-02T00:00:00Z", status="withdrawn")
        result = search([GUIDE, newer, GUIDE])
        self.assertFalse(result["guides"])
        self.assertEqual(len(result["excluded"]), 1)
        with self.assertRaisesRegex(StateError, "CONFLICTING_EVIDENCE"):
            search([GUIDE, dict(GUIDE, status="withdrawn")])

    def test_bad_inputs_never_return_a_partial_report(self):
        for data, code in [
            ('{"op":"list","op":"list"}', "DUPLICATE_FIELD"),
            ('{"op":"fetch"}', "INVALID_BUILD_OPERATION"),
            (
                json.dumps(
                    {"op": "search", "query": {"mode": "discover", "level": True}}
                ),
                "INVALID_STATE_INPUT",
            ),
            (
                json.dumps(
                    {
                        "op": "search",
                        "query": {"mode": "discover"},
                        "entries": [GUIDE, dict(GUIDE, observedAt="no")],
                    }
                ),
                "INVALID_TIMESTAMP",
            ),
        ]:
            with self.subTest(expected=code):
                result = invoke(data)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
                self.assertEqual(json.loads(result.stderr)["error"]["code"], code)

    @unittest.skipUnless(
        shutil.which("node"), "optional browser function smoke test requires Node"
    )
    def test_browser_reader_on_synthetic_rendered_pages(self):
        # The JS is an expression supplied to a browser evaluator. Provide only
        # synthetic DOM facts and no network, user session or write APIs.
        source_js = (SCRIPTS / "read_build_page.js").read_text()
        js = (
            "const read = ("
            + source_js
            + ");\n"
            + """
        const title = {innerText:"Example Guide"};
        const tabs = ["lvl 1-14", "lvl 15-27"].map((text,i) =>
          ({innerText:text,getAttribute:()=>i?"true":"false"}));
        globalThis.location = new URL("https://mobalytics.gg/poe-2/builds/example");
        globalThis.document = {querySelector:q=>q==="h1"?title:null,querySelectorAll:()=>tabs};
        const ok = read();
        tabs[0].getAttribute=()=>"true";
        const conflict = read();
        location=new URL("https://poe.ninja/poe2/builds/example");
        const row={cells:[{innerText:"23",querySelector:()=>({alt:"Deadeye"})},
          {querySelectorAll:()=>[{alt:"Example Arrow"}]}],
          closest:()=>({querySelectorAll:()=>[{innerText:"Level"},{innerText:"DPS"}]})};
        const a={origin:location.origin,pathname:location.pathname+"/character/example/example",closest:()=>row};
        document={title:"Example builds - Example - Path of Exile 2 - poe.ninja",querySelectorAll:()=>[a]};
        const player=read();
        row.cells[1].querySelectorAll=()=>[];
        console.log(JSON.stringify([ok,conflict,player,read()]));
        """
        )
        result = subprocess.run(
            ["node", "-e", js], capture_output=True, text=True, timeout=10, check=True
        )
        ok, conflict, player, missing = json.loads(result.stdout)
        self.assertEqual(ok["entry"]["variant"], "lvl 15-27")
        self.assertEqual(conflict["error"], "VARIANT_AMBIGUOUS")
        self.assertEqual(search(player["entries"])["players"][0]["entry"]["level"], 23)
        self.assertEqual(missing["error"], "PLAYER_ROWS_UNAVAILABLE")


class CollectionTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)
        self.file = self.home / "poe2-builds-v1.json"
        env = patch.dict(os.environ, {"POE2_BUILD_HOME": str(self.home)})
        env.start()
        self.addCleanup(env.stop)

    def test_selection_is_explicit_and_pinned(self):
        self.assertFalse(run({"op": "list"})["bookmarks"])
        self.assertFalse(self.file.exists())
        saved = run({"op": "save", "entry": GUIDE, "note": "private"})
        self.assertIsNone(saved["following"])
        key = saved["id"]
        run({"op": "follow", "id": key})
        before = self.file.read_bytes()
        self.assertFalse(search([])["guides"])
        entry = search([], includeSaved=True)["guides"][0]
        self.assertEqual(entry["bookmark"], "following")
        self.assertIn("saved-only", entry["unknown"])
        self.assertNotIn("private", json.dumps(entry))
        self.assertEqual(
            len(search([dict(GUIDE, patch="1.1")], includeSaved=True)["guides"]), 2
        )
        with self.assertRaisesRegex(StateError, "ALREADY_SAVED"):
            run({"op": "save", "entry": GUIDE})
        self.assertEqual(before, self.file.read_bytes())
        if os.name == "posix":
            self.assertEqual(self.file.stat().st_mode & 0o777, 0o600)
        run({"op": "archive", "id": key})
        self.assertIsNone(run({"op": "list"})["following"])
        self.assertFalse(search([], includeSaved=True)["guides"])
        with self.assertRaisesRegex(StateError, "BOOKMARK_NOT_FOUND"):
            run({"op": "follow", "id": key})

    def test_pob_is_private_and_game_bound(self):
        entry = {
            "title": "private",
            "url": "https://pobb.in/Example",
            "observedAt": NOW,
        }
        with self.assertRaisesRegex(StateError, "PRIVATE_REFERENCE_ONLY"):
            run({"op": "save", "entry": entry})
        entry["game"] = "poe2"
        run({"op": "save", "entry": entry})
        with self.assertRaisesRegex(StateError, "PRIVATE_REFERENCE_ONLY"):
            search([entry])

    def test_unsafe_or_damaged_collection_fails_closed(self):
        with (
            patch.dict(os.environ, {"POE2_BUILD_HOME": str(ROOT)}),
            self.assertRaisesRegex(StateError, "PRIVATE_DIRECTORY_REQUIRED"),
        ):
            run({"op": "save", "entry": GUIDE})
        with (
            patch.dict(os.environ, {"POE2_BUILD_HOME": ""}),
            self.assertRaisesRegex(StateError, "COLLECTION_NOT_CONFIGURED"),
        ):
            run({"op": "list"})
        self.file.write_text("invalid")
        with self.assertRaisesRegex(StateError, "INVALID_COLLECTION"):
            run({"op": "save", "entry": GUIDE})
        self.assertEqual(self.file.read_text(), "invalid")
        self.file.with_suffix(".lock").mkdir()
        with self.assertRaisesRegex(StateError, "COLLECTION_BUSY"):
            run({"op": "save", "entry": GUIDE})
