"""No credentials, real user copies or live market required."""

from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from appraisal import FLASK_AFFIXES
from appraisal_service import Comparison, Review
import market_bridge
from test_appraisal import lexicon, req, select
import test_observation
import tooltip_reader as ocr


class FlaskMarket(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()
        for name, tw in (
            ("Colossal Life Flask", "高階生命藥劑"),
            ("Ultimate Mana Flask", "終極魔力藥劑"),
            ("Dousing Charm", "滅火護符"),
        ):
            self.v.bases[name] = ("flask", tw)
            self.v.categories[name] = name.split()[-1]

    def request(self, *values, base="Colossal Life Flask", source="memory"):
        advanced = source == "clipboard"
        return req(
            source=source,
            base=base,
            rarity="magic",
            advanced=advanced,
            lines=[
                dict(kind="explicit" if advanced else "plain", text=x) for x in values
            ],
        )

    def query(self, q):
        item = self.v.read(q)
        steps = select(self.v, q)
        question = {
            k: q[k] for k in ("league", "at", "id", "base", "rarity", "corrupted")
        }
        question.update(filters=steps[0]["filters"], unidentified=False)
        payload = market_bridge.build(
            question,
            q["league"],
            self.v.bases,
            reviewed={r.key: r.value for r in item.rolls},
        )
        comparison = Comparison(
            SimpleNamespace(vocab=self.v), payload, Review(q, item, steps, 100)
        )
        return payload["query"]["stats"][0]["filters"], comparison

    def test_matching_flask_retains_both_rolls_before_reference(self):
        for source in ("memory", "ocr", "clipboard"):
            q = self.request("23%恢復量立即恢復", "增加50%獲得的充能", source=source)
            steps = select(self.v, q)
            self.assertEqual(
                [s["detail"] for s in steps],
                [
                    "立即恢復≥23%  獲得充能≥50%",
                    "立即恢復≥21%  獲得充能≥45%",
                    "立即恢復≥21%",
                ],
            )
            self.assertEqual(steps[2]["role"], "reference")
            stats, cmp = self.query(q)
            self.assertEqual(
                stats,
                [
                    {"id": "explicit.stat_2503377690", "value": {"min": 23}},
                    {"id": "explicit.stat_3196823591", "value": {"min": 50}},
                ],
            )
            self.assertIn("nextStep", cmp.advance(dict(offers=[], total=0)))
            self.assertNotIn("nextStep", cmp.advance(dict(offers=[{}], total=1)))

    def test_ordinary_charm_only_compares_its_roll(self):
        q = self.request(
            "增加52%獲得的充能",
            "+25%閃電抗性",
            "持續3秒",
            "目前有0充能次數",
            base="Dousing Charm",
            source="ocr",
        )
        steps = select(self.v, q)
        self.assertTrue(steps and all(s["role"] == "reference" for s in steps))
        self.assertEqual(steps[0]["filters"], [dict(key="x3196823591", min=52)])
        self.assertEqual([s["filters"][0]["min"] for s in steps], [52, 49, 47])
        for t in (
            "增加20%移動速度",
            "23%恢復量立即恢復",
            "每秒獲得15充能",
            "使用後恢復999生命",
        ):
            bad = self.request(t, base="Dousing Charm", source="clipboard")
            bad["metrics"] = {"ilvl": 80, "dps": 820, "life": 30}
            self.assertEqual(select(self.v, bad), [])
        with self.assertRaises(ValueError):
            self.v.read(dict(q, rarity="unique", name="Unknown"))

    def test_verified_direction_and_local_domain(self):
        q = self.request(
            "每次使用減少26(26-24)%充能",
            "增加30(26-30)%持續時間",
            base="Dousing Charm",
            source="clipboard",
        )
        stats, cmp = self.query(q)
        self.assertEqual(
            stats,
            [
                dict(id="explicit.stat_388617051", value={"max": -26}),
                dict(id="explicit.stat_2541588185", value={"min": 30}),
            ],
        )
        row = dict(
            baseType=q["base"],
            rarity="Magic",
            identified=True,
            explicitMods=[
                dict(
                    domain="explicit",
                    hash="stat.explicit.stat_388617051",
                    description="27% reduced Charges per use",
                ),
                dict(
                    domain="explicit",
                    hash="stat.explicit.stat_2541588185",
                    description="30% increased Duration",
                ),
            ],
        )
        self.assertEqual(cmp.exclusion(row), "")
        self.assertTrue(cmp.better(row))
        for wrong in (
            "26% increased Charges per use",
            "25% reduced Charges per use",
            "-26% reduced Charges per use",
            "",
        ):
            row["explicitMods"][0]["description"] = wrong
            with self.assertRaises(ValueError):
                cmp.exclusion(row)
        for line in (
            "每次使用減少27(26-24)%充能",
            "每次使用增加26%充能",
            "增加25(26-24)%獲得的充能",
        ):
            self.assertFalse(select(self.v, self.request(line)))

    def test_no_combining_unrelated_or_conflicting_conditions(self):
        for mods in (
            ("增加50%獲得的充能", "每秒獲得0.2充能"),
            ("增加50%獲得的充能", "增加50%獲得的充能"),
            ("增加30%持續時間", "使用後恢復80生命"),
            ("貧魔狀態時使用有60%更多恢復量",),
            ("增加58%恢復量", "23%恢復量立即恢復"),
        ):
            self.assertEqual(select(self.v, self.request(*mods)), [])
        self.assertEqual(len(select(self.v, self.request("每秒獲得0.15充能"))), 1)
        self.assertEqual(
            [
                s["filters"][0]["min"]
                for s in select(self.v, self.request("每秒獲得0.25充能"))
            ],
            [0.25, 0.2],
        )
        self.assertEqual(select(self.v, self.request("每秒獲得0.21充能")), [])

    def test_every_reviewed_template_has_a_reference_and_ocr_pattern(self):
        for template, f in FLASK_AFFIXES.items():
            base = {"Charm": "Dousing Charm", "Mana": "Ultimate Mana Flask"}.get(
                f.scope, "Colossal Life Flask"
            )
            for value in (f.minimum, f.maximum):
                text = template.replace("#", format(value, "g"))
                self.assertIsNotNone(ocr.FLASK_STAT.fullmatch(text))
                plan = select(self.v, self.request(text, base=base))
                self.assertEqual(plan[0]["role"], "reference")
                self.assertEqual(plan[0]["filters"], [dict(key=f.key, min=value)])


class ControllerFooter(unittest.TestCase):
    def test_same_row_requires_authoritative_stash_button(self):
        line = test_observation.Observation.ocr_line
        equip = line("裝備", 248, 599, 304, 632)
        take = line("從倉庫中取出", 375, 602, 516, 629)
        frame = object()
        with patch.object(
            ocr, "controller_button", return_value=("Y", 347, 613)
        ) as button:
            self.assertEqual(
                ocr.select_action([take, equip], 359, 179, frame=frame), ("stash", 615)
            )
            for entries in (
                [equip, take, line("購買", 348, 599, 395, 632)],
                [take, line("裝備", 391, 599, 430, 632)],
                [equip, line("從倉庫中取出", 375, 620, 516, 647)],
                [equip, line("購買物品", 375, 602, 516, 629)],
            ):
                with self.assertRaisesRegex(ocr.Reject, "UNSURE"):
                    ocr.select_action(entries, 359, 179, frame=frame)
            for proof in (None, ("X", 347, 613), ("Y", 247, 613), ("Y", 347, 630)):
                button.return_value = proof
                with self.assertRaisesRegex(ocr.Reject, "UNSURE"):
                    ocr.select_action([equip, take], 359, 179, frame=frame)
            button.return_value = ("Y", 347, 613)
            equip.recognition = 0.88
            with self.assertRaisesRegex(ocr.Reject, "UNSURE"):
                ocr.select_action([equip, take], 359, 179, frame=frame)

    def test_controller_panel_confirmations_are_still_independent(self):
        line = test_observation.Observation.ocr_line
        frame = SimpleNamespace(shape=(1440, 2560, 3))
        lines = [
            line("測試高階生命藥劑", 265, 190, 451, 219),
            line("23%恢復量立即恢復", 260, 430, 452, 460),
            line("增加50%獲得的充能", 255, 465, 459, 497),
            line("目前有0充能次數", 261, 335, 455, 367),
            line("裝備", 248, 599, 304, 632),
            line("從倉庫中取出", 375, 602, 516, 629),
        ]
        reader = ocr.Reader()
        reader.reader = Mock()
        with (
            patch.object(ocr, "controller_button", return_value=("Y", 347, 613)),
            patch.object(ocr, "corruption", return_value=False),
        ):
            for number in (23, 28):
                reader.reader.recognize.side_effect = [
                    ("測試高階生命藥劑", 0.99),
                    (f"{number}%恢復量立即恢復", 0.98),
                    ("增加50%獲得的充能", 0.99),
                ]
                got = reader.panel(frame, lines, 359, 179, "magic")
                self.assertEqual(got["action"], "stash")
                self.assertEqual(
                    got["stats"],
                    [x.text for x in lines[(1 if number == 23 else 2) : 3]],
                )
