"""Bind a single semantic intent to evidence from one capture."""

from dataclasses import dataclass
import math
from PIL import Image, ImageDraw, ImageFont
from . import elements
from .ppocr import Match, unique
from .runtime import Stop
from .view import View

MAX_CHOICES = 40


@dataclass(frozen=True)
class Element:
    kind: str
    box: View
    score: float
    line: Match | None = None

    @property
    def center(self):
        b = self.box
        return ((b.left + b.right) // 2, (b.top + b.bottom) // 2)

    def describe(self):
        return dict(
            kind=self.kind,
            label=self.line.text if self.line else "",
            box=self.box.bounds(),
        )


def overlap(a, b):
    w = max(0, min(a.right, b.right) - max(a.left, b.left))
    h = max(0, min(a.bottom, b.bottom) - max(a.top, b.top))
    area = w * h
    return area / (a.width * a.height + b.width * b.height - area)


def candidates(frame, lines, report, region):
    pool = []
    for line in lines:
        if not line.text.strip():
            continue
        try:
            unique([line], line.text, region)
        except Stop as exc:
            if exc.code not in {
                "TEXT_LOW_CONFIDENCE",
                "TEXT_CLIPPED",
                "TEXT_NOT_FOUND",
            }:
                raise
            continue
        pool.append(Element("label", line.box, line.recognition, line))
    observed = list(elements.detections(frame, report))
    for kind, box, score in observed:
        if kind in {
            "Text",
            "Heading",
            "Screen",
            "Window",
            "Table",
            "Scroll",
            "List",
            "Side Bar",
            "Navigation Bar",
            "Toolbar",
            "Status Bar",
        }:
            continue
        x, y = (box.left + box.right) // 2, (box.top + box.bottom) // 2
        if not (region.left <= x < region.right and region.top <= y < region.bottom):
            continue
        if score >= 0.5 and min(box.width, box.height) >= 4:
            pool.append(Element(kind, box, score))
    result = []
    for item in sorted(pool, key=lambda e: (e.line is None, -e.score)):
        if any(overlap(item.box, other.box) >= 0.85 for other in result):
            continue
        result.append(item)
    if not result:
        raise Stop("ELEMENT_NOT_FOUND", "ESCALATED")
    if len(result) > MAX_CHOICES:
        raise Stop("ELEMENT_SET_TOO_LARGE", "ESCALATED")
    result.sort(key=lambda e: (round(e.center[1] / 12), e.center[0]))
    options = {f"E{i}": item for i, item in enumerate(result, 1)}
    table = {k: e.describe() for k, e in options.items()}
    # Low-confidence peers provide order only. They never get selectable IDs.
    for key, item in options.items():
        if item.line:
            continue
        peers = [
            b
            for kind, b, s in observed
            if kind == item.kind
            and s >= 0.30
            and abs((b.top + b.bottom) / 2 - item.center[1]) <= item.box.height * 0.25
            and 0.7 <= b.height / item.box.height <= 1.4
            and 0.7 <= b.width / item.box.width <= 1.4
        ]
        peers = sorted(set(peers), key=lambda b: b.left)
        if len(peers) > 1 and all(a.right <= b.left for a, b in zip(peers, peers[1:])):
            table[key].update(
                row_position=peers.index(item.box) + 1, row_count=len(peers)
            )
    return options, table


def indexed(image, options, full):
    marked = image.copy()
    draw = ImageDraw.Draw(marked)
    font = ImageFont.load_default(size=16)
    for key, item in options.items():
        x, y = full.project((item.box.left, item.box.top), image.size)
        draw.text(
            (x, y),
            key,
            font=font,
            fill="yellow",
            stroke_width=2,
            stroke_fill="black",
            anchor="lb" if y >= 18 else "lt",
        )
    return marked


def gallery(image, options):
    cols = min(4, len(options))
    canvas = Image.new(
        "RGB", (cols * 300, math.ceil(len(options) / cols) * 112), "#202020"
    )
    draw = ImageDraw.Draw(canvas)
    font = ImageFont.load_default(size=18)
    for i, (key, item) in enumerate(options.items()):
        crop = image.crop(item.box.bounds())
        scale = min(240 / crop.width, 102 / crop.height, 3)
        crop = crop.resize(
            (max(1, round(crop.width * scale)), max(1, round(crop.height * scale)))
        )
        x, y = i % cols * 300, i // cols * 112
        draw.text((x + 3, y + 42), key, font=font, fill="white")
        canvas.paste(crop, (x + 50, y + (112 - crop.height) // 2))
    return canvas


def resolve(controller, frame, intent, turn, image):
    """Return a bound element or the exact options deferred to the Harness."""
    run = controller.run
    target, poi = intent["target"], intent["poi"]
    region = View.ocr_region(frame.image.size, poi)
    lines = []
    if controller.ocr is not None:
        hit, lines, region = controller.ocr.search(
            frame, dict(text=target, poi=poi), turn, "selected", local=True
        )
        if hit is not None:
            return Element("label", hit.box, hit.recognition, hit), {}
    report = controller.windows.elements(frame)
    options, table = candidates(frame, lines, report, region)
    image = indexed(image, options, View.full(frame.image.size))
    image.save(run.path / f"indexed-{turn}.png")
    sheet = gallery(frame.image, options)
    sheet.save(run.path / f"elements-{turn}.png")
    run.event(
        "resolver.options",
        view=turn,
        capture=frame.id,
        request=report["requestId"],
        elements=table,
        poi=poi,
        native=region.bounds(),
    )
    choice = controller.models.choose_element(
        image, sheet, target, table, frame.image.size
    )
    run.event("resolver.choice", view=turn, capture=frame.id, choice=choice)
    if choice == "ESCALATE":
        return None, options
    if choice not in options:
        raise Stop("UNKNOWN_CHOICE")
    return options[choice], {}
