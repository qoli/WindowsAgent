"""Offline contract tests and optional native PoB parity checks. No downloads."""

import base64
import copy
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
from xml.etree import ElementTree
import zlib

RULE = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe"
SKILL = RULE / "Skills/poe2-simulator"
LAUNCHER = RULE / "Tools/harness.sh"
sys.path[:0] = [
    str(RULE / "Tools"),
    str(SKILL / "scripts"),
    str(RULE / "Skills/poe2-player-profile/scripts"),
]

import pob_runtime as runtime  # noqa: E402
import poe2_simulator as sim  # noqa: E402
from poe2_evidence import StateError  # noqa: E402


def trade_wands():
    path = Path(__file__).with_name("fixtures") / "poe2_trade_wands.json"
    return json.loads(path.read_bytes())


def example():
    return json.loads((SKILL / "references/simulate.json").read_bytes())


def invoke(request, **env):
    return subprocess.run(
        [str(LAUNCHER), "simulate"],
        input=json.dumps(request).encode(),
        capture_output=True,
        env={**os.environ, "WINDOWS_AGENT_PC_ENV": "/nonexistent", **env},
        timeout=80,
    )


class ContractTests(unittest.TestCase):
    def test_explicit_engine_and_no_automatic_install(self):
        with tempfile.TemporaryDirectory() as root:
            r = invoke(example(), XDG_CACHE_HOME=root)
            self.assertNotEqual(r.returncode, 0)
            self.assertFalse(r.stdout)
            self.assertEqual(
                json.loads(r.stderr)["error"]["code"],
                "POB_SETUP_REQUIRED"
                if sys.platform == "darwin"
                else "POB_MAC_REQUIRED",
            )
            self.assertFalse(list(Path(root).iterdir()))

    def test_redaction_and_identity(self):
        req = example()
        before = copy.deepcopy(req)
        payload, meta, names = sim.prepare(req)
        self.assertEqual(req, before)
        self.assertEqual(names, ["ring", "support"])
        raw = payload["source"]["ggg"]
        self.assertNotIn("accountBinding", json.dumps(payload))
        self.assertNotIn("characterRef", json.dumps(payload))
        self.assertEqual(len(set(x["id"] for x in raw["equipment"])), 2)
        self.assertEqual(raw["passives"], req["baseline"]["profile"]["passives"])
        self.assertEqual(meta["fetchedAt"], req["baseline"]["profile"]["fetchedAt"])
        req["baseline"]["profile"]["character"]["class"] = "Wrong"
        with self.assertRaisesRegex(StateError, "SUBJECT_MISMATCH"):
            sim.prepare(req)

    def test_trade_wand_projection(self):
        from poe2_trade import project_item

        raw = trade_wands()["gale"]
        original = copy.deepcopy(raw)
        projected = project_item(raw)
        self.assertEqual(raw, original)
        self.assertEqual(
            projected["socketedItems"], [{"baseType": "Greater Iron Rune", "socket": 0}]
        )
        item = sim.item_data(projected, "swap", "Weapon")
        self.assertEqual(item, sim.item_data(raw, "swap", "Weapon"))
        self.assertEqual(
            item["grantedSkills"][0]["values"], [["Level 18 Chaos Bolt", 25]]
        )
        self.assertEqual(item["runeMods"], [m["description"] for m in raw["runeMods"]])
        self.assertEqual(item["explicitMods"], raw["explicitMods"])
        for entry in (
            raw,
            raw["socketedItems"][0],
            raw["socketedItems"][1],
            raw["sockets"][0],
            raw["grantedSkills"][0],
            raw["explicitMods"][0],
        ):
            entry.update(
                note="private", id="private", seller="private", token="private"
            )
        self.assertEqual(project_item(raw), projected)
        self.assertEqual(sim.item_data(raw, "swap", "Weapon"), item)
        raw["socketedItems"][0]["socket"] = 1
        with self.assertRaisesRegex(StateError, "MARKET_INVALID_RESPONSE"):
            project_item(raw)
        with self.assertRaisesRegex(StateError, "POB_INVALID_ITEM"):
            sim.item_data(raw, "swap", "Weapon")

    def test_market_projection_and_metrics(self):
        item = example()["variants"][0]["items"]["Ring2"]
        item.update(
            properties=[dict(name="Quality", values=["+5%"])],
            runeMods=[dict(description="Example modifier")],
            metrics={"dps": 999999},
        )
        result = sim.item_data(item, "test", "Ring2")
        self.assertEqual(result["frameType"], 2)
        self.assertEqual(result["properties"][0]["values"], [["+5%", 0]])
        self.assertEqual(result["runeMods"], ["Example modifier"])
        self.assertNotIn("metrics", result)
        self.assertNotIn("id", item)

    def test_do_not_accept_missing_or_conflicting_evidence(self):
        req = example()
        for key in ("passives", "jewels"):
            case = copy.deepcopy(req)
            del case["baseline"]["profile"][key]
            with self.assertRaisesRegex(StateError, "POB_INCOMPLETE_PROFILE"):
                sim.prepare(case)
        other = copy.deepcopy(req["baseline"])
        for k in ["roster", "profile"]:
            other[k]["accountBinding"] = "different"
        with self.assertRaisesRegex(StateError, "SUBJECT_MISMATCH"):
            sim.prepare({**req, "variants": [{"snapshot": other}]})
        with self.assertRaisesRegex(StateError, "POB_AMBIGUOUS_COMPARISON"):
            sim.prepare({**req, "compare": req["variants"][0]})
        with self.assertRaisesRegex(StateError, "POB_INVALID_BATCH"):
            sim.prepare({**req, "variants": [req["variants"][0]] * 33})
        with self.assertRaisesRegex(StateError, "POB_INVALID_LABEL"):
            sim.prepare({**req, "variants": req["variants"] * 2})
        with self.assertRaisesRegex(StateError, "POB_INVALID_CONFIG"):
            sim.prepare({**req, "config": {"enemyDistance": -1}})
        with self.assertRaisesRegex(StateError, "POB_INVALID_NUMBER"):
            sim.prepare({**req, "config": {"enemyLevel": float("nan")}})
        with self.assertRaisesRegex(StateError, "POB_SLOT_INVALID"):
            sim.prepare({**req, "variants": [{"items": {"Invalid": {}}}]})
        req["variants"][0]["items"]["Ring2"]["travelRef"] = {"secret": "forbidden"}
        r = invoke(req)
        self.assertFalse(r.stdout)
        self.assertEqual(json.loads(r.stderr), {"error": {"code": "POB_PRIVATE_INPUT"}})
        self.assertNotIn(b"forbidden", r.stderr)

    def test_native_source_validation(self):
        for xml in ("<bad", "<PathOfBuilding/>", "<!DOCTYPE foo><PathOfBuilding2/>"):
            with self.assertRaisesRegex(StateError, "POB_INVALID_XML"):
                sim.prepare({"baseline": {"xml": xml}})
        for code in (
            "https://example.invalid",
            "notzlib",
            base64.urlsafe_b64encode(zlib.compress(b" " * (sim.LIMIT + 1))).decode(),
        ):
            with self.assertRaisesRegex(StateError, "POB_INVALID_CODE"):
                sim.prepare({"baseline": {"code": code}})

    def test_incomplete_active_gem_cannot_become_level_twenty(self):
        req = example()
        main = req["baseline"]["profile"]["sections"]["skills"]["items"][0]
        main["properties"] = []
        with self.assertRaisesRegex(StateError, "POB_GEM_LEVEL_REQUIRED"):
            sim.prepare(req)

    def test_unknown_build_or_tree_version(self):
        xml = (
            '<PathOfBuilding2><Build targetVersion="{}"/><Skills/>'
            '<Tree><Spec treeVersion="{}"/></Tree></PathOfBuilding2>'
        )
        for build, tree, error in (
            ("other", "1_0", "POB_UNKNOWN_TARGET_VERSION"),
            ("0_1", "new", "POB_UNKNOWN_TREE_VERSION"),
        ):
            with self.assertRaisesRegex(StateError, error):
                sim.prepare({"baseline": {"xml": xml.format(build, tree)}})

    def test_native_failures_are_terminal(self):
        payload = sim.prepare(example())[0]
        with patch.object(runtime, "verify", return_value=Path("/nonexistent")):
            errors = [
                (subprocess.TimeoutExpired("pob", 1), "POB_TIMEOUT"),
                (subprocess.CompletedProcess([], 0, b"{}"), "POB_PROTOCOL_ERROR"),
                (subprocess.CompletedProcess([], 1, b"bad"), "POB_PROCESS_FAILED"),
                (
                    subprocess.CompletedProcess(
                        [], 1, b'{"error":{"code":"POB_PART_NOT_FOUND"}}'
                    ),
                    "POB_PART_NOT_FOUND",
                ),
            ]
            for result, code in errors:
                with patch.object(subprocess, "run", side_effect=[result]) as run:
                    with self.assertRaisesRegex(StateError, code):
                        sim.run_engine(payload)
                    self.assertEqual(run.call_count, 1)
                    self.assertNotIn("HOME", run.call_args.kwargs["env"])

    def test_digest_pin_and_immutability(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            a = root / "source.lua"
            a.write_bytes(b"return 1")
            before = runtime.tree_sha(root)
            a.write_bytes(b"return 2")
            self.assertNotEqual(before, runtime.tree_sha(root))
            a.unlink()
            a.symlink_to(root / "absent")
            with self.assertRaisesRegex(StateError, "POB_INTEGRITY_ERROR"):
                runtime.tree_sha(root)
        with patch.object(
            subprocess,
            "run",
            return_value=subprocess.CompletedProcess([], 0, b"changed"),
        ):
            with self.assertRaisesRegex(StateError, "POB_DOWNLOAD_DIGEST_MISMATCH"):
                runtime.fetch("https://example.invalid", "0" * 64)

    def test_zero_denominator(self):
        self.assertIsNone(sim.delta({"x": 0}, {"x": 1})["x"]["percent"])
        self.assertAlmostEqual(sim.delta({"x": 6}, {"x": 7})["x"]["percent"], 100 / 6)


@unittest.skipUnless(
    sys.platform == "darwin" and runtime.location().exists(),
    "Requires the separately installed Mac PoB 2 engine",
)
class NativeParityTests(unittest.TestCase):
    def call(self, req):
        p = invoke(req)
        self.assertEqual(p.returncode, 0, p.stderr[:400])
        self.assertEqual(p.stderr, b"")
        return json.loads(p.stdout)

    def test_native_trade_wands(self):
        from poe2_trade import project_item

        wands = trade_wands()
        req = example()
        req["baseline"]["profile"]["sections"]["equipment"]["items"] = []
        req["variants"] = [
            {"items": {"Weapon": project_item(wands[key])}} for key in ("gale", "empty")
        ]
        req["exportBuild"] = True
        payload, _, _ = sim.prepare(req)
        # The example's bow attack is unavailable with a wand.
        payload.pop("skill")
        gale, empty = sim.run_engine(payload)["variants"]
        for case, level, rune in ((gale, 18, "Greater Iron Rune"), (empty, 15, "None")):
            weapon = case["equipment"]["Weapon 1"]
            self.assertTrue(weapon["active"])
            self.assertEqual(weapon["itemSocketCount"], 1)
            self.assertEqual(weapon["runes"], [rune])
            self.assertEqual(
                weapon["grantedSkills"],
                [{"skillId": "WeaponGrantedChaosboltPlayer", "level": level}],
            )
            self.assertIn("Chaos Bolt", [o["name"] for o in case["skillOptions"]])
        self.assertEqual(gale["equipment"]["Weapon 1"]["gggRequiredLevel"], 53)
        self.assertEqual(gale["xml"].count("50% increased Spell Damage"), 1)

    def test_default_clear_stats_match_native_outputs(self):
        req = example()
        req["variants"] = req["variants"][:1]
        buildup = []
        for level in (79, 80):
            req["config"]["enemyLevel"] = level
            report = self.call(req)
            full = self.call(dict(req, allStats=True))
            self.assertEqual(report["baseline"]["enemyLevel"], level)
            stats = report["baseline"]["stats"]
            for key in ("FreezeBuildupAvg", "ProjectileSpeedMod"):
                self.assertEqual(stats[key], full["baseline"]["stats"][key])
            self.assertNotIn("AreaOfEffectRadiusMetres", stats)
            buildup.append(stats["FreezeBuildupAvg"])
            ring = report["variants"][0]
            diff = ring["stats"]["FreezeBuildupAvg"] - buildup[-1]
            self.assertGreater(diff, 0)
            change = ring["delta"]["FreezeBuildupAvg"]
            self.assertAlmostEqual(change["difference"], diff)
            self.assertAlmostEqual(change["percent"], 100 * diff / buildup[-1])
        self.assertGreater(buildup[0], buildup[1])

        req["variants"] = []
        req["skill"] = {"name": "Rain of Arrows"}
        gem = req["baseline"]["profile"]["sections"]["skills"]["items"][0]
        gem["typeLine"] = req["skill"]["name"]
        stats = self.call(req)["baseline"]["stats"]
        self.assertEqual(stats["AreaOfEffectRadiusMetres"], 3.6)

    def test_native_black_box_and_variants(self):
        req = example()
        req["allStats"] = True
        report = self.call(req)
        self.assertEqual(report["engine"]["revision"], runtime.LOCK["revision"])
        baseline = report["baseline"]
        self.assertGreater(len(baseline["stats"]), 500)
        self.assertIn(
            {"name": "Ice Shot", "group": 1, "parts": ["Arrow", "Shards"]},
            baseline["skillOptions"],
        )
        self.assertFalse(baseline["skill"]["disabled"])
        ring, support = report["variants"]
        self.assertEqual(baseline["coverage"]["missingIds"], [])
        self.assertEqual(ring["delta"]["Life"]["difference"], 40)
        self.assertGreater(ring["delta"]["TotalDPS"]["difference"], 0)
        self.assertEqual(support["stats"]["Life"], baseline["stats"]["Life"])
        self.assertEqual(support["skill"]["supports"], ["Rapid Attacks II"])
        self.assertGreater(support["stats"]["TotalDPS"], baseline["stats"]["TotalDPS"])
        # Independent invocation. No CLI adapter, candidate machinery or Python
        # stat math. Use upstream GGG import for both builds, including the swap.
        runtime_root = runtime.verify(runtime.location())
        sample = req["baseline"]["profile"]
        char = dict(
            name="Test",
            league="Example",
            level=32,
            **{"class": "Ranger"},
            passives=sample["passives"],
            jewels=[],
            skills=sample["sections"]["skills"]["items"],
            equipment=sample["sections"]["equipment"]["items"],
        )
        for i, item in enumerate(char["equipment"]):
            item["id"] = str(i + 1)
        direct = r"""
package.path="./?.lua;./lua/?.lua;./lua/?/init.lua"
package.cpath="../?.so"
arg={}
local f=dofile
function dofile(file)
 if file=="HeadlessWrapper.lua" or file=="Launch.lua" then
  local h=assert(io.open(file))
  h:read("*l")
  local rest=h:read("*a")
  h:close()
  return assert(loadstring(rest))()
 end
 return f(file)
end
local raw=io.read("*a")
dofile("HeadlessWrapper.lua")
loadBuildFromJSON(raw)
build.mainSocketGroup=1
build.configTab.input.enemyDistance=30
build.configTab.input.enemyIsBoss="None"
build.configTab.input.resistancePenalty=0
build.configTab:BuildModList()
build.buildFlag=true
runCallback("OnFrame")
local stats={}
for k,v in pairs(build.calcsTab.mainOutput) do
 if type(k)=="string" and type(v)=="number" then stats[k]=v end
end
print(require("dkjson").encode(stats))
"""
        for expected in (baseline, ring):
            if expected is ring:
                char["equipment"][1].update(req["variants"][0]["items"]["Ring2"])
            native = subprocess.run(
                [str(runtime_root / "luajit"), "-e", direct],
                input=sim.encoded(char),
                cwd=runtime_root / "pob",
                capture_output=True,
                timeout=40,
                env={"LC_ALL": "C", "PATH": "/usr/bin:/bin"},
                check=True,
            )
            stats = json.loads(native.stdout.splitlines()[-1])
            for k, v in expected["stats"].items():
                self.assertAlmostEqual(v, stats[k], places=6, msg=k)

    def test_share_code_round_trip_and_named_part(self):
        req = example()
        req.pop("variants")
        req["exportBuild"] = True
        req["skill"]["part"] = "Shards"
        b = self.call(req)["baseline"]
        self.assertEqual(b["skill"]["part"], "Shards")
        for key in ("xml", "code"):
            reload = self.call({"baseline": {key: b[key]}, "allStats": True})[
                "baseline"
            ]
            self.assertEqual(reload["skill"], b["skill"])
            for k, v in b["stats"].items():
                self.assertAlmostEqual(v, reload["stats"][k], places=6, msg=k)

    def test_combination_level_and_independent_snapshot(self):
        req = example()
        ring, support = req["variants"]
        item = ring["items"]["Ring2"]
        item["requirements"] = [{"name": "Level", "values": ["47"]}]
        snapshot = copy.deepcopy(req["baseline"])
        snapshot["profile"]["fetchedAt"] = "2026-02-02T00:00:00Z"
        earlier = copy.deepcopy(snapshot)
        earlier["profile"]["character"]["level"] = 31
        earlier["roster"]["characters"][0]["level"] = 31
        req["variants"] = [
            {**ring, "support": support["support"]},
            {"label": "same", "snapshot": snapshot},
            support,
            {"label": "earlier", "snapshot": earlier},
        ]
        report = self.call(req)
        both, same, only_support, lower = report["variants"]
        self.assertEqual(both["shortfalls"]["Level"], 15)
        self.assertEqual(both["coverage"]["skippedSlots"], [])
        self.assertGreater(both["stats"]["TotalDPS"], only_support["stats"]["TotalDPS"])
        self.assertEqual(same["source"]["fetchedAt"], snapshot["profile"]["fetchedAt"])
        self.assertEqual(same["source"]["sha256"], report["source"]["sha256"])
        self.assertEqual(same["delta"], {})
        self.assertNotIn("differentEncounter", same["warnings"])
        self.assertIn("differentEncounter", lower["warnings"])
        self.assertNotIn("Level", only_support["shortfalls"])

    def test_empty_socket_and_weapon_set_use_native_state(self):
        req = example()
        sections = req["baseline"]["profile"]["sections"]
        main = sections["skills"]["items"][0]
        main["sockets"] = [{"type": "gem"}, {"type": "gem"}]
        main["socketedItems"][0]["socket"] = 1
        gear = sections["equipment"]["items"]
        gear.append(dict(gear[0], inventoryId="Weapon2"))
        req["skill"]["weaponSet"] = 2
        req["variants"] = [
            {"support": {"socket": 0, "name": "Elemental Armament I"}},
            {"support": {"socket": 1, "name": "Rapid Attacks II"}},
            {
                "items": {
                    "Weapon2": dict(
                        gear[-1],
                        explicitMods=[{"description": "Adds 3 to 6 Cold damage"}],
                    )
                }
            },
        ]
        r = self.call(req)
        b = r["baseline"]
        self.assertEqual(b["weaponSet"], 2)
        self.assertFalse(b["equipment"]["Weapon 1"]["active"])
        self.assertTrue(b["equipment"]["Weapon 1 Swap"]["active"])
        filled, swapped, weapon = r["variants"]
        self.assertCountEqual(
            filled["skill"]["supports"], ["Rapid Attacks I", "Elemental Armament I"]
        )
        self.assertEqual(swapped["skill"]["supports"], ["Rapid Attacks II"])
        self.assertGreater(weapon["stats"]["TotalDPS"], b["stats"]["TotalDPS"])
        req["variants"] = [{"items": {"Weapon": gear[0]}}]
        p = invoke(req)
        self.assertNotEqual(p.returncode, 0)
        self.assertFalse(p.stdout)
        err = json.loads(p.stderr)["error"]
        self.assertEqual((err["code"], err["caseIndex"]), ("POB_INACTIVE_SLOT", 1))

    def test_quest_nodes_and_duplicate_choice_round_trip(self):
        req = example()
        req.update(variants=[], exportBuild=True)
        passive = req["baseline"]["profile"]["passives"]
        passive["hashes"] = [61963, 64768]
        choice = {"name": "Goddess of Justice"}
        passive["skill_overrides"] = {
            "61963": {"name": "Kaom's Lesson"},
            "64768": choice,
        }

        def effects(result):
            tree = ElementTree.fromstring(result["xml"])
            return {
                node.get("nodeId"): node.get("effectId")
                for node in tree.iter("VariantOverride")
            }

        for resource, effect in (("Mana", "57480"), ("Life", "37114")):
            choice["stats"] = [f"30% increased {resource} Recovery from [Flask|Flasks]"]
            case = self.call(req)["baseline"]
            self.assertEqual(case["coverage"]["missingIds"], [])
            self.assertEqual(case["coverage"]["unallocatedIds"], [])
            self.assertEqual(effects(case), {"61963": "53541", "64768": effect})
            saved = self.call({"baseline": {"xml": case["xml"]}, "exportBuild": True})
            self.assertEqual(effects(saved["baseline"]), effects(case))

        choice["stats"] = ["unrecognized reward"]
        failed = invoke(req)
        self.assertNotEqual(failed.returncode, 0)
        error = json.loads(failed.stderr)["error"]
        self.assertEqual(error["code"], "POB_AMBIGUOUS_QUEST_CHOICE")
        self.assertEqual(error["field"], "64768")

    def test_gaps_and_terminal_failure(self):
        req = example()
        req["baseline"]["profile"]["passives"]["hashes"] = [999999]
        req["variants"] = [
            {
                "items": {
                    "Ring2": dict(
                        req["variants"][0]["items"]["Ring2"],
                        explicitMods=[{"description": "+40 to maximum Life"}],
                    )
                }
            }
        ]
        b = self.call(req)
        self.assertEqual(b["baseline"]["coverage"]["missingIds"], [999999])
        self.assertIn("missingIds", b["baseline"]["warnings"])
        for key, bad, code in [
            ("config", {"notAnOption": True}, "POB_UNKNOWN_CONFIG"),
            ("skill", {"name": "Ice Shot", "part": "Invalid"}, "POB_PART_NOT_FOUND"),
            (
                "variants",
                [
                    {
                        "items": {
                            "Ring2": dict(
                                req["variants"][0]["items"]["Ring2"],
                                typeLine="Nonexistent Base",
                            )
                        }
                    }
                ],
                "POB_ITEM_NOT_IMPORTED",
            ),
            (
                "variants",
                [{"items": {"Helm": req["variants"][0]["items"]["Ring2"]}}],
                "POB_ITEM_INCOMPATIBLE",
            ),
        ]:
            r = invoke({**req, key: bad})
            self.assertNotEqual(r.returncode, 0)
            self.assertFalse(r.stdout)
            self.assertEqual(json.loads(r.stderr)["error"]["code"], code)


if __name__ == "__main__":
    unittest.main()
