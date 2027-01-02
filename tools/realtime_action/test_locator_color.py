import unittest

from PIL import Image

from .locator import verify_center_color


class CenterColorTest(unittest.TestCase):
    def test_explicit_center_preserves_evidence(self):
        image = Image.new("RGB", (24, 8), "gold")
        boxes = []
        for i, color in enumerate(("red", "blue", "lime")):
            x = i * 8
            image.paste(color, (x + 2, 2, x + 6, 6))
            boxes.append(dict(bounds=[x, 0, x + 8, 8], score=.9 - i / 10))
        raw = dict(boxes=boxes, viewports=[[0, 0, 24, 8]])
        result = verify_center_color(image, "jewel with blue center", raw)
        self.assertEqual(result["boxes"], [boxes[1]])
        self.assertEqual(result["colorRejected"], [boxes[0], boxes[2]])
        self.assertEqual(result["centerColor"], "blue")
        self.assertEqual(result["viewports"], raw["viewports"])
        self.assertEqual(len(raw["boxes"]), 3)
        for text in ("blue jewel", "box with blue border", "icon with blue center dot",
                     "empty grid slot", "tile with grey center"):
            self.assertIs(verify_center_color(image, text, raw), raw)

    def test_hue_wrap_and_no_match(self):
        raw = dict(boxes=[dict(bounds=[0, 0, 8, 8], score=.99)])
        for color in ("#ff0010", "yellow", "lime", "cyan", "blue", "magenta"):
            image = Image.new("RGB", (8, 8), color)
            name = "red" if color.startswith("#") else color
            result = verify_center_color(image, f"tile WITH a {name} centre.", raw)
            self.assertEqual(result["boxes"], raw["boxes"])
        for color in ("white", "black", "#100000", "blue"):
            image = Image.new("RGB", (8, 8), color)
            result = verify_center_color(image, "tile with red center", raw)
            self.assertEqual(result["boxes"], [])
            self.assertEqual(result["colorRejected"], raw["boxes"])

    def test_invalid_box_is_not_a_color_miss(self):
        with self.assertRaisesRegex(ValueError, "SAM3_INVALID_DETECTIONS"):
            verify_center_color(Image.new("RGB", (8, 8)), "tile with red center",
                                dict(boxes=[dict(bounds=[4, 0, 4, 8], score=.9)]))
