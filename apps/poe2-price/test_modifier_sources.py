"""Source-aware request, planning and listing evidence without actual game data."""

from copy import deepcopy
import json
import unittest

from appraisal import STRATEGY
from appraisal_service import Comparison
import market_bridge
from prepare import modifier_index
from test_buyers import fields, make_comparison, modifier, sword, weapon
from test_appraisal import lexicon, req, select, weight_table

TERMS = [
    ("crafted", 3035140377, "#全部攻擊技能等級", "# to Level of all Attack Skills"),
    (
        "fractured",
        387439868,
        "增加#%攻擊元素傷害",
        "#% increased Elemental Damage with Attacks",
    ),
    (
        "rune",
        3885405204,
        "弓的攻擊額外發射#支箭矢",
        "Bow Attacks fire # additional Arrows",
    ),
    (
        "rune",
        2463230181,
        "弓攻擊擁有#%滿溢機率發射一個額外投射物",
        "Bow Attacks have #% Surpassing chance to fire an additional Projectile",
    ),
    (
        "rune",
        1963398329,
        "可以有#個額外工藝詞綴",
        "Can have # additional Crafted Modifier",
    ),
]


def bow():
    q = sword(pdps=302.6, edps=137.36, dps=439.96, crit=5, aps=1.36)
    q["corrupted"] = True
    q["lines"] = [
        dict(kind=d, text=t)
        for (d, *_), t in zip(
            TERMS,
            [
                "+2全部攻擊技能等級",
                "增加89(87-100)%攻擊元素傷害",
                "弓的攻擊額外發射1支箭矢",
                "弓攻擊擁有+50%滿溢機率發射一個額外投射物",
                "可以有1個額外工藝詞綴",
            ],
        )
    ]
    return q


def matched():
    obj = weapon()
    obj.update(corrupted=True, metrics=dict(dps=465, pdps=335))
    obj["properties"][1]["values"] = ["1.40"]
    obj["explicitMods"] = [
        modifier(3035140377, "+2 to Level of all [Attack] Skills", "crafted"),
        modifier(387439868, "91% increased Elemental Damage with Attacks", "fractured"),
    ]
    obj["runeMods"] = [
        modifier(3885405204, "Bow [Attack|Attacks] fire an additional Arrow", "rune"),
        modifier(
            2463230181,
            "Bow Attacks have +50% Surpassing chance to fire an additional Projectile",
            "rune",
        ),
        modifier(1963398329, "Can have 1 additional Crafted Modifier", "rune"),
    ]
    return obj


