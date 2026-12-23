import math
import tempfile
import unittest
from pathlib import Path

from PIL import Image

import prepare


class ModelTests(unittest.TestCase):
    def test_data_grid_dimensions_match_reviewed_table(self):
        actions = prepare.MODEL.parent.parent
        fixed = prepare.literal(actions / "stash-scan/main.star", "FIXED_EXTENTS")
        self.assertEqual(prepare.literal(actions / "item-dimensions/main.star", "FIXED_EXTENTS"), fixed)

    def test_size_penalty_uses_the_number_of_measured_bits(self):
        counts = {30 * w * h for w in (1, 2) for h in range(1, 5) if w == 2 or h > 2}
        counts.update((50, 100, 96, 192))
        self.assertEqual(prepare.literal(prepare.MODEL, "PENALTY"),
                         {n: round(200 * math.sqrt(30 / n)) for n in counts})

    def test_label_requires_matching_class_width_and_unambiguous_base(self):
        url = "https://cdn.poe2db.tw/image/Art/2DItems/Test/Icon.webp"
        html = f'<div><img class="w2" src="{url}"><div><a class="whiteitem BodyArmour">Base</a></div></div>'

        def entries(source, *labels):
            return list(prepare.index_page(source.encode(), "Body_Armours", {"Base": set(labels)}))

        base = ("Body Armour", 2, 3)
        self.assertEqual(entries(html, base), [(url, ("胸甲", 2, 3))])
        self.assertFalse(entries(html, base, ("Body Armour", 2, 4)))
        self.assertFalse(entries(html, ("Gloves", 2, 3)))
        for alternate in ("SoulCore", "BodyArmour2"):
            self.assertFalse(entries(html.replace("BodyArmour", alternate), base))
        self.assertFalse(entries(html.replace("w2", "w1"), base))
        self.assertFalse(entries(html.replace("cdn.poe2db.tw", "example.org"), base))

    def test_projection_masks_and_colour(self):
        def solid(rgb, alpha=255):
            return prepare.prototype(Image.new("RGBA", (108, 108), (*rgb, alpha)), 1, 1)

        self.assertEqual(solid((255, 0, 0), 0), 0)
        self.assertEqual(solid((255, 255, 255)), (1 << 50) - 1)
        self.assertEqual(solid((255, 0, 0)) >> 30, 0x55555)
        self.assertEqual(solid((0, 0, 255)) >> 30, 0xAAAAA)
        large = Image.new("RGBA", (212, 420), (255, 255, 255, 255))
        self.assertEqual(prepare.prototype(large, 2, 4), (1 << 240) - 1)

    def test_column_bit_order_and_alpha(self):
        icon = Image.new("RGBA", (108, 212), (255, 255, 255, 0))
        self.assertEqual(prepare.column_prototype(icon, 2), 0)
        icon.paste((25, 25, 25, 255), (0, 0, 108, 106))
        icon.paste((255, 255, 255, 255), (0, 106, 108, 212))
        self.assertEqual(prepare.column_prototype(icon, 2), (1 << 96) - 1 | ((1 << 48) - 1) << 144)
        self.assertEqual(prepare.column_prototype(icon.crop((0, 106, 108, 212)), 1), (1 << 96) - 1)

    def test_prototype_order_duplicate_exclusion_and_pinned_data(self):
        groups = {(2, 1, "腰帶"): {0x100, 0x101}, (2, 2, "手套"): {0x100}}
        self.assertEqual(prepare.render(groups), prepare.render(dict(reversed(list(groups.items())))))
        self.assertEqual(prepare.leave_one_out(groups), {"tested": 3, "answered": 2, "correct": 2})
        with tempfile.TemporaryDirectory() as root:
            cache = Path(root)
            (cache / "base_items.min.json").write_bytes(b"{}")
            with self.assertRaisesRegex(ValueError, "revision"):
                prepare.catalogue(cache, False)

    def test_checked_in_profiles_cover_all_sizes_and_expected_classes(self):
        refs = prepare.literal(prepare.MODEL, "PROTOTYPES")
        self.assertEqual(set(refs), {(w, h) for w in (1, 2) for h in range(1, 5)})
        self.assertEqual({key for groups in refs.values() for key, _ in groups},
                         {label for _, label in prepare.CLASSES.values()})
        self.assertEqual(sum(len(values) for groups in refs.values() for _, values in groups), 865)
        columns = prepare.literal(prepare.MODEL, "COLUMN_PROTOTYPES")
        self.assertEqual(set(columns), {(1, 1), (1, 2)})
        self.assertEqual(sum(len(values) for groups in columns.values() for _, values in groups), 294)
        for size, groups in columns.items():
            self.assertEqual([label for label, _ in groups], [label for label, _ in refs[size]])
            profiles = [v for _, values in groups for v in values]
            self.assertEqual(len(profiles), len(set(profiles)))
            self.assertTrue(all(0 <= v < 1 << (96 * size[1]) for v in profiles))
        for (w, h), groups in refs.items():
            bits = w * h * (50 if w == 1 and h <= 2 else 30)
            profiles = [v for _, values in groups for v in values]
            self.assertEqual(len(profiles), len(set(profiles)))
            self.assertTrue(all(0 <= v < 1 << bits for v in profiles))


if __name__ == "__main__":
    unittest.main()
