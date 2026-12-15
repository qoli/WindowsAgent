"""One screen grid for text and inspection. Icons use the visible view's fractions."""

from dataclasses import dataclass
from PIL import Image, ImageChops, ImageDraw, ImageFont, ImageStat
from .runtime import Stop

CELLS = 12
SCREEN = (1, 1, CELLS, CELLS)
GRID = 1000


def scale(v, length):
    if type(v) is not int or not 0 <= v <= GRID or length < 1:
        raise ValueError("invalid normalized point")
    return (v * (length - 1) + GRID // 2) // GRID


def check_poi(poi, visible=SCREEN):
    if (
        not isinstance(poi, (tuple, list))
        or len(poi) != 4
        or not all(type(i) is int for i in poi)
        or not visible[0] <= poi[0] <= poi[2] <= visible[2]
        or not visible[1] <= poi[1] <= poi[3] <= visible[3]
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
    def region(cls, size, poi):
        w, h = size
        if min(w, h) < CELLS:
            raise Stop("DISPLAY_TOO_SMALL")
        left, top, right, bottom = check_poi(poi)
        return cls(
            (left - 1) * w // CELLS,
            (top - 1) * h // CELLS,
            right * w // CELLS,
            bottom * h // CELLS,
        )

    @property
    def width(self):
        return self.right - self.left

    @property
    def height(self):
        return self.bottom - self.top

    def point(self, x, y):
        return self.left + scale(x, self.width), self.top + scale(y, self.height)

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


def grid(image, visible=SCREEN):
    """Label by absolute screen cells, even when zoomed. Do not add pixels."""
    canvas = image.copy()
    d = ImageDraw.Draw(canvas, "RGBA")
    w, h = canvas.size
    left, top, right, bottom = visible
    font = ImageFont.load_default(size=18)
    for a, z, length, horizontal in ((left, right, w, True), (top, bottom, h, False)):
        for i in range(a, z + 1):
            x0 = (i - a) * length // (z - a + 1)
            x1 = (i - a + 1) * length // (z - a + 1)
            if i > a:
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
    for row in range(top, bottom + 1):
        for col in range(left, right + 1):
            x = (col - left) * w // (right - left + 1)
            y = (row - top) * h // (bottom - top + 1)
            if w // (right - left + 1) >= 52 and h // (bottom - top + 1) >= 34:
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


def markers(image, candidates, visible=SCREEN):
    canvas = image.copy()
    d = ImageDraw.Draw(canvas)
    left, top, right, bottom = visible
    for name, c in candidates.items():
        if "poi" in c:
            x, y, x2, y2 = check_poi(c["poi"], visible)
            box = (
                (x - left) * canvas.width // (right - left + 1),
                (y - top) * canvas.height // (bottom - top + 1),
                (x2 - left + 1) * canvas.width // (right - left + 1) - 1,
                (y2 - top + 1) * canvas.height // (bottom - top + 1) - 1,
            )
            color = "gold" if c["tool"] == "click_text" else "cyan"
            d.rectangle(box, outline=color, width=3)
            d.text(
                (box[0] + 4, box[1] + 4),
                name,
                fill=color,
                font=ImageFont.load_default(size=19),
                stroke_width=2,
                stroke_fill="black",
            )
        elif c["tool"] in ("click", "hover"):
            mark_point(
                canvas,
                (scale(c["x"], canvas.width), scale(c["y"], canvas.height)),
                name,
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