class ModifierSources(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()
        for d, n, t, en in TERMS:
            self.v.sources[d][t] = dict(stat=f"{d}.stat_{n}", local="", ref=en)
        self.v.level_keys.add("c3035140377")
        self.q = bow()

    def test_only_pinned_matching_ids(self):
        d, n, t, en = TERMS[3]
        official = [dict(id=f"{d}.stat_{n}", text=en)]
        record = dict(
            better=1,
            ref="#% Surpassing chance to fire an additional Arrow",
            matchers=[{"string": t}],
            trade=dict(ids={d: [f"{d}.stat_{n}"]}),
        )
        self.assertEqual(
            modifier_index(d, official, [record])[t]["stat"], official[0]["id"]
        )
        self.assertFalse(modifier_index("fractured", official, [record]))
        self.assertFalse(modifier_index(d, [dict(official[0], text="Other")], [record]))
        self.assertFalse(modifier_index(d, official, [dict(record, better=-1)]))

    def test_replay_bow(self):
        steps = select(self.v, self.q)
        self.assertEqual(len(steps), 3)
        intrinsic = dict(c3035140377=2, r3885405204=1, r2463230181=50)
        self.assertEqual(
            fields(steps[0]),
            dict(
                **intrinsic,
                f387439868=89,
                r1963398329=1,
                dps=439.96,
                pdps=302.6,
                crit=5,
                aps=1.36,
            ),
        )
        self.assertEqual(
            fields(steps[1]),
            dict(
                **intrinsic,
                f387439868=85,
                r1963398329=1,
                dps=395.964,
                pdps=272.34,
                crit=5,
                aps=1.36,
            ),
        )
        self.assertEqual(
            fields(steps[2]),
            dict(**intrinsic, dps=395.964, pdps=272.34, crit=5, aps=1.36),
        )
        for label in ("工藝攻擊技能", "符文滿溢", "破裂攻擊元素傷", "符文工藝位"):
            self.assertIn(label, steps[0]["detail"])
        self.assertIn("破裂", steps[2]["change"])
        self.assertIn("工藝位", steps[2]["change"])
        reverse = dict(self.q, lines=list(reversed(self.q["lines"])))
        self.assertEqual(steps, select(self.v, reverse))
        compiled = dict(
            id=self.q["id"],
            at=self.q["at"],
            league="Test",
            base="Test Bow",
            rarity="rare",
            unidentified=False,
            corrupted=True,
            filters=steps[0]["filters"],
        )

        def run(data, reviewed=None):
            return market_bridge.build(data, "Test", {"Test Bow"}, reviewed=reviewed)

        with self.assertRaises(ValueError):
            run(compiled)
        with self.assertRaises(ValueError):
            run(compiled, dict(pdps=302.6))
        query = run(compiled, fields(steps[0]))["query"]
        self.assertEqual(
            query["filters"]["misc_filters"]["filters"]["corrupted"]["option"], "true"
        )
        self.assertEqual(
            {f["id"] for f in query["stats"][0]["filters"]},
            {f"{d}.stat_{n}" for d, n, *_ in TERMS},
        )
        self.assertNotIn("explicit.stat_", json.dumps(query))
        for key in ("x1", "crafted.stat_1", "d2", "r33333333333"):
            extra = dict(compiled, filters=compiled["filters"] + [dict(key=key, min=1)])
            with self.assertRaises(ValueError):
                run(extra, dict(fields(steps[0]), **{key: 1}))

    def test_missing_mismatched_and_mixed_provenance(self):
        comp = make_comparison(self.v, self.q)
        good = matched()
        self.assertEqual(comp.exclusion(good), "")
        self.assertTrue(comp.better(good))
        split = deepcopy(good)
        split["craftedMods"] = [split["explicitMods"].pop(0)]
        self.assertEqual(comp.exclusion(split), "")
        for attr, index in (
            ("explicitMods", 0),
            ("explicitMods", 1),
            ("runeMods", 0),
            ("runeMods", 1),
            ("runeMods", 2),
        ):
            entry = deepcopy(good)
            mod = entry[attr].pop(index)
            with self.assertRaises(ValueError):
                comp.exclusion(entry)
            self.assertFalse(comp.better(entry))
            # The same numeric ID in a conventional explicit slot cannot substitute.
            entry["explicitMods"].append(
                modifier(mod["hash"].split("_")[-1], mod["description"])
            )
            self.assertEqual(comp.exclusion(entry), "otherDomain")
            self.assertFalse(comp.better(entry))
        stale = deepcopy(good)
        stale["runeMods"][1]["description"] = (
            "40% Surpassing chance to fire an additional Projectile"
        )
        with self.assertRaises(ValueError):
            comp.exclusion(stale)
        self.assertFalse(comp.better(stale))
        comp.target.expected = 3
        broad = Comparison(comp.service, {}, comp.target)
        self.assertEqual(broad.exclusion(good), "")
        self.assertFalse(broad.better(good))
        self.assertEqual(comp.target.item.strategy, STRATEGY)

    def test_untrusted_or_unresolved_sources(self):
        for data in (
            dict(self.q, source="ocr", advanced=False),
            dict(self.q, lines=self.q["lines"] * 2),
            dict(self.q, lines=[dict(kind="crafted", text="弓的攻擊額外發射1支箭矢")]),
            dict(self.q, lines=[dict(kind="rune", text="備註: 10")]),
            dict(
                self.q,
                lines=[dict(kind="fractured", text="增加190(87-100)%攻擊元素傷害")],
            ),
        ):
            with self.assertRaises(ValueError):
                select(self.v, data)
        single = req(base="Test Glove", lines=[dict(kind="rune", text="+30最大生命")])
        self.assertFalse(select(self.v, single))

    def test_specials_not_absorbed_by_panel_or_total_resists(self):
        self.v.sources["fractured"]["附加#至#物理傷害"] = dict(
            stat="fractured.stat_123", ref="Adds # to # Physical Damage", local=""
        )
        self.v.sources["rune"]["#%火焰抗性"] = dict(
            stat="rune.stat_71", ref="#% to Fire Resistance", local=""
        )
        self.v.index["#%冰冷抗性"] = dict(
            stat="explicit.stat_72", ref="#% to Cold Resistance", local=""
        )
        q = sword()
        q["lines"] = [dict(kind="fractured", text="附加10至20物理傷害")]
        roll = self.v.read(q)
        self.assertEqual(fields(select(self.v, q)[0])["f123"], 15)
        self.assertEqual(
            next(r.value for r in roll.rolls if r.key == "dps"), q["metrics"]["dps"]
        )
        gem = req("+55最大生命", "+31%冰冷抗性", base="Test Glove")
        gem["lines"].append(dict(kind="rune", text="+15%火焰抗性"))
        keys = {r.key for r in self.v.read(gem).rolls}
        self.assertEqual(keys, {"x7", "x72", "r71"})
        ranks = weight_table().receipt(self.v.read(self.q))
        self.assertTrue(all(r["tier"] == 0 for r in ranks if r["key"][0] in "rc"))
