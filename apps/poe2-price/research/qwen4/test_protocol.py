"""Synthetic, offline contract checks for the prompt experiment."""

import json
import unittest

from protocol import (
    prepare,
    proposals,
    relaxation_chain,
    review,
    reviewed_rows,
    selected_rows,
)


class ProtocolTest(unittest.TestCase):
    def setUp(self):
        self.item = dict(
            slot="長杖",
            rarity="rare",
            base="測試基底",
            affixes=[
                ("前綴", "+2 全部法術技能等級"),
                ("後綴", "增加 16(15-19)% 施法速度"),
                ("後綴", "增加 35(30-39)% 魔力回復率"),
                ("後綴", "增加 8% 照亮範圍"),
            ],
        )

    def test_permutation(self):
        a, m = prepare(**self.item)
        self.item["affixes"].reverse()
        b, n = prepare(**self.item)
        self.assertEqual(a, b)
        self.assertEqual(m, tuple(5 - j for j in n))
        self.assertEqual(selected_rows('{"c":0,"a":2,"b":1}', m), (m[1], m[0]))
        self.assertEqual(selected_rows('{"a":0,"b":0,"c":0}', m), ())
        self.assertEqual(proposals(m, ()), ())

    def test_skip_rank_does_not_skip_review(self):
        self.item.update(
            rarity="unique",
            unique_name="測試傳奇",
            affixes=[
                ("傳奇詞綴", "減少 14(20-10)% 充能使用"),
                ("傳奇詞綴", "增加 8% 照亮範圍"),
                ("傳奇詞綴", "增加 24(20-30)% 火焰傷害"),
                ("傳奇詞綴", "增加 14(10-20)% 傷害 — 無法變動的值"),
            ],
        )
        messages, rows = prepare(**self.item)
        self.assertFalse(messages)
        self.assertEqual(set(rows), {1, 3})
        self.item.pop("unique_name")
        _, _, mapping = review(**self.item, focus=rows, options=proposals(rows, rows))
        self.assertEqual(reviewed_rows('{"A":0}', mapping), ())

    def test_refuse_bad_selector(self):
        _, m = prepare(**self.item)
        for bad in (
            '{"a":1,"b":1,"c":0}',
            '{"a":0,"b":2,"c":0}',
            '{"a":5,"b":0,"c":0}',
            '{"a":true,"b":0,"c":0}',
            '{"a":1,"a":3,"b":0,"c":0}',
            '{"a":1,"b":0,"c":0,"price":5}',
            '{"a":1,"b":2}',
            "[]",
        ):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                selected_rows(bad, m)

    def test_local_review_mapping(self):
        _, m = prepare(**self.item)
        opt = proposals(m, (1, 2, 3))
        self.assertEqual(len(opt), 5)
        msgs, schema, mapping = review(**self.item, focus=(1, 2, 3), options=opt)
        self.assertNotIn("(15-19)", msgs[1]["content"])
        self.assertEqual(schema["required"], list(mapping))
        decision = {k: int(i in [(1, 2), (1, 2, 3)]) for k, i in mapping.items()}
        self.assertEqual(
            set(reviewed_rows(json.dumps(decision), mapping)), {(1, 2), (1, 2, 3)}
        )
        for bad in (
            dict(decision, A=True),
            dict(decision, A=2),
            {},
            dict(decision, F=1),
        ):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                reviewed_rows(json.dumps(bad), mapping)
        with self.assertRaises(ValueError):
            review(**self.item, focus=(1, 2), options=[(1, 2), (2, 1)])

    def test_only_approved_nested_rounds(self):
        steps = [
            {1: 2, 2: 16, 4: 8},  # not approved
            {1: 2, 2: 16, 3: 35},
            {1: 2, 2: 16, 3: 35},  # duplicate
            {1: 2, 2: 15, 3: 34},
            {1: 2, 2: 16},  # tightens cast speed, separate comparison
            {1: 2, 2: 15},
            {1: 1, 2: 15},  # breaks level floor
            {2: 15},  # drops level
        ]
        args = dict(anchors={1: 2, 2: 15}, steps=steps)
        self.assertEqual(relaxation_chain([], **args), [])
        self.assertEqual(
            relaxation_chain([(1, 2, 3), (1, 2), (2,)], **args),
            [steps[i] for i in (1, 3, 5)],
        )
        with self.assertRaises(ValueError):
            relaxation_chain([(1,)], anchors={}, steps=steps)
        with self.assertRaises(ValueError):
            relaxation_chain([(1,)], anchors={1: 1}, steps=[{1: -3}])


if __name__ == "__main__":
    unittest.main()
