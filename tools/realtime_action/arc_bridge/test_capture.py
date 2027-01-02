"""Arc transport regression tests. No connections or live input."""

import base64
import io
import unittest
from unittest.mock import patch

from PIL import Image
from arc import Page


class FakePage(Page):
    def __init__(self, source, dpr=2, css=(3, 3)):
        self.ratio = dpr
        self.w, self.h = css
        self.calls = []
        self.guards = 0
        self.move_during_capture = False
        stream = io.BytesIO()
        source.save(stream, format="PNG")
        self.reply = base64.b64encode(stream.getvalue()).decode("ascii")

    def call(self, method, *, wait=None, **params):
        self.calls.append((method, params))
        return {"data": self.reply}

    def guard(self, *, wait=None):
        self.guards += 1
        if self.move_during_capture and self.guards > 1:
            raise RuntimeError("Arc document or geometry changed")


class VisibleSurface(unittest.TestCase):
    def test_no_clip_or_emulation_even_for_retina(self):
        page = FakePage(Image.new("RGB", (6, 6)))
        page.frame()
        self.assertEqual(
            page.calls,
            [
                (
                    "Page.captureScreenshot",
                    dict(
                        fromSurface=True,
                        captureBeyondViewport=False,
                        format="png",
                        optimizeForSpeed=True,
                    ),
                )
            ],
        )
        self.assertEqual(page.guards, 2)

    def test_orientation_colors_and_odd_css_size(self):
        src = Image.new("RGB", (3, 3))
        src.putdata([(i, 20 + i, 200 - i) for i in range(9)])
        for dpr in (1, 2, 3):
            with self.subTest(dpr=dpr):
                page = FakePage(
                    src.resize((3 * dpr, 3 * dpr), Image.Resampling.NEAREST), dpr
                )
                _, png, body = page.frame()
                with Image.open(io.BytesIO(png)) as out:
                    self.assertEqual(out.size, src.size)
                    self.assertEqual(out.tobytes(), src.tobytes())
                self.assertEqual(len(body), 3 * 3 * 4)
                self.assertEqual(body[:3], bytes([194, 26, 6]))
                self.assertEqual(body[-4:-1], bytes([198, 22, 2]))
                self.assertEqual(body, src.tobytes("raw", "BGRX", 0, -1))

    def test_fresh_frames_without_output_encoding(self):
        page = FakePage(Image.new("RGBA", (6, 6), (22, 55, 66, 255)))
        with patch.object(
            Image.Image, "save", side_effect=AssertionError("PNG encoded in feed")
        ):
            for _ in range(4):
                _, png, body = page.frame(encode_png=False)
                self.assertIsNone(png)
                self.assertEqual(body[:3], bytes([66, 55, 22]))
        self.assertEqual(len(page.calls), 4)

    def test_rejects_invalid_png_and_wrong_dimensions(self):
        page = FakePage(Image.new("RGB", (6, 5)))
        with self.assertRaisesRegex(RuntimeError, "unexpected surface"):
            page.frame()
        page.reply = ""
        with self.assertRaisesRegex(RuntimeError, "empty or invalid"):
            page.frame()

    def test_fractional_dpr(self):
        page = FakePage(Image.new("RGB", (5, 5)), 1.5)
        _, png, body = page.frame()
        self.assertEqual(len(body), 36)
        with Image.open(io.BytesIO(png)) as out:
            self.assertEqual(out.size, (3, 3))

    def test_change_during_capture_stops_before_decode(self):
        page = FakePage(Image.new("RGB", (6, 6)))
        page.move_during_capture = True
        page.reply = ""
        with self.assertRaisesRegex(RuntimeError, "geometry changed"):
            page.frame()


if __name__ == "__main__":
    unittest.main()
