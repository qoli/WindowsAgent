"""Regression cases for comparisons with incomplete item information."""

import unittest

from test_appraisal import lexicon, req, select
from test_buyers import fields
from test_visible_items import visible
from test_weights import family, make


class VisibleGuards(unittest.TestCase):
    def setUp(self):
        v = self.v = lexicon()
        for term, n in (
            ("#點智慧", 30),
            ("#命中值", 31),
            ("#未知屬性", 32),
            ("#點力量", 33),
            ("增加#%承受傷害", 34),
        ):
            v.index[term] = dict(stat=f"explicit.stat_{n}", local="", ref="test")
        v.set_base_implicits(
            dict(
                format=1,
                appraisal="index",
                bases={"Test Glove": {"#點力量": [[10, 20]]}},
            )
        )
        self.table = make(
            family("Staff", "#點智慧", [[40, [[20, 30]], 100]]),
            family("Gloves", "#命中值", [[45, [[150, 250]], 100]]),
            family("Gloves", "#未知屬性", [[1, [[1, 30]], 100]]),
            family("Gloves", "增加#%承受傷害", [[1, [[1, 30]], 100]]),
            family("Gloves", "#點力量", [[20, [[9, 30]], 100]]),
        )

    def test_lower_scores_and_one_defence_are_only_comparisons(self):
        for source in ("memory", "ocr"):
            for q, key, n in (
                (visible("+28點智慧", base="Test Weapon", source=source), "x30", 28),
                (dict(visible(source=source), metrics={"es": 102}), "es", 102),
            ):
                steps = select(self.v, q, self.table)
                self.assertTrue(steps)
                self.assertEqual(fields(steps[0]), {key: n})
                self.assertTrue(all(step["role"] == "reference" for step in steps))
        for q in (
            visible("+31點智慧", base="Test Weapon"),
            dict(visible("+28點智慧", base="Test Weapon"), metrics={"ilvl": 39}),
        ):
            self.assertFalse(select(self.v, q, self.table))

    def test_in_pool_secondary_does_not_acquire_price_weight(self):
        for source in ("memory", "ocr"):
            q = visible("+210命中值", source=source)
            steps = select(self.v, q, self.table)
            self.assertEqual(len(steps), 1)
            self.assertEqual(steps[0]["role"], "reference")
            self.assertEqual(steps[0]["basis"], "secondary")
            self.assertEqual(fields(steps[0]), {"x31": 210})
            self.assertEqual(self.table.receipt(self.v.read(q))[0]["score"], 0)
            good = visible("+112最大生命", "增加15%移動速度", source=source)
            self.assertEqual(
                select(self.v, good, self.table),
                select(
                    self.v, dict(good, lines=good["lines"] + q["lines"]), self.table
                ),
            )
        for q in (
            visible("+210命中值", source="clipboard"),
            visible("+210命中值", base="Test Weapon"),
            visible("+251命中值"),
            visible("+210命中值", "+209命中值"),
            dict(visible("+210命中值"), metrics={"ilvl": 44}),
            visible("+12未知屬性"),
            visible("增加16%承受傷害"),
            req("+210命中值", base="Test Glove"),
        ):
            self.assertFalse(select(self.v, q, self.table), q)

    def test_overlapping_base_lines_only_bound_a_separate_comparison(self):
        for lines in (("+13點力量", "+15點力量"), ("+15點力量", "+13點力量")):
            q = visible(*lines)
            self.assertFalse(self.v.read(q).rolls)
            steps = select(self.v, q, self.table)
            self.assertEqual(len(steps), 1)
            self.assertEqual(
                (steps[0]["role"], steps[0]["basis"]), ("reference", "overlap")
            )
            self.assertEqual(fields(steps[0]), {"x33": 13})
        for q in (
            visible("+13點力量"),
            visible("+13點力量", "+13點力量"),
            visible("+13點力量", "+15點力量", "+16點力量"),
            visible("+13點力量", "+15點力量", source="ocr"),
            visible("+13點力量", "+15點力量", source="clipboard"),
            dict(visible("+13點力量", "+15點力量"), metrics={"ilvl": 19}),
        ):
            self.assertFalse(select(self.v, q, self.table), q)
        main = visible("+112最大生命", "增加15%移動速度")
        self.assertEqual(
            select(self.v, main, self.table),
            select(
                self.v,
                visible("+112最大生命", "增加15%移動速度", "+13點力量", "+15點力量"),
                self.table,
            ),
        )


