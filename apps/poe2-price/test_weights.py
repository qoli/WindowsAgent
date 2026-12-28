"""Synthetic tier pages, planner receipts and slot-specific comparisons."""

from dataclasses import replace
import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from appraisal import Observation, Roll
from buyers import compatible
from prepare_tiers import FORMAT, SOURCE, _PAGES, parse_roll, read_page
from test_appraisal import lexicon, req, select, weight_table
from weights import TABLE, WeightTable


def family(pool="Gloves", template="#最大生命", tiers=None):
    return dict(
        category=pool,
        template=template,
        family="Life",
        side=1,
        pages=[{"Gloves": "Gloves_str", "Ring": "Rings"}.get(pool, "Sapphire")],
        tiers=tiers
        or [[60, [[140, 159]], 100], [54, [[120, 139]], 200], [40, [[100, 119]], 500]],
    )


def make(*families, overrides=b""):
    return WeightTable(
        json.dumps(dict(families=families)).encode(), TABLE.read_bytes(), overrides
    )


def life(slot="手套", pool="Gloves", advanced=True):
    return Observation(
        "accessory" if pool == "Ring" else "armour",
        slot,
        "樣品",
        "rare",
        None,
        (Roll("x1", "生命", 129, "", "#最大生命", "+129(120-139)最大生命"),),
        pool=pool,
        advanced=advanced,
        ilvl=82,
    )


