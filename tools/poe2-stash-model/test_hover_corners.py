import importlib.util
import unittest

from PIL import Image, ImageDraw


@unittest.skipUnless(importlib.util.find_spec("numpy"), "requires numpy")
class CornerTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import hover_corners
        cls.module = hover_corners

    def test_quad_hover_lands_inside_lower_left(self):
        point = self.module.quad_hover_point
        self.assertEqual(point(1, 24), (27, 1003))
        for col in range(1, 25):
            for row in range(1, 25):
                x, y = point(col, row)
                self.assertEqual(divmod(x - 22, 35), (col - 1, 5))
                self.assertEqual(divmod(y - 168, 35), (row - 1, 30))
        for target in [(0, 1), (1, 25)]:
            with self.assertRaises(ValueError):
                point(*target)

    def test_both_layouts_all_extents_and_page_edges(self):
        for size in (12, 24):
            p = 840 // size
            for w in (1, 2):
                for h in range(1, 5):
                    for x, y in [(0, 0), (3, 5), (size-w, size-h)]:
                        image = Image.new("RGB", (840, 840))
                        draw = ImageDraw.Draw(image)
                        draw.rectangle((x*p+2, y*p+2, (x+w)*p-3, (y+h)*p-3), (0, 60, 0))
                        pair = self.module.corners(self.module.patches(image, size, "inset"))
                        for i in range(x, x+w):
                            for j in range(y, y+h):
                                self.assertEqual(self.module.probe(pair, i, j), (x, y, w, h))
                        self.assertIsNone(self.module.probe(pair, x+w, y))

    def test_missing_or_ambiguous_opposite_corner(self):
        for ends in [set(), {(1, 1), (2, 3)}, {(3, 1)}, {(2, 5)}]:
            self.assertIsNone(self.module.probe(({(0, 0)}, ends), 0, 0))

    def test_obscured_corner_abstains(self):
        image = Image.new("RGB", (840, 840))
        draw = ImageDraw.Draw(image)
        draw.rectangle((2, 2, 67, 67), (0, 60, 0))
        draw.rectangle((35, 35, 69, 69), (0, 0, 0))
        pair = self.module.corners(self.module.patches(image, 12, "inset"))
        self.assertIsNone(self.module.probe(pair, 0, 0))
