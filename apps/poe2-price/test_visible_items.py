"""Check cross-source interpretation without querying a market or a game."""

import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from appraisal import BASE_IMPLICITS, Vocabulary
from prepare_way_impact import base_implicits
from test_appraisal import lexicon, req


def visible(*lines, base="Test Glove", source="memory"):
    return req(
        base=base,
        source=source,
        advanced=False,
        lines=[dict(kind="plain", text=text) for text in lines],
    )


class BaseImplicits(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()
        self.bases = [
            dict(
                name="Test Glove",
                implicits=[
                    "+(7–13) to maximum [Life|Life]",
                    "5% increased Movement Speed",
                    "Adds (1–3) to (5–8) Cold damage to Attacks",
                ],
            )
        ]
        self.index = base_implicits(self.v, self.bases)
        self.v.set_base_implicits(self.index)

    def test_match_only_exact_base_template_and_full_numeric_tuple(self):
        for source in ("memory", "ocr", "clipboard"):
            for line in (
                "+7最大生命",
                "+13最大生命",
                "增加5%移動速度",
                "攻擊附加3至8冰冷傷害",
            ):
                result = self.v.read(visible(line, "+3全部法術技能等級", source=source))
                self.assertEqual([x.key for x in result.rolls], ["x1"])
                self.assertEqual(result.omitted_base_lines, 1)
            for line in (
                "+6最大生命",
                "+14最大生命",
                "增加6%移動速度",
                "攻擊附加4至7冰冷傷害",
                "攻擊附加3至9冰冷傷害",
            ):
                result = self.v.read(visible(line, source=source))
                self.assertEqual(len(result.rolls), 1)
                self.assertEqual(result.omitted_base_lines, 0)
            self.assertTrue(
                self.v.read(
                    visible("+7最大生命", base="Test Weapon", source=source)
                ).rolls
            )

    def test_remove_before_duplicate_detection_and_never_override_known_domains(self):
        same = self.v.read(visible("+11最大生命", "+120最大生命"))
        self.assertEqual([(x.key, x.value) for x in same.rolls], [("x7", 120)])
        both = self.v.read(visible("+11最大生命", "+12最大生命"))
        self.assertFalse(both.rolls)
        for kind, key in (
            ("explicit", "x7"),
            ("rune", "r7"),
            ("fractured", "f7"),
            ("crafted", "c7"),
            ("desecrated", "d7"),
        ):
            copy = self.v.read(
                req(
                    base="Test Glove",
                    lines=[
                        dict(kind="implicit", text="+11最大生命"),
                        dict(kind=kind, text="+12最大生命"),
                    ],
                )
            )
            self.assertEqual([x.key for x in copy.rolls], [key])
            self.assertEqual(copy.omitted_base_lines, 0)

    def test_index_contains_only_verified_catalog_templates(self):
        aliases = self.bases + [
            dict(name="Test Bow", implicits=["+(7–13) to maximum Life"]),
            dict(name="Test Bow", implicits=["+(12–18) to maximum Life"]),
            dict(
                name="Test Jewel",
                implicits=[
                    "+(13–7) to maximum Life",
                    "x +5 to maximum Life",
                    "+(1–50001) to maximum Life",
                    "# to maximum Life",
                    "+(10–11) to unknown term",
                    "+(1–2–3) to maximum Life",
                ],
            ),
            dict(name="Missing", implicits=["+5 to maximum Life"]),
        ]
        self.assertEqual(base_implicits(self.v, aliases), self.index)
        self.assertEqual(list(self.index["bases"]), ["Test Glove"])
        self.assertEqual(len(self.index["bases"]["Test Glove"]), 3)
        for invalid in [
            dict(self.index, appraisal="other"),
            dict(self.index, bases={"Missing": {"#最大生命": [[1, 1]]}}),
            dict(self.index, bases={"Test Glove": {"#最大生命": [[1, True]]}}),
            dict(self.index, bases={"Test Glove": {"#最大生命": [[4, 1]]}}),
            dict(self.index, bases={"Test Glove": {"#最大生命": [[1, 1], [2, 2]]}}),
            dict(self.index, bases={"Test Glove": {"#不存在": [[1, 1]]}}),
        ]:
            with self.assertRaises(ValueError):
                self.v.set_base_implicits(invalid)

    def test_private_index_digest_and_optional_compatibility(self):
        with TemporaryDirectory() as folder:
            path = Path(folder)
            from appraisal import INDEX_REVISION

            doc = dict(
                revision=INDEX_REVISION,
                modifiers=self.v.index,
                categories=self.v.categories,
                sources=self.v.sources,
            )
            body = json.dumps(doc).encode()
            (path / "appraisal.json").write_bytes(body)
            settings = dict(appraisalSha256=hashlib.sha256(body).hexdigest())
            bases = [dict(EN="Test Glove", TW="測試手套", Group="armour")]
            request = visible("+8最大生命")
            self.assertTrue(
                Vocabulary.load(path, settings, bases, []).read(request).rolls
            )
            data = json.dumps(
                dict(self.index, appraisal=settings["appraisalSha256"])
            ).encode()
            (path / BASE_IMPLICITS).write_bytes(data)
            settings["baseImplicitsSha256"] = hashlib.sha256(data).hexdigest()
            self.assertFalse(
                Vocabulary.load(path, settings, bases, []).read(request).rolls
            )
            (path / BASE_IMPLICITS).write_bytes(data + b" ")
            with self.assertRaises(ValueError):
                Vocabulary.load(path, settings, bases, [])


class VisibleReferences(unittest.TestCase):
    def setUp(self):
        from test_weights import family, make

        self.v = lexicon()
        self.v.index["增加#%陷阱傷害"] = dict(
            stat="explicit.stat_23", local="", ref="#% increased Trap Damage"
        )
        self.v.bases["Test Belt"] = ("accessory", "測試腰帶")
        self.v.categories["Test Belt"] = "Belt"
        self.v.index["#最大魔力"] = dict(
            stat="explicit.stat_29", local="", ref="# to maximum Mana"
        )
        self.v.set_base_implicits(
            dict(
                format=1,
                appraisal="index",
                bases={"Test Belt": {"#最大魔力": [[7, 13]]}},
            )
        )
        self.table = make(
            family("Test Jewel", "增加#%陷阱傷害", [[1, [[9, 12]], 100]]),
            family("Belt", "#最大魔力", [[75, [[80, 120]], 100]]),
        )

    def test_verified_pool_but_no_tier_bonus_or_valuation(self):
        from test_appraisal import select
        from test_buyers import fields

        for source in ("memory", "ocr"):
            for base, line, anchor in (
                ("Test Jewel", "增加11%陷阱傷害", {"x23": 11}),
                ("Test Belt", "+112最大魔力", {"x29": 112}),
            ):
                q = visible(line, base=base, source=source)
                q["rarity"] = "magic"
                item = self.v.read(q)
                self.assertEqual(self.table.rank(item, item.rolls[0]).tier, 0)
                steps = select(self.v, q, self.table)
                self.assertTrue(steps)
                self.assertEqual(fields(steps[0]), anchor)
                self.assertTrue(
                    all(
                        x["role"] == "reference" and fields(x).keys() == anchor.keys()
                        for x in steps
                    )
                )
                self.assertFalse(
                    select(self.v, dict(q, source="clipboard"), self.table)
                )

    def test_incompatible_unsupported_and_out_of_bounds_are_not_rescued(self):
        from test_appraisal import select

        for q in (
            visible("增加8%陷阱傷害", base="Test Jewel"),
            visible("增加13%陷阱傷害", base="Test Jewel"),
            visible("增加11%陷阱傷害", base="Test Belt"),
            visible("+112最大魔力", base="Test Jewel"),
            visible("+9最大魔力", base="Test Belt"),
            visible("+121最大魔力", base="Test Belt"),
            dict(visible("+112最大魔力", base="Test Belt"), metrics={"ilvl": 74}),
        ):
            self.assertEqual(select(self.v, q, self.table), [], q)

    def test_digest_required_for_changed_behavior(self):
        from test_appraisal import select

        self.v.base_implicits = {}
        self.assertEqual(
            select(self.v, visible("+112最大魔力", base="Test Belt"), self.table), []
        )

    def test_multiple_measured_defences_cannot_form_valuation(self):
        from test_appraisal import select
        from test_buyers import fields

        q = dict(visible(), metrics={"ev": 77, "es": 24})
        steps = select(self.v, q, self.table)
        self.assertTrue(steps)
        self.assertEqual(fields(steps[0]), q["metrics"])
        self.assertTrue(all(x["role"] == "reference" for x in steps))
