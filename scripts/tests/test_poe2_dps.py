"""Offline, synthetic regression checks for the PoE2 bow DPS Skill."""

import copy
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from decimal import Decimal as D
from unittest.mock import patch

RULE = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe"
SKILL = RULE / "Skills/poe2-simulator"
CLI = RULE / "Tools/harness.sh"
sys.path[:0] = [
    str(RULE / "Tools"),
    str(SKILL / "scripts"),
    str(RULE / "Skills/poe2-player-profile/scripts"),
]

import dps_tree  # noqa: E402
import poe2_dps as dps  # noqa: E402
from poe2_evidence import StateError  # noqa: E402


def example():
    return json.loads((SKILL / "references/example.json").read_text())


def market_item():
    return {
        "typeLine": "Test Bow",
        "properties": [
            {"name": "[Bow]", "values": []},
            {"name": "[Physical] Damage", "values": ["20-40"]},
            {"name": "Cold Damage", "values": ["3-7"]},
            {"name": "Lightning Damage", "values": ["2-10"]},
            {"name": "[Chaos] Damage", "values": ["4-6"]},
            {"name": "[Critical|Critical Hit] Chance", "values": ["6.0%"]},
            {"name": "Attacks per Second", "values": ["1.25"]},
        ],
        "explicitMods": ["18% increased Attack Speed", "60% increased Physical Damage"],
        "runeMods": ["Adds 3 to 7 Cold Damage"],
        "metrics": {"dps": 123456},
    }


class DpsTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.temp = Path(directory.name)
        env = patch.dict(
            os.environ,
            XDG_CACHE_HOME=str(self.temp / "cache"),
            XDG_STATE_HOME=str(self.temp / "state"),
            WINDOWS_AGENT_PC_ENV=str(self.temp / "no-pc"),
        )
        env.start()
        self.addCleanup(env.stop)
        self.req = example()
        self.req.pop("compare")
        self.profile = self.req["baseline"]["profile"]
        self.gear = self.profile["sections"]["equipment"]["items"]
        self.skills = self.profile["sections"]["skills"]["items"]
        self.gem = self.skills[0]
        self.tree = self.profile["passives"]

    def skill(self):
        return dps.calculate(self.req)["baseline"]["skill"]

    def run_cli(self, request):
        payload = request if isinstance(request, str) else json.dumps(request)
        return subprocess.run(
            [str(CLI), "dps"],
            input=payload,
            text=True,
            cwd=self.temp,
            capture_output=True,
            timeout=10,
        )

    def test_demo_cli_repeatable_without_external_inputs(self):
        first = self.run_cli(example())
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertEqual(first.stdout, self.run_cli(example()).stdout)
        self.assertEqual(list(self.temp.iterdir()), [])
        self.assertNotIn("accountBinding", first.stdout)
        result = json.loads(first.stdout)
        self.assertEqual(result["baseline"]["weapon"]["totalDps"], 30)
        self.assertEqual(result["baseline"]["skill"]["averageHit"], 54.201)
        self.assertEqual(result["baseline"]["skill"]["dps"], 80.488485)
        self.assertEqual(result["candidate"]["skill"]["eventsPerSecond"], 1.755)
        self.assertEqual(result["delta"]["skillDps"]["percent"], 18.181818)

    def test_standalone_and_trade_do_not_reapply_local_mods(self):
        request = {
            "baseline": {"weapon": self.gear[0]},
            "compare": {"items": {"Weapon": market_item()}},
        }
        report = dps.calculate(request)
        w = report["candidate"]["weapon"]
        self.assertEqual(w["physicalDps"], D("37.5"))
        self.assertEqual(w["elementalDps"], D("13.75"))
        self.assertEqual(w["chaosDps"], D("6.25"))
        self.assertEqual(w["totalDps"], D("57.5"))
        self.assertNotIn("skill", report["baseline"])
        self.assertEqual(report["changedSlots"], ["Weapon"])

    def test_elemental_range_needs_identity(self):
        bow = self.gear[0]
        row = {"name": "Elemental Damage", "values": [["1-3", 4], ["2-6", 5]]}
        bow["properties"].append(row)
        self.assertEqual(dps.weapon(bow)["elementalDps"], 9)
        row["values"] = ["1-3"]
        with self.assertRaisesRegex(StateError, "DPS_AMBIGUOUS_ELEMENT"):
            dps.weapon(bow)

    def test_multiple_replacements_leave_baseline_unchanged(self):
        self.req["compare"] = {
            "items": {
                "Weapon": market_item(),
                "Gloves": {
                    "typeLine": "New Gloves",
                    "explicitMods": [
                        "Adds 1 to 9 Fire Damage to Attacks",
                        "20% increased Attack Speed",
                    ],
                },
            }
        }
        original = copy.deepcopy(self.req)
        result = dps.calculate(self.req)
        self.assertEqual(self.req, original)
        self.assertEqual(result["changedSlots"], ["Gloves", "Weapon"])
        hit = result["candidate"]["skill"]
        self.assertEqual(hit["afterConversionAndGains"]["Cold"], 29)
        self.assertEqual(hit["afterConversionAndGains"]["Fire"], 5)
        self.assertEqual(hit["eventsPerSecond"], D("1.35"))

    def test_new_profile_comparison_binds_subject(self):
        next_profile = copy.deepcopy(self.req["baseline"])
        self.req["compare"] = {"snapshot": next_profile}
        next_profile["profile"]["character"]["level"] += 1
        next_profile["roster"]["characters"][0]["level"] += 1
        result = dps.calculate(self.req)
        self.assertEqual(result["changedEvidence"], ["level"])
        self.assertEqual(result["delta"]["skillDps"]["percent"], 0)
        for k in ("roster", "profile"):
            next_profile[k]["accountBinding"] = "other"
        with self.assertRaisesRegex(StateError, "SUBJECT_MISMATCH"):
            dps.calculate(self.req)

    def test_saved_profile_uses_only_explicit_name(self):
        source = self.req["baseline"]
        directory = self.temp / "state/windowsagent/poe2/userProfile"
        for folder in (directory, directory / "Example", directory / "Example/data"):
            folder.mkdir(parents=True, mode=0o700)
        export = directory / "Example/data/poe_profile.json"
        export.write_text(json.dumps(source))
        self.req["baseline"] = {"character": {"name": "Example"}}
        self.assertEqual(self.skill()["status"], "calculated")
        source["profile"]["character"]["name"] = "Mismatch"
        export.write_text(json.dumps(source))
        with self.assertRaisesRegex(StateError, "SUBJECT_MISMATCH"):
            self.skill()

    def test_official_tree_and_character_override_use_selected_set(self):
        self.tree.update(
            hashes=[1],
            specialisations={"set1": [2], "set2": [3]},
            skill_overrides={"1": {"stats": ["10% increased Projectile Damage"]}},
        )
        nodes = {
            "1": {"stats": ["30% increased Attack Damage"]},
            "2": {"stats": ["10% increased Skill Speed"]},
            "3": {"stats": ["90% increased Attack Speed"]},
        }
        with patch.object(dps_tree, "load", return_value=nodes):
            hit = self.skill()
            self.assertEqual(hit["passives"]["overrides"], [1])
            self.assertEqual(hit["eventsPerSecond"], D("1.62"))
            self.assertEqual(hit["averageHit"], D("54.201") * D("1.1"))
            self.req["skill"]["weaponSet"] = "set2"
            with self.assertRaisesRegex(StateError, "DPS_WEAPON_REQUIRED"):
                self.skill()
            self.gear.append(dict(market_item(), inventoryId="Weapon2"))
            self.assertEqual(self.skill()["eventsPerSecond"], D("2.25"))

    def test_missing_ids_stay_null_and_estimates_are_explicit(self):
        self.tree.update(hashes=[10, 11, 12], skill_overrides={"11": None})
        with patch.object(
            dps_tree, "load", return_value={"10": {"stats": []}, "11": {"stats": []}}
        ):
            hit = self.skill()
            self.assertEqual(hit["passives"]["unresolved"], [11, 12])
            self.assertIsNone(hit["dps"])
            self.assertNotIn("estimate", hit)
            self.req["allowPartialEstimate"] = True
            self.req["compare"] = {"items": {"Weapon": market_item()}}
            result = dps.calculate(self.req)
            hit = result["baseline"]["skill"]
            self.assertIsNone(hit["dps"])
            self.assertEqual(hit["estimate"]["dps"], D("80.488485"))
            self.assertIsNone(result["delta"]["skillDps"])
            self.assertIsNotNone(result["delta"]["estimate"]["dps"])
            self.req["compare"] = {"snapshot": copy.deepcopy(self.req["baseline"])}
            self.req["compare"]["snapshot"]["profile"]["passives"]["hashes"].append(13)
            self.assertIsNone(dps.calculate(self.req)["delta"]["estimate"])

    def test_missing_and_corrupt_tree_have_distinct_results(self):
        self.tree["hashes"] = [1]
        self.req["allowPartialEstimate"] = True
        self.assertEqual(self.skill()["issues"], ["PASSIVE_TREE_REQUIRED"])
        self.assertNotIn("estimate", self.skill())
        data = b'{"nodes": {"1": {"stats": []}}}'
        with patch.object(dps_tree, "SHA256", hashlib.sha256(data).hexdigest()):
            dps_tree.install(io.BytesIO(data))
            with self.assertRaisesRegex(dps_tree.TreeError, "DIGEST_MISMATCH"):
                dps_tree.install(io.BytesIO(b"wrong"))
            self.assertEqual(self.skill()["status"], "calculated")
            dps_tree.cache_path().write_bytes(b"{}")
            with self.assertRaisesRegex(dps_tree.TreeError, "DIGEST_MISMATCH"):
                self.skill()

    def test_unsupported_mod_or_support_is_never_estimated(self):
        self.req["allowPartialEstimate"] = True
        self.gear[1]["explicitMods"].append("20% more Damage in an unknown condition")
        self.gem["socketedItems"][0]["typeLine"] = "Unknown Support"
        hit = self.skill()
        self.assertEqual(hit["unsupported"], ["Gloves.explicitMods[2]"])
        self.assertIn("UNSUPPORTED_SUPPORT", hit["issues"])
        self.assertNotIn("estimate", hit)
        self.assertIsNone(hit["dps"])

    def test_links_unknown_ambiguous_and_full(self):
        self.skills.append(copy.deepcopy(self.gem))
        self.assertIn("SKILL_AMBIGUOUS", self.skill()["issues"])
        self.req["skill"]["index"] = 1
        self.assertEqual(self.skill()["status"], "calculated")
        self.skills[1]["socketedItems"] = None
        self.assertIn("SUPPORT_EVIDENCE_REQUIRED", self.skill()["issues"])
        self.req["skill"]["index"] = 0
        self.req["compare"] = {"support": {"socket": 3, "name": "Rapid Attacks II"}}
        with self.assertRaisesRegex(StateError, "DPS_NO_SUCH_SOCKET"):
            dps.calculate(self.req)

    def test_cold_conversion_level_crit_and_hit_probability(self):
        self.gear.append(
            {
                "inventoryId": "Offhand",
                "explicitMods": [
                    "+2 to Level of all Projectile Skills",
                    "20% increased Critical Hit Chance for Attacks",
                    "25% increased Critical Damage Bonus for Attack Damage",
                ],
            }
        )
        self.req["scenario"]["hitChance"] = 0.5
        h = self.skill()
        self.assertEqual(h["effectiveLevel"], 11)
        self.assertEqual(h["damageEffectivenessPercent"], 199)
        self.assertEqual(h["criticalExpectationFactor"], D("1.075"))
        self.assertEqual(h["dps"], D(29) * D("1.99") * D("1.075") * D("1.485") / 2)
        self.req["scenario"]["temporaryBuffs"] = ["Ice Bite I"]
        self.assertEqual(self.skill()["afterConversionAndGains"]["Cold"], 26)

    def test_enemy_resistance_penetration_and_point_blank(self):
        self.tree["hashes"] = [10]
        node = {
            "stats": [
                "Damage Penetrates 12% Elemental Resistances",
                "Projectiles deal 20% more Hit damage to targets in the first 3.5 metres "
                "of their movement, scaling down with distance travelled to reach 0% after 7 metres",
            ]
        }
        enemy = {
            "physicalReductionPercent": 50,
            "resistancePercent": {"Cold": 32, "Fire": 0, "Lightning": 0, "Chaos": 0},
        }
        self.req["scenario"].update(distanceMetres=5.25, enemyMitigation=enemy)
        with patch.object(dps_tree, "load", return_value={"10": node}):
            hit = self.skill()
            self.assertEqual(
                hit["nonCriticalHit"]["Cold"], D("44.5") * D(".80") * D("1.1")
            )
            self.assertEqual(hit["nonCriticalHit"]["Physical"], D("7.12") * D(".55"))
            enemy["resistancePercent"]["Cold"] = 5
            self.assertEqual(
                self.skill()["nonCriticalHit"]["Cold"], D("44.5") * D("1.1")
            )

    def test_swapped_support_cannot_supply_its_old_buff(self):
        self.req["scenario"]["temporaryBuffs"] = ["Ice Bite I"]
        self.req["compare"] = {"support": {"socket": 0, "name": "Rapid Attacks I"}}
        result = dps.calculate(self.req)
        self.assertEqual(result["baseline"]["skill"]["status"], "calculated")
        self.assertEqual(
            result["candidate"]["skill"]["issues"], ["TEMPORARY_BUFF_NOT_LINKED"]
        )
        self.assertIsNone(result["delta"]["skillDps"])

    def test_market_class_header_cannot_replace_the_wrong_slot(self):
        self.req["compare"] = {"items": {"Gloves": market_item()}}
        with self.assertRaisesRegex(StateError, "DPS_INVALID_REPLACEMENT_ITEM"):
            dps.calculate(self.req)

    def test_rule_drift_and_missing_sections_remain_visible(self):
        self.gem["properties"][1]["values"][0][0] = "105% of base"
        self.assertEqual(self.skill()["issues"], ["SKILL_RULE_MISMATCH"])
        self.profile["sections"]["skills"] = {"coverage": "unknown"}
        self.assertEqual(self.skill()["issues"], ["SKILLS_UNKNOWN"])
        del self.profile["passives"]
        self.assertIn("PASSIVE_EVIDENCE_REQUIRED", self.skill()["issues"])
        self.profile["sections"]["equipment"] = {"coverage": "unknown"}
        with self.assertRaisesRegex(StateError, "DPS_EQUIPMENT_UNKNOWN"):
            self.skill()

    def test_snipe_stages_and_area_multiplier(self):
        self.gem["typeLine"] = "Snipe"
        self.gem["properties"][1]["values"] = ["45% of base"]
        self.gem["properties"][2]["values"] = ["182%"]
        pages = self.gem["gemTabs"][0]["pages"]
        for name, multiplier in (("Explosion", "748%"), ("Icy Blast", "942%")):
            pages.append(
                {
                    "skillName": name,
                    "properties": [{"name": "Attack Damage", "values": [multiplier]}],
                }
            )
        self.gem["socketedItems"][0]["typeLine"] = "Concentrated Area"
        self.req["skill"]["name"] = "Snipe"
        arrow = self.skill()
        self.assertEqual(arrow["averageHit"], D(25) * D("1.82") * D("1.05"))
        self.assertIsNone(arrow["dps"])
        self.req["scenario"]["eventsPerSecond"] = 0.25
        self.req["skill"]["part"] = "Explosion"
        self.assertEqual(
            self.skill()["dps"], D(25) * D("7.48") * D("1.3") * D("1.05") / 4
        )
        self.req["skill"]["part"] = "Icy Blast"
        self.assertEqual(
            self.skill()["dps"], D(30) * D("9.42") * D("1.3") * D("1.05") / 4
        )

    def test_herald_uses_shatter_frequency_and_no_projectile_bonuses(self):
        self.gem["typeLine"] = "Herald of Ice"
        self.gem["properties"] = [
            {"name": "Level", "values": ["6"]},
            {"name": "Attack Damage", "values": ["110%"]},
            {"name": "Quality", "values": ["+10%"]},
        ]
        self.gem["gemTabs"][0]["pages"] = [{"skillName": "Explosion"}]
        self.gem["socketedItems"][0]["typeLine"] = "Elemental Focus"
        self.gear[0]["explicitMods"] = ["+2 to Level of all Projectile Skills"]
        self.req["skill"].update(name="Herald of Ice", part="Explosion")
        self.req["scenario"].update(activeBuffs=["Herald of Ice"], killRate=3)
        self.assertIsNone(self.skill()["dps"])
        self.req["scenario"]["eventsPerSecond"] = 2
        hit = self.skill()
        self.assertEqual(hit["effectiveLevel"], 6)
        self.assertEqual(
            hit["dps"], D(24) * D("1.1") ** 2 * D("1.25") ** 2 * D("1.05") * 2
        )
        self.req["scenario"]["eventsPerSecond"] = 4
        with self.assertRaisesRegex(StateError, "DPS_HERALD_SCENARIO"):
            self.skill()

    def test_shards_are_not_seven_hits_and_triggered_dps_requires_rate(self):
        self.req["skill"]["part"] = "Shards"
        self.gem["socketedItems"].append(
            {"socket": 2, "typeLine": "Frozen Spite", "support": True}
        )
        hit = self.skill()
        self.assertIsNone(hit["dps"])
        self.assertEqual(hit["afterConversionAndGains"]["Cold"], 24)
        self.assertEqual(hit["status"], "per-hit")
        self.assertIn("Frozen Spite: Ice Fragments", hit["excluded"])
        self.req["scenario"]["eventsPerSecond"] = 2
        self.assertEqual(self.skill()["dps"], hit["averageHit"] * 2)

    def test_bad_requests_emit_only_a_structured_error(self):
        for body, code in [
            ('{"baseline": 0, "baseline": 1}', "DUPLICATE_FIELD"),
            (
                dict(self.req, compare={"snapshot": {}, "items": {}}),
                "DPS_ONE_COMPARISON_REQUIRED",
            ),
            (
                dict(self.req, scenario=dict(self.req["scenario"], hitChance=1.25)),
                "DPS_INVALID_SCENARIO",
            ),
            (
                dict(self.req, scenario=dict(self.req["scenario"], eventsPerSecond=9)),
                "DPS_RATE_ALREADY_DERIVED",
            ),
            (
                dict(self.req, skill=dict(self.req["skill"], part="Total")),
                "DPS_UNSUPPORTED_SKILL_PART",
            ),
            ({"baseline": {"weapon": {"properties": []}}}, "DPS_INVALID_APS"),
        ]:
            with self.subTest(code=code):
                result = self.run_cli(body)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(result.stdout)
                self.assertEqual(json.loads(result.stderr)["error"]["code"], code)
