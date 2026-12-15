"""Full-screen PP-OCR search regions and native target evidence."""

from dataclasses import dataclass
from PIL import Image, ImageChops, ImageDraw, ImageFont, ImageStat
from .runtime import Stop

CELLS = 12


def check_poi(poi):
    if (
        not isinstance(poi, (tuple, list))
        or len(poi) != 2
        or not all(type(i) is int and 1 <= i <= CELLS for i in poi)
    ):
        raise Stop("INVALID_POI")
    return tuple(poi)


@dataclass(frozen=True)
class View:
    # Full-screen pixel coordinates. Left/top inclusive, right/bottom exclusive.
    left: int
    top: int
    right: int
    bottom: int

    @classmethod
    def full(cls, size):
        w, h = size
        if min(w, h) < CELLS:
            raise Stop("DISPLAY_TOO_SMALL")
        return cls(0, 0, w, h)

    @classmethod
    def ocr_region(cls, size, poi):
        """Search one cell and its immediate neighbors, clipped to the screen."""
        col, row = check_poi(poi)
        screen = cls.full(size)
        return cls(
            max(0, col - 2) * screen.width // CELLS,
            max(0, row - 2) * screen.height // CELLS,
            min(CELLS, col + 1) * screen.width // CELLS,
            min(CELLS, row + 1) * screen.height // CELLS,
        )

    @property
    def width(self):
        return self.right - self.left

    @property
    def height(self):
        return self.bottom - self.top

    def project(self, point, size):
        x, y = point
        if not (self.left <= x < self.right and self.top <= y < self.bottom):
            raise Stop("OUTSIDE_VIEW")
        return (
            round((x - self.left) * (size[0] - 1) / max(1, self.width - 1)),
            round((y - self.top) * (size[1] - 1) / max(1, self.height - 1)),
        )

    def bounds(self):
        return (self.left, self.top, self.right, self.bottom)

    def render(self, image, width=1536):
        crop = image.crop(self.bounds())
        factor = min(width / self.width, 1152 / self.height)
        return crop.resize(
            (max(1, round(self.width * factor)), max(1, round(self.height * factor))),
            Image.Resampling.LANCZOS,
        )


def grid(image):
    """Label by absolute screen cells. Do not add pixels."""
    canvas = image.copy()
    d = ImageDraw.Draw(canvas, "RGBA")
    w, h = canvas.size
    font = ImageFont.load_default(size=18)
    for length, horizontal in ((w, True), (h, False)):
        for i in range(1, CELLS + 1):
            x0 = (i - 1) * length // CELLS
            x1 = i * length // CELLS
            if i > 1:
                line = (x0, 0, x0, h) if horizontal else (0, x0, w, x0)
                d.line(line, (65, 230, 255, 125), width=2)
            center = (x0 + x1) // 2
            positions = (
                ((center, 14), (center, h - 14))
                if horizontal
                else ((16, center), (w - 16, center))
            )
            for pos in positions:
                d.text(
                    pos,
                    str(i),
                    fill="cyan",
                    font=font,
                    anchor="mm",
                    stroke_width=2,
                    stroke_fill="black",
                )
    # Keep a local cell address near every target, independent of image size.
    cell_font = ImageFont.load_default(size=14)
    if w // CELLS >= 52 and h // CELLS >= 34:
        for row in range(1, CELLS + 1):
            for col in range(1, CELLS + 1):
                x = (col - 1) * w // CELLS
                y = (row - 1) * h // CELLS
                d.text(
                    (x + 4, y + 3),
                    f"{col},{row}",
                    fill=(114, 244, 255, 225),
                    font=cell_font,
                    stroke_width=1,
                    stroke_fill=(0, 0, 0, 210),
                )
    return canvas


def mark_point(canvas, point, name):
    d = ImageDraw.Draw(canvas)
    x, y = point
    d.ellipse((x - 12, y - 12, x + 12, y + 12), outline="magenta", width=3)
    d.point(point, fill="magenta")
    d.text(
        (max(2, min(canvas.width - 35, x + 12)), max(2, y - 26)),
        name,
        fill="magenta",
        font=ImageFont.load_default(size=18),
        stroke_width=2,
        stroke_fill="black",
    )


def markers(image, candidates):
    canvas = image.copy()
    d = ImageDraw.Draw(canvas)
    for name, c in candidates.items():
        if "poi" in c:
            x, y, right, bottom = View.ocr_region(canvas.size, c["poi"]).bounds()
            box = (x, y, right - 1, bottom - 1)
            d.rectangle(box, outline="gold", width=3)
            d.text(
                (x + 4, y + 4),
                name,
                fill="gold",
                font=ImageFont.load_default(size=19),
                stroke_width=2,
                stroke_fill="black",
            )
    return canvas


def difference(a, b, point=None):
    if a.size != b.size:
        raise ValueError("display changed")
    if point is not None:
        x, y = point
        area = (
            max(0, x - 35),
            max(0, y - 20),
            min(a.width, x + 36),
            min(a.height, y + 21),
        )
        a, b = a.crop(area), b.crop(area)
    else:
        a, b = a.resize((160, 90)), b.resize((160, 90))
    return round(max(ImageStat.Stat(ImageChops.difference(a, b)).mean), 2)


def label_similarity(before, after, box, current):
    """Compare the same native pixels after removing uniform luminance shifts."""
    if before.size != after.size:
        raise Stop("DISPLAY_CHANGED")
    intersection = max(
        0, min(box.right, current.right) - max(box.left, current.left)
    ) * max(0, min(box.bottom, current.bottom) - max(box.top, current.top))
    overlap = intersection / (
        box.width * box.height + current.width * current.height - intersection
    )
    a, b = (im.crop(box.bounds()).convert("L") for im in (before, after))
    stats_a, stats_b = ImageStat.Stat(a), ImageStat.Stat(b)
    sa, sb = stats_a.stddev[0], stats_b.stddev[0]
    if min(sa, sb) < 5:
        return overlap, 0.0
    # Var(A-B) = Var(A) + Var(B) - 2 Cov(A,B). The absolute difference
    # has the same second moment as the signed difference.
    mse = ImageStat.Stat(ImageChops.difference(a, b)).rms[0] ** 2
    variance = mse - (stats_a.mean[0] - stats_b.mean[0]) ** 2
    correlation = (sa * sa + sb * sb - variance) / (2 * sa * sb)
    return overlap, min(1.0, max(-1.0, correlation))