class Data(unittest.TestCase):
    def test_normal_data_only_no_javascript(self):
        def row(level, text, spawn=100):
            return dict(
                Level=level,
                str=text,
                DropChance=spawn,
                ModFamilyList=["Life"],
                ModGenerationTypeID=1,
            )

        raw = dict(
            opt=dict(ItemClassesCode="Ring"),
            normal=[
                row(45, "+(100—119)最大生命"),
                row(54, "<span>+(120—139)</span> 最大生命"),
                row(65, "+(150—170)最大生命<br />+2智慧"),
                row(60, "+(140—149)最大生命", 0),
                row(32, "+(80—99)其他數值"),
            ],
            other=[row(79, "+(160—200)最大生命")],
        )
        page = ("new ModsView(" + json.dumps(raw) + "); ignored()").encode()
        resolved = list(read_page("Rings", page, {"#最大生命"}))
        self.assertEqual(len(resolved), 1)
        self.assertEqual([x[0] for x in resolved[0][-1]], [54, 45])
        for wrong in (b"{}", page + page):
            with self.assertRaises(ValueError):
                list(read_page("Rings", wrong, {"#最大生命"}))
        with self.assertRaises(ValueError):
            list(read_page("Belts", page, {"#最大生命"}))
        self.assertEqual(
            parse_roll("攻擊附加(1—2)至(8—12)火焰傷害"),
            ("攻擊附加#至#火焰傷害", ((1, 2), (8, 12))),
        )
        self.assertIsNone(parse_roll("+(90—81)最大生命"))

    def test_bound_to_vocabulary_and_digest(self):
        vocab = lexicon()
        data = dict(
            format=FORMAT,
            source=SOURCE,
            appraisal=vocab.digest,
            pages={k: "a" * 64 for k in _PAGES},
            families=[family()],
        )
        with TemporaryDirectory() as temp:
            root = Path(temp)

            def load(sample, incorrect=False):
                body = json.dumps(sample).encode()
                (root / "affix_tiers.json").write_bytes(body)
                settings = dict(
                    affixTiersSha256="x"
                    if incorrect
                    else hashlib.sha256(body).hexdigest()
                )
                return WeightTable.load(root, settings, vocab)

            with self.assertRaises(ValueError):
                load(data, True)
            for delta in [
                dict(format=9),
                dict(source="other"),
                dict(appraisal="wrong"),
                dict(pages={}),
                dict(families=[]),
                dict(families=[family(template="#虛構詞")]),
                dict(families=[family(tiers=[[1, [[2, 1]], 1]])]),
            ]:
                with self.assertRaises(ValueError):
                    load(dict(data, **delta))

    def test_reject_corrupt_tables_and_unverified_overrides(self):
        rules = TABLE.read_bytes()
        for bad in [
            rules.replace(b"100", b"101", 1),
            rules.split(b"\n", 1)[0],
            rules + rules.splitlines()[1],
        ]:
            self.assertRaises(ValueError, WeightTable, b'{"families":[]}', bad)
        header = "詞池,詞綴模板,權重,說明\n"
        line = "Gloves,#最大生命,99,測試\n"
        for wrong in [
            line * 2,
            line.replace("99", "-1"),
            line.replace("Gloves", "Ring"),
            line.replace("#最大生命", "未收錄"),
        ]:
            self.assertRaises(
                ValueError, make, family(), overrides=(header + wrong).encode()
            )
        base = make(family())
        changed = make(family(), overrides=(header + line).encode())
        self.assertNotEqual(base.digest, changed.digest)
        self.assertEqual(changed.receipt(life())[0]["base"], 99)
        self.assertEqual(changed.receipt(life("戒指", "Ring"))[0]["base"], 88)

    def test_exact_range_not_raw_number_or_spawn_weight(self):
        ring = family(
            "Ring",
            tiers=[
                [54, [[120, 139]], 1],
                [40, [[100, 119]], 1000],
                [30, [[80, 99]], 8000],
            ],
        )
        table = make(family(), ring)
        for obs, tier, bonus in [
            (life(), 2, 7),
            (life("戒指", "Ring"), 1, 12),
            (replace(life(), ilvl=53), 0, 0),
            (life(advanced=False), 0, 0),
        ]:
            r = table.receipt(obs)[0]
            self.assertEqual((r["tier"], r["score"] - r["base"]), (tier, bonus))
        other = family(tiers=[[54, [[120, 139]], 1], [40, [[100, 119]], 7]])
        self.assertEqual(make(other, family()).receipt(life())[0]["tier"], 0)
        self.assertEqual(table.receipt(replace(life(), unique="傳奇"))[0]["tier"], 0)
        observed = replace(
            life(), rolls=(replace(life().rolls[0], line="+129最大生命"),)
        )
        self.assertEqual(table.receipt(observed)[0]["tier"], 0)

    def test_no_free_bonus_for_single_tier_or_missing_evidence(self):
        obs = life()
        table = make(family(tiers=[[1, [[120, 139]], 1000]]))
        self.assertEqual(
            table.receipt(obs)[0],
            dict(kind="life", key="x1", score=93, base=93, tier=1),
        )
        missing = replace(obs, rolls=(replace(obs.rolls[0], template="#未驗證"),))
        self.assertEqual(table.receipt(missing)[0]["score"], 0)

    def test_no_cross_build_groups(self):
        tests = [
            ("珠寶", ["minion", "attack"], ["召喚物傷害", "強化攻擊傷害"], False),
            ("珠寶", ["minion", "presence"], ["召喚物攻擊速度", "存在範圍"], True),
            (
                "珠寶",
                ["critical", "damage", "mark"],
                ["暴擊", "閃電傷害", "印記"],
                True,
            ),
            ("珠寶", ["damage", "guard"], ["冰冷傷害", "最大能量護盾"], False),
            ("珠寶", ["attack", "mechanic"], ["匕首傷害", "危險滿溢"], False),
            ("法器", ["defence", "mana"], ["能量護盾", "最大魔力"], True),
            ("長杖", ["mana", "regen"], ["魔力", "回魔"], True),
            ("長杖", ["extra", "ailment"], ["冰冷傷害", "感電機率"], False),
            ("長杖", ["extra", "ailment"], ["閃電傷害", "感電機率"], True),
            ("手套", ["attack_speed", "cast"], ["攻速", "施速"], False),
        ]
        for slot, roles, lines, expected in tests:
            with self.subTest(slot=slot, roles=roles):
                self.assertEqual(compatible(slot, "rare", roles, lines), expected)

    def test_input_order_and_receipt(self):
        v = lexicon()
        q = req(
            "+129(120-139)最大生命",
            "增加16(15-16)%攻擊速度",
            "攻擊附加1至47火焰傷害",
            base="Test Glove",
        )
        table = make(family())
        for lines in (q["lines"][::-1], q["lines"][1:] + q["lines"][:1]):
            self.assertEqual(
                select(v, q, table), select(v, dict(q, lines=lines), table)
            )
            self.assertEqual(
                table.receipt(v.read(q)), table.receipt(v.read(dict(q, lines=lines)))
            )
        self.assertEqual(
            set(row["kind"] for row in weight_table().receipt(v.read(q))),
            {"life", "attack_speed", "flat"},
        )
        self.assertEqual(len(select(v, q, table)[0]["filters"]), 3)


if __name__ == "__main__":
    unittest.main()
