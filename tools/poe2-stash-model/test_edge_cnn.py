import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

from PIL import Image, ImageDraw

import replay


@unittest.skipUnless(importlib.util.find_spec("torch") and importlib.util.find_spec("numpy"),
                     "optional CNN dependencies")
class EdgeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import edge_cnn
        import stash_data
        cls.cnn = edge_cnn
        cls.data = stash_data

    def test_pack_and_reject_mismatch(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            frame = Image.new("RGB", (2560, 1440))
            ImageDraw.Draw(frame).rectangle((22, 168, 161, 237), fill="blue")
            frame.save(root / "screen.png")
            rect = dict(row=1, column=1, width=2, height=1)
            tab = dict(index=1, layout="NORMAL", result="COMPLETE", unresolved=[], items=[rect],
                       landingPlan=dict(model="test", points=[rect]))
            pair = dict(image=root / "screen.png", snapshot=root / "snapshot.json", tab=1)
            pair["snapshot"].write_text(json.dumps(dict(tabs=[tab])))
            self.data.build([pair], root / "dataset")
            pages = self.cnn.load(root / "dataset")
            self.assertEqual(pages[0]["edges"], [(0, 1)])
            self.assertEqual(pages[0]["y"].tolist(), [1])
            with self.assertRaisesRegex(ValueError, "independent"):
                self.cnn.evaluate(pages, 42, 1)
            with self.assertRaisesRegex(ValueError, "Duplicate"):
                self.data.build([pair, pair], root / "duplicate")
            rect["width"] = 1
            pair["snapshot"].write_text(json.dumps(dict(tabs=[tab])))
            with self.assertRaisesRegex(ValueError, "occupancy"):
                self.data.build([pair], root / "wrong")

    def test_weak_bridge_does_not_merge_two_items(self):
        active = {0, 1, 2, 3}
        logits = {(0, 1): 200, (1, 2): 10, (2, 3): 200}
        self.assertEqual(self.cnn.components(active, logits, 12), set())
        options = self.cnn.choices(active, logits, 12)
        self.assertEqual(replay.solve(options, 64), {(0, 2, 1), (2, 2, 1)})

    def test_no_row_wrap_or_hole(self):
        options = self.cnn.choices({11, 12, 36}, {}, 12)
        self.assertEqual(replay.solve(options, 64), {(11, 1, 1), (12, 1, 1), (36, 1, 1)})

    def test_vertical_split_and_tie(self):
        options = self.cnn.choices({0, 12, 24}, {(0, 12): -50, (12, 24): 0}, 12)
        self.assertEqual(replay.solve(options, 64), {(0, 1, 1)})
