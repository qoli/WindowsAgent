import json
import importlib.util
import tempfile
import time
import unittest
from pathlib import Path
from concurrent.futures import Future
from types import SimpleNamespace
from unittest.mock import Mock, patch

from history import Journals, recent, recent_quotes, stamp
import market_bridge as bridge
import tooltip_reader as ocr


class Observation(unittest.TestCase):
    @staticmethod
    def ocr_line(text, x, y, right, bottom):
        return SimpleNamespace(
            text=text,
            center=((x + right) // 2, (y + bottom) // 2),
            box=SimpleNamespace(bounds=lambda: (x, y, right, bottom)),
            recognition=0.98,
            detection=0.96,
        )

    def setUp(self):
        at = int(time.time() * 1000)
        self.request = dict(
            id="1" * 32,
            at=at // 1000,
            atMs=at,
            pid=53,
            mode="tooltip",
            league="Test",
            trigger="F8-double",
        )

    def test_vendor_footer_requires_an_exact_confident_action(self):
        def footer(text):
            return self.ocr_line(text, 347, 955, 447, 986)

        for label in ("購買物品", "購買", "購買 物品"):
            self.assertEqual(
                ocr.select_action([footer(label)], 369, 493), ("vendor", 970)
            )
        for label in ("購買或販賣", "購買物品需", "不可購買物品", "物品"):
            self.assertIsNone(ocr.select_action([footer(label)], 369, 493))
        weak = footer("購買物品")
        weak.recognition = 0.86
        self.assertIsNone(ocr.select_action([weak], 369, 493))
        self.assertIsNone(ocr.select_action([footer("購買物品")], 850, 493))
        with self.assertRaisesRegex(ocr.Reject, "UNSURE"):
            ocr.select_action([footer("購買物品"), footer("裝備")], 369, 493)

    @unittest.skipUnless(
        importlib.util.find_spec("numpy"), "requires the OCR environment"
    )
    def test_vendor_unique_requires_both_title_confirmations(self):
        import numpy as np

        frame = np.zeros((1024, 768, 3), dtype=np.uint8)
        lines = [
            self.ocr_line("裂紋怪客", 308, 499, 428, 534),
            self.ocr_line("紅玉戒指", 308, 528, 428, 563),
            self.ocr_line("購買物品", 347, 955, 447, 986),
        ]
        reader = ocr.Reader()
        reader.reader = Mock()
        reader.reader.recognize.side_effect = [("裂紋怪客", 0.97), ("紅玉戒指", 0.99)]
        item = reader.panel(frame, lines, 369, 493, "unique")
        self.assertEqual(
            item,
            dict(
                name="裂紋怪客",
                base="紅玉戒指",
                rarity="unique",
                action="vendor",
                corrupted=False,
                stats=[],
            ),
        )
        self.assertEqual(reader.reader.recognize.call_count, 2)
        reader.reader.recognize.side_effect = [("裂紋怪客", 0.97), ("藍玉戒指", 0.99)]
        with self.assertRaisesRegex(ocr.Reject, "UNSURE"):
            reader.panel(frame, lines, 369, 493, "unique")

    def test_visible_pricing_stats_are_bounded(self):
        for text in [
            "+3 全部閃電法術技能等級",
            "全部近戰技能的等級 +4",
            "攻擊附加 12 至 28 冰冷傷害",
            "+25% 混沌抗性",
            "+43 精魂",
            "+321 最大魔力",
        ]:
            self.assertIsNotNone(ocr.STAT.fullmatch(ocr.norm(text)), text)
        for text in [
            "商人+3全部法術技能等級",
            "+999全部法術技能等級",
            "附加12至冰冷傷害",
            "備註: +20精魂",
        ]:
            self.assertIsNone(ocr.STAT.fullmatch(ocr.norm(text)), text)

    def test_trigger_flags_are_independent(self):
        manual = dict(league="Test", directOCR=True)
        on_timeout = dict(league="Test", tooltipOnTimeout=True)
        self.assertTrue(bridge.is_frame(self.request, manual))
        self.assertTrue(
            bridge.is_frame(dict(self.request, trigger="timeout"), on_timeout)
        )
        for change in (
            {"trigger": "timeout"},
            {"trigger": "unknown"},
            {"trigger": "F7"},
            {"pid": 0},
            {"pid": True},
            {"atMs": 1000},
            {"id": "../x"},
            {"url": "invalid"},
            {"league": "different"},
        ):
            with self.subTest(change=change), self.assertRaises(ValueError):
                bridge.is_frame({**self.request, **change}, manual)
        with self.assertRaises(ValueError):
            bridge.is_frame(self.request, on_timeout)

    def test_wgc_fractional_time_pid_and_staleness(self):
        exe = "PathOfExileSteam.exe"
        meta = dict(
            foreground=dict(executable_name=exe, process_id=53),
            rule=dict(id=exe, status="matched", schemaVersion=7, generation="ok"),
            created_at="2026-12-27T12:35:58.204473000Z",
            width=2560,
            height=1440,
        )
        self.request["atMs"] = int(stamp(meta["created_at"]).timestamp() * 1000) - 480
        for fraction in ["204", "204473", "2044731", "204473123"]:
            ocr.check_frame(
                dict(meta, created_at="2026-12-27T12:35:58." + fraction + "Z"),
                self.request,
            )
        with self.assertRaisesRegex(ocr.Reject, "PROFILE"):
            ocr.check_frame(dict(meta, width=1920), self.request)
        with self.assertRaisesRegex(ocr.Reject, "FOCUS"):
            ocr.check_frame(meta, dict(self.request, pid=59))
        with self.assertRaisesRegex(ocr.Reject, "FOCUS"):
            ocr.check_frame(dict(meta, rule={}), self.request)
        with self.assertRaisesRegex(ocr.Reject, "STALE"):
            ocr.check_frame(meta, dict(self.request, atMs=self.request["atMs"] - 2000))

    def test_unverified_recipe_is_not_quoted(self):
        def line(text, x, y):
            return SimpleNamespace(text=text, center=(x, y))

        heading = line("符形組合", 384, 329)
        reward = line("1x氣旋合金", 632, 757)
        other = line("2×煥彩合金", 631, 649)
        r = ocr.Reader()
        r.View = Mock()
        r.reader = Mock()
        r.reader.read.return_value = [heading, reward, other]
        r.confirm = lambda frame, lbl, score: lbl.text
        with patch.object(ocr, "recipe_marker", return_value=723):
            self.assertEqual(r.recipe(None, None, "氣旋合金"), 1)
            with self.assertRaises(ocr.Reject):
                r.recipe(None, None, "煥彩合金")
            r.reader.read.return_value.append(reward)
            with self.assertRaises(ocr.Reject):
                r.recipe(None, None, "氣旋合金")
        with patch.object(ocr, "recipe_marker", return_value=615):
            self.assertEqual(r.recipe(None, None, "煥彩合金"), 2)

    @unittest.skipUnless(
        importlib.util.find_spec("numpy"), "requires the OCR environment"
    )
    def test_gem_recipe_cross_checks_both_panels(self):
        import numpy as np

        r = ocr.Reader()
        r.View = Mock()
        r.reader = Mock()
        r.confirm = lambda frame, line, score, **opts: ocr.norm(line.text)
        frame = np.zeros((850, 1100, 3), dtype=np.uint8)
        frame[486:514, 867:1005] = (96, 208, 184)
        heading = self.ocr_line("符形組合", 329, 312, 439, 345)
        selected = self.ocr_line("技能：維里西姆強化", 461, 715, 713, 744)
        other = self.ocr_line("技能：維里西姆顯化", 461, 607, 713, 636)
        title = self.ocr_line("維里西姆強化", 867, 486, 1005, 514)
        level = self.ocr_line("等級: 18", 796, 599, 893, 632)
        req = self.ocr_line("需求: 等級 78", 796, 764, 943, 797)

        def read(lines):
            r.reader.read.side_effect = [[heading], [other, selected], lines]
            with patch.object(ocr, "recipe_marker", return_value=696):
                return r.recipe_gem(None, frame)

        gem = read([title, level, req])
        self.assertEqual(gem["stats"], ["技能等級:18"])
        self.assertEqual(gem["name"], "維里西姆強化")
        self.assertEqual(gem["action"], "recipe")
        for lines in ([title, req], [title, level, level]):
            with self.assertRaisesRegex(ocr.Reject, "GEM_LEVEL"):
                read(lines)
        for lines in ([level], [title, title, level]):
            with self.assertRaisesRegex(ocr.Reject, "RECIPE_TITLE"):
                read(lines)
        selected.text = "技能等級 20：維里西姆強化"
        with self.assertRaisesRegex(ocr.Reject, "GEM_LEVEL"):
            read([title, level])
        level.text = "等級：20（最大）"
        self.assertEqual(read([title, level])["stats"], ["技能等級:20"])
        selected.text = "輔助：符煉刀刃"
        with self.assertRaisesRegex(ocr.Reject, "RECIPE_TITLE"):
            read([title])
        title.text = "符煉刀刃"
        self.assertEqual(read([title])["stats"], ["輔助"])
        frame.fill(0)
        with self.assertRaisesRegex(ocr.Reject, "RECIPE_TITLE"):
            read([title])

    @unittest.skipUnless(
        importlib.util.find_spec("numpy"), "requires the OCR environment"
    )
    def test_top_aligned_gem_needs_two_agreeing_max_level_crops(self):
        import numpy as np

        r = ocr.Reader()
        r.View = lambda *bounds: bounds
        r.reader = Mock()
        frame = np.zeros((1440, 2560, 3), dtype=np.uint8)
        frame[9:40, 865:918] = (96, 208, 184)
        title = self.ocr_line("天墜", 865, 9, 918, 40)
        level = self.ocr_line("等級:20(最高等級)", 797, 126, 1024, 155)
        level.recognition = 0.868
        req = self.ocr_line("需求: 等級 90", 797, 290, 948, 319)
        row = "技能等級20:天墜"

        def read(last, score=0.96, selected=row):
            r.recipe_row = Mock(return_value=selected)
            r.reader.read.return_value = [title, level, req]
            r.reader.recognize.side_effect = [
                (title.text, 0.99),
                (level.text, 0.96),
                (last, score),
            ]
            return r.recipe_gem(None, frame)

        self.assertEqual(read(level.text)["stats"], ["技能等級:20"])
        self.assertEqual(r.reader.read.call_args.args[1][1], 0)
        for last, score, selected in [
            ("等級:19", 0.99, row),
            (level.text, 0.89, row),
            (level.text, 0.99, "技能:天墜"),
            (level.text, 0.99, "技能等級19:天墜"),
        ]:
            with self.assertRaisesRegex(ocr.Reject, "GEM_LEVEL"):
                read(last, score, selected)
        level.recognition = 0.99
        level.text = "等級:19(最高等級)"
        with self.assertRaisesRegex(ocr.Reject, "GEM_LEVEL"):
            read(level.text, selected="技能等級19:天墜")

    def test_split_flux_requires_agreement(self):
        r = ocr.Reader()
        r.View = Mock()
        r.reader = Mock()
        r.confirm = lambda frame, line, score: ocr.norm(line.text)
        frame = Mock()
        frame.__getitem__ = Mock(return_value=None)
        left = self.ocr_line("奇術熔劑", 939, 338, 1074, 372)
        right = self.ocr_line("(等級19)", 1064, 338, 1182, 372)
        title = "奇術熔劑(等級19)"
        r.reader.recognize.return_value = ("奇術熔劑（等級 19）", 0.98)
        self.assertEqual(r.recipe_title(frame, [right, left], 1069, 329), title)
        r.reader.recognize.side_effect = [(title, 0.98), ("奇術熔劑(等級18)", 0.97)]
        self.assertEqual(r.recipe_title(frame, [left, right], 1069, 329), "")
        r.reader.read.return_value = [
            self.ocr_line("符形組合", 329, 312, 439, 345),
            self.ocr_line("1x 奇術熔劑（等級 19）", 421, 418, 693, 446),
        ]
        with patch.object(ocr, "recipe_marker", return_value=398):
            self.assertEqual(r.recipe(None, frame, title), 1)
            with self.assertRaisesRegex(ocr.Reject, "RECIPE_TITLE"):
                r.recipe(None, frame, "奇術熔劑(等級20)")

    def test_ground_and_stash_numerators(self):
        r = ocr.Reader()
        r.confirm = lambda frame, line, score, **kw: line.text
        for txt, expected in (
            ("堆疊數量:1/20", 1),
            ("堆疊數量:31/20", 31),
            ("堆疊數量:1", None),
            ("堆疊數量:0/20", None),
            ("堆疊數量:1/0", None),
        ):
            a = SimpleNamespace(center=(500, 178), text=txt)
            self.assertEqual(r.quantity(None, [a], 500, 100), expected)

    def test_busy_market_does_not_replace_a_new_check(self):
        a, b = Future(), Future()
        executor = Mock()
        executor.submit.side_effect = [a, b]
        channel = Mock()
        worker = bridge.MarketWorker(executor)
        old, new = {"id": "A", "at": 50}, {"id": "B", "at": 51}
        self.assertTrue(worker.submit(old, {}, channel, 50))
        self.assertFalse(worker.submit(new, {}, channel, 51))
        a.set_result({"total": 1, "offers": [{"currency": "exalted", "amount": 1}]})
        worker.poll(new, channel, 52)
        channel.reply.assert_not_called()
        self.assertFalse(worker.submit(new, {}, channel, 52.5))
        self.assertTrue(worker.submit(new, {}, channel, 53))
        b.set_result({"error": "LIMIT", "wait": 8})
        worker.poll(new, channel, 54)
        channel.reply.assert_called_once_with(new, {"error": "LIMIT", "wait": 8})
        self.assertTrue(worker.submit({"id": "C", "at": 56}, {}, channel, 56))
        self.assertEqual(channel.reply.call_args.args[1], {"error": "LIMIT", "wait": 6})
        self.assertEqual(executor.submit.call_count, 2)


class History(unittest.TestCase):
    def test_private_raw_copy_and_quote_check_ids(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            j = Journals(root, "Test")
            at = "2026-12-27T12:35:58.204473123Z"
            raw = "物品種類: 盾牌\r\n稀有度: 稀有\r\n測試\r\n塔盾\r\n--------\r\n護甲值: 222\r\n"
            copied = {
                "source": "clipboard",
                "id": "1" * 32,
                "copiedAt": at,
                "league": "Test",
                "raw": raw,
            }
            j.append(copied, copied["id"])
            with self.assertRaises(ValueError):
                j.append(dict(copied, raw="an unrelated clipboard"), copied["id"])
            for idx, source in enumerate(("clipboard", "ocr"), 2):
                row = dict(
                    id=str(idx) * 32,
                    source=source,
                    checkId="1" * 32 if idx == 2 else "4" * 32,
                    at=at,
                    league="Test",
                    event="display",
                    details={"price": "1 D", "notice": False},
                )
                j.append(row, row["id"])
                j.append(row, row["id"])
            j = Journals(root, "Test")
            j.append(copied, copied["id"])
            self.assertEqual(len(recent(root, 5, True)), 1)
            record = recent(root, 5)[0]
            self.assertEqual(record["raw"], raw)
            self.assertEqual(len(record["events"]), 1)
            self.assertEqual(
                [r["source"] for r in recent_quotes(root, 5)], ["ocr", "clipboard"]
            )
            for name in ("items.jsonl", "quotes.jsonl"):
                self.assertEqual((root / name).stat().st_mode & 0o777, 0o600)
            with (root / "items.jsonl").open("ab") as f:
                f.write(b'{"partial":')
            Journals(root, "Test")
            self.assertEqual(json.loads((root / "items.jsonl").read_text())["raw"], raw)


if __name__ == "__main__":
    unittest.main()