class VisibleEffects(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()
        self.v.set_base_implicits(
            dict(
                format=1,
                appraisal="index",
                bases={"Test Glove": {"#最大生命": [[5, 8]]}},
            )
        )
        self.table = make(family())
        self.q = visible("+120最大生命", "增加15%移動速度")
        self.listing = dict(
            baseType="Test Glove", rarity="Rare", identified=True, explicitMods=[]
        )

    def comparison(self, q=None):
        from types import SimpleNamespace
        from appraisal_service import Comparison, Review
        from market_bridge import build

        q = q or self.q
        steps = select(self.v, q, self.table)
        item = self.v.read(q)
        service = SimpleNamespace(vocab=self.v, cache={}, use_cache=True)
        target = Review(q, item, steps, 1000)
        question = {
            k: q[k] for k in ("id", "at", "league", "base", "rarity", "corrupted")
        }
        question.update(filters=steps[0]["filters"], unidentified=False)
        raw = build(
            question,
            "Test",
            self.v.bases,
            reviewed={r.key: r.value for r in item.search_rolls},
        )
        return Comparison(service, raw, target)

    def test_exact_dictionary_equivalents_only(self):
        from test_buyers import modifier

        for source in ("memory", "ocr"):
            c = self.comparison(dict(self.q, source=source))
            self.assertEqual(c.target.steps[0]["effects"], {"x7": "cdfr"})
            groups = c.payload["query"]["stats"]
            self.assertEqual([g["type"] for g in groups], ["and", "count"])
            self.assertEqual(
                groups[0]["filters"], [dict(id="explicit.stat_11", value={"min": 15})]
            )
            self.assertEqual(groups[1]["value"], dict(min=1))
            self.assertEqual(
                groups[1]["filters"],
                [
                    dict(id=d + ".stat_7", value={"min": 120})
                    for d in ("explicit", "crafted", "desecrated", "fractured", "rune")
                ],
            )
        self.v.sources["crafted"]["#最大生命"]["stat"] = "crafted.stat_17"
        self.v.sources["rune"]["#最大生命"]["ref"] = "# reduced maximum Life"
        other = self.comparison(dict(self.q, corrupted=True))
        self.assertEqual(other.target.steps[0]["effects"], {"x7": "def"})
        copy = self.comparison(
            req("+120最大生命", "增加15%移動速度", base="Test Glove")
        )
        self.assertNotIn("effects", copy.target.steps[0])
        self.assertEqual(len(copy.payload["query"]["stats"]), 1)
        self.assertEqual(
            copy.exclusion(
                dict(
                    self.listing,
                    explicitMods=[
                        modifier(7, "+121 to maximum Life", "rune"),
                        modifier(11, "15% increased Movement Speed"),
                    ],
                )
            ),
            "otherDomain",
        )

    def test_effect_minimum_requires_exact_hash_domain_and_value(self):
        from test_buyers import modifier

        speed = modifier(11, "15% increased Movement Speed")

        def listing(mod):
            return dict(self.listing, explicitMods=[speed, mod])

        for d, prefix in (
            ("explicit", ""),
            ("crafted", "c"),
            ("fractured", "f"),
            ("rune", "r"),
            ("desecrated", "d"),
        ):
            c = self.comparison()
            self.assertEqual(
                c.exclusion(listing(modifier(7, "+120 to maximum Life", d))), ""
            )
            result = c.finish(
                dict(total=1, offers=[dict(currency="chaos", amount=3)], partial=False),
                5,
            )
            self.assertEqual(result.get("special", ""), prefix)
            replay = self.comparison()
            replay.service.cache = c.service.cache
            self.assertEqual(replay.cached(6).get("special", ""), prefix)
        c = self.comparison()
        self.assertEqual(
            c.exclusion(listing(modifier(7, "+121 to maximum Life", "enchant"))),
            "otherDomain",
        )
        for mod in (
            modifier(7, "+119 to maximum Life", "crafted"),
            modifier(7, "+130 reduced maximum Life", "fractured"),
            dict(modifier(7, "+129 to maximum Life", "rune"), domain="explicit"),
            modifier(77, "+200 to maximum Life", "rune"),
        ):
            with self.assertRaises(ValueError):
                c.exclusion(listing(mod))

    def test_split_lower_rolls_are_excluded_without_creating_a_partial_batch(self):
        from test_buyers import modifier

        c = self.comparison()
        speed = modifier(11, "15% increased Movement Speed")
        ordinary = modifier(7, "+90 to maximum Life")
        split = modifier(7, "+33 to maximum Life", "fractured")
        self.assertEqual(
            c.exclusion(dict(self.listing, explicitMods=[ordinary, split, speed])),
            "otherDomain",
        )
        self.assertFalse(c.special)
        strong = modifier(7, "+133 to maximum Life")
        self.assertEqual(
            c.exclusion(dict(self.listing, explicitMods=[strong, split, speed])), ""
        )
        self.assertEqual(c.special, {"f"})
        for line in ("+17 to maximum Life", "# to maximum Life"):
            unknown = modifier(7, line, "fractured")
            with self.assertRaises(ValueError):
                c.exclusion(dict(self.listing, explicitMods=[ordinary, unknown, speed]))

    def test_observed_rune_values_can_only_reduce_confidence(self):
        from test_buyers import modifier

        item = dict(
            self.listing,
            explicitMods=[
                modifier(7, "+95 to maximum Life"),
                modifier(11, "15% increased Movement Speed"),
            ],
        )
        for source in ("memory", "ocr"):
            for life in (74, 75, 76):
                q = visible(f"+{life}最大生命", "增加15%移動速度", source=source)
                c = self.comparison(q)
                self.assertEqual(c.fields["x7"], life)
                self.assertEqual(
                    c.target.steps[0].get("possibleRune", False), life == 75
                )
                self.assertEqual(c.exclusion(item), "")
                self.assertFalse(c.special)
                self.assertEqual(c.better(item), life != 75)
        copy = req("+75最大生命", "增加15%移動速度", base="Test Glove")
        self.assertNotIn("possibleRune", self.comparison(copy).target.steps[0])
        self.v.sources["rune"]["#最大生命"]["stat"] = "rune.stat_40"
        q = visible("+75最大生命", "增加15%移動速度")
        self.assertNotIn("possibleRune", self.comparison(q).target.steps[0])

    def test_pseudo_resistance_includes_matching_special_sources(self):
        from test_buyers import modifier

        for template, n, en in (
            ("#%火焰抗性", 31, "Fire"),
            ("#%閃電抗性", 32, "Lightning"),
        ):
            spec = dict(
                stat=f"explicit.stat_{n}", local="", ref=f"#% to {en} Resistance"
            )
            self.v.index[template] = spec
            self.v.sources["rune"][template] = dict(spec, stat=f"rune.stat_{n}")
        q = visible("+130最大生命", "+30%火焰抗性", "+35%閃電抗性")
        c = self.comparison(q)
        self.assertEqual(c.fields["res"], 65)
        self.assertNotIn("possibleRune", c.target.steps[0])
        collision = self.comparison(
            visible("+130最大生命", "+18%火焰抗性", "+47%閃電抗性")
        )
        self.assertTrue(collision.target.steps[0]["possibleRune"])
        self.assertEqual(c.fields, collision.fields)
        self.assertNotEqual(c.cache_key, collision.cache_key)
        self.assertEqual(c.target.steps[0]["effects"]["res"], "total")
        item = dict(
            self.listing,
            explicitMods=[
                modifier(7, "+140 to maximum Life"),
                modifier(31, "+31% to Fire Resistance"),
            ],
            runeMods=[modifier(32, "+36% to Lightning Resistance", "rune")],
        )
        self.assertEqual(c.exclusion(item), "")
        self.assertFalse(c.better(item))
        self.assertEqual(
            c.finish(
                dict(total=1, offers=[dict(currency="chaos", amount=3)], partial=False),
                5,
            )["special"],
            "r",
        )
        item["runeMods"] = [modifier(32, "+1% to Lightning Resistance", "rune")]
        self.assertEqual(self.comparison(q).exclusion(item), "otherDomain")

    def test_two_ended_effects_without_adds_need_the_exact_english_template(self):
        from test_buyers import modifier

        template = "#至#點物理荊棘傷害"
        spec = dict(
            stat="explicit.stat_41", local="", ref="# to # Physical Thorns damage"
        )
        self.v.index[template] = spec
        self.v.sources["crafted"][template] = dict(spec, stat="crafted.stat_41")
        self.table = make(
            family("Gloves", template, [[45, [[100, 140], [150, 200]], 100]])
        )
        c = self.comparison(visible("138至163點物理荊棘傷害"))
        self.assertEqual(c.fields, {"x41": 150})
        self.assertIn("物理荊棘均傷", c.target.steps[0]["detail"])
        for desc in (
            "130 to 173 [Physical|Physical] [Thorns|Thorns] damage",
            "118 to 182 Physical Thorns damage",
        ):
            item = dict(self.listing, explicitMods=[modifier(41, desc, "crafted")])
            self.assertEqual(c.exclusion(item), "")
        for desc in (
            "130 to 173 Physical damage",
            "130 to 173 Physical Thorns damage 2",
            "130 to 169 Physical Thorns damage",
            "173 to 130 Physical Thorns damage",
            "130 to 173 reduced Physical Thorns damage",
        ):
            with self.assertRaises(ValueError):
                c.exclusion(
                    dict(self.listing, explicitMods=[modifier(41, desc, "crafted")])
                )

    def test_special_source_withdraws_earlier_ceiling_before_caching(self):
        from test_buyers import modifier

        ordinary = modifier(7, "+121 to maximum Life")
        special = modifier(7, "+121 to maximum Life", "crafted")
        speed = modifier(11, "15% increased Movement Speed")
        for order in ((ordinary, special), (special, ordinary)):
            c = self.comparison()
            offers = []
            for m in order:
                item = dict(self.listing, explicitMods=[speed, m])
                self.assertEqual(c.exclusion(item), "")
                offer = dict(amount=3, currency="chaos")
                if c.better(item):
                    offer["better"] = True
                offers.append(offer)
            if order[0] == ordinary:
                self.assertTrue(offers[0]["better"])
            response = c.finish(dict(total=2, offers=offers, partial=False), 5)
            replay = self.comparison()
            replay.service.cache = c.service.cache
            for entry in (response, replay.cached(6)):
                self.assertEqual(entry["special"], "c")
                self.assertTrue(all("better" not in row for row in entry["offers"]))


class VisiblePanel(unittest.TestCase):
    def panel(self, *lines, unconfirmed=""):
        from types import SimpleNamespace
        from unittest.mock import patch
        import tooltip_reader as ocr

        def row(s, y):
            return SimpleNamespace(
                text=s, center=(810, y), detection=0.9, recognition=0.97
            )

        reader = ocr.Reader()
        reader.confirm = lambda frame, line, score: (
            "" if line.text == unconfirmed else ocr.norm(line.text)
        )
        rows = [row("測試護符", 26)]
        rows += [row(s, 110 + 31 * i) for i, s in enumerate(lines)]
        rows.append(row("從倉庫中取出", 185 + 31 * len(lines)))
        with patch.object(ocr, "corruption", return_value=False):
            return reader.panel(None, rows, 810, 0, "magic")["stats"]

    def test_confirmed_secondary_effects_survive_the_ocr_filter(self):
        lines = [
            "7.8每秒生命回復",
            "138至163點物理荊棘傷害",
            "每個被擊殺的敵人,獲得15魔力",
            "每個被擊殺的敵人,獲得8生命",
            "擊殺時恢復1%生命",
            "+1最大元素灌注數量",
            "增加等同於你8%最大能量護盾的異常狀態門檻",
            "若你近期未遭暈眩,增加20%暈眩門檻",
        ]
        self.assertEqual(self.panel(*lines), lines)
        self.assertEqual(self.panel(*lines, unconfirmed=lines[0]), lines[1:])
        self.assertEqual(
            self.panel(
                "-1每秒生命回復",
                "7..8每秒生命回復",
                "138至點物理荊棘傷害",
                "擊殺時恢復1%生命備註",
                "每個被擊殺的敵人,失去8生命",
                "+80最大生命",
            ),
            ["+80最大生命"],
        )

    def test_ocr_optional_level_is_only_usable_once(self):
        life, a, b = "+80最大生命", "物品等級:74", "物品等級:100"
        self.assertEqual(self.panel(life, b), [life, b])
        for other in (a, b, "物品等級:101", "物品等級:00", "物品等級:??"):
            for x, y in ((other, a), (a, other)):
                self.assertEqual(self.panel(x, life, y), [life])
        self.assertEqual(self.panel(a, life, b, unconfirmed=b), [life])
