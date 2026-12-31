"""Read a single selected controller tooltip on an F8 double tap or a verified copy timeout.

This module does not operate the game. It uses the maintained capture helper
and WindowsAgent's frame-bound DirectML OCR service. No screenshot
or raw recognized desktop text is written to the market request or logs.
"""

import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import unicodedata

from appraisal import FLASK_AFFIXES
from directml_ocr import FX_PIXEL_LIMIT, FrameOCR, Reject, View
from history import stamp

ROOT = Path(__file__).resolve().parents[2]
CAPTURE = ROOT.parent / "gameGuide/tools/pc_screenshot/capture_go_agent.py"
PROFILE = (2560, 1440)

ACTIONS = {
    "從倉庫中取出": "stash",
    "存放至倉庫": "inventory",
    "存放至倉庫中": "inventory",
    "調整上架價格": "shop",
    "下架": "shop",
    "裝備": "inventory",
    "取消裝備": "equipped",
    "購買": "vendor",
    "購買物品": "vendor",
    "販賣": "inventory",
    "出售": "inventory",
}
# The same reviewed templates as the planner. A digit-first instant
# recovery line and decimal charges do not match ordinary gear patterns.
FLASK_STAT = re.compile(
    "|".join(
        re.escape(t).replace(r"\#", r"[0-9]{1,3}(?:\.[0-9]{1,3})?")
        for t in FLASK_AFFIXES
    )
)
# Only publish observed, agreed metric lines understood by the app.
STAT = re.compile(
    r"(?:(?:護甲值?|能量護盾|閃避值|精魂|暴擊率|暴擊機率|每秒攻擊次數):[0-9,.]+%?"
    r"|(?:物理|火焰|冰冷|閃電|混沌)傷害:[0-9,]+(?:到|至|-)[0-9,]+"
    r"|\+\d{1,4}(?:\(\d+-\d+\))?(?:最大生命|最大魔力|精魂|%(?:火焰|冰冷|閃電|混沌|全元素|全部元素|所有元素)抗性)"
    r"|\+\d{1,2}全部[\u3400-\u9fff]{0,8}技能(?:寶石)?等級"
    r"|全部[\u3400-\u9fff]{0,8}技能(?:寶石)?的?等級\+\d{1,2}"
    r"|(?:攻擊)?附加\d{1,4}至\d{1,4}(?:物理|火焰|冰冷|閃電|混沌)傷害"
    r"|\+[1-9]\d{0,3}命中值"
    r"|以\d{1,2}(?:\.\d{1,2})?%物理(?:攻擊)?傷害偷取(?:生命|魔力)"
    r"|(?:攻擊)?每擊中一名敵人,獲得[1-9]\d{0,2}(?:生命|魔力)"
    # Keep the decimal point and both damage endpoints for the planner.
    r"|(?:[1-9]\d{0,2}(?:\.\d{1,2})?|0\.\d{1,2})每秒生命回復"
    r"|[1-9]\d{0,3}至[1-9]\d{0,3}點物理荊棘傷害"
    r"|每個被擊殺的敵人,獲得[1-9]\d{0,2}(?:生命|魔力)"
    r"|擊殺時恢復[1-9]\d?%生命"
    r"|\+[1-9]最大元素灌注數量"
    r"|增加等同於你[1-9]\d?%最大能量護盾的異常狀態門檻"
    r"|若你近期未遭暈眩,增加[1-9]\d?%暈眩門檻"
    r"|(?:品質:\+?\d{1,2}%|物品等級:(?:[1-9]\d?|100)|\+\d{1,3}點(?:力量|敏捷|智慧))"
    r"|[\u3400-\u9fff]{0,10}(?:增加|穿透)\d{1,3}%[\u3400-\u9fff]{1,14}"
    r"|增加\d+(?:\(\d+-\d+\))?%移動速度)"
)
TEXT = re.compile(r"[\u3400-\u9fffA-Za-z0-9:'’·()\-]{2,44}")
STACK = re.compile(r"堆疊數量:([1-9]\d{0,5})/[1-9]\d{0,5}")
RECIPE = re.compile(
    r"([1-9]\d{0,3})[xX×]([\u3400-\u9fff]{2,24}(?:\(等級(?:[1-9]|1\d|20)\))?)"
)
RECIPE_GEM = re.compile(r"(技能|輔助)(?:等級([1-9]|1\d|20))?:([\u3400-\u9fff]{2,24})")
GEM_LEVEL = re.compile(r"等級:([1-9]|1\d|20)(\((?:最[大高](?:等級)?|Max)\))?")
UNCUT = re.compile(r"未切割的(技能|精魂|輔助)寶石\(等級([1-9]\d?)\)")
TRIAL_PROPERTY = re.compile(r"(?:區域等級|試煉數量):(?:[1-9][0-9]?|100)")
TRIAL_HINTS = {"怯懦", "勝利", "致命"}
GIFT_LEVEL = re.compile(r"物品等級:(?:[1-9][0-9]?|100)")
GIFT_COST = re.compile(r"需要[1-9][0-9]{0,5}巢裔之血")
REQUIREMENT = re.compile(
    r"需求:等級[1-9]\d{0,2}(?:,[1-9]\d{0,3}(?:力量|敏捷|智慧)){1,3}"
)


# DirectML can emit either glyph from a Traditional Chinese label. Restrict
# equivalence to these unambiguous pairs. Never edit digits or infer a name.
GLYPHS = str.maketrans({"毁": "毀", "数": "數"})


def norm(s):
    return "".join(unicodedata.normalize("NFKC", s).split()).translate(GLYPHS)


def panel_view(crop, header_width):
    """Only discard spare outer margins. Keep the entire item and footer."""
    width = crop.right - crop.left
    height = crop.bottom - crop.top
    allowed = FX_PIXEL_LIMIT // height
    trim = max(0, (width - allowed + 1) // 2)
    if trim and (crop.left == 0 or crop.right == PROFILE[0]):
        # The screen already clipped one of the outer margins. Symmetric
        # trimming could now cut text on the side nearest the edge.
        return crop, "price-text"
    if width - 2 * trim >= max(header_width, (height * 5 + 7) // 8):
        return View(
            crop.left + trim, crop.top, crop.right - trim, crop.bottom
        ), "price-dark"
    return crop, "price-text"


def check_frame(meta, req):
    fg, rule = meta.get("foreground", {}), meta.get("rule", {})
    if (
        fg.get("executable_name") != "PathOfExileSteam.exe"
        or fg.get("process_id") != req["pid"]
        or rule.get("id") != fg.get("executable_name")
        or rule.get("status") != "matched"
        or rule.get("schemaVersion") != 7
        or not rule.get("generation")
    ):
        raise Reject("FOCUS")
    if (meta["width"], meta["height"]) != PROFILE:
        raise Reject("PROFILE")
    captured = stamp(meta["created_at"])
    # Both timestamps are from the Windows clock.
    if captured.tzinfo is None:
        raise Reject("STALE")
    age_ms = captured.timestamp() * 1000 - req["atMs"]
    if not -10 <= age_ms <= 1800:
        raise Reject("STALE")
    return max(0, age_ms) / 1000


def frame_deadline(started, received, capture_age):
    # The companion stops accepting answers at 7 s. Include both the
    # Windows press-to-capture interval and Mac wait for the PNG, without
    # double-counting the capture itself. Reserve 600 ms for the reply.
    return min(started, received - capture_age) + 6.4


def headers(frame):
    """Locate double-height yellow or orange headers by their horizontal trim."""
    import cv2
    import numpy as np

    r, g, b = frame.astype("int16").transpose(2, 0, 1)
    mask = (r > 200) & (g > 116) & (b < 148) & (r - b > 76)
    bars = cv2.morphologyEx(
        mask.astype("uint8"), cv2.MORPH_OPEN, np.ones((1, 204), np.uint8)
    )
    _, _, regions, _ = cv2.connectedComponentsWithStats(bars, connectivity=8)
    for x, y, w, h, _ in regions[1:].tolist():
        if not (245 <= w <= 1260 and 2 <= h <= 8 and y + 195 < 1340):
            continue
        cx = x + (w - 1) // 2
        crop = frame[y + 8 : y + 65, cx - 100 : cx + 100]
        rr, gg, bb = crop.transpose(2, 0, 1)
        orange = ((rr > 210) & (gg > 83) & (gg <= 175) & (bb < 85)).sum()
        yellow = ((rr > 218) & (gg >= 187) & (bb <= 109)).sum()
        if max(orange, yellow) > 300 and max(orange, yellow) > 2 * min(orange, yellow):
            yield (cx, y, w, "unique" if orange > yellow else "rare")


def single_headers(frame):
    """Two inset rules, four pixels apart, distinguish single-line headers."""
    import cv2
    import numpy as np

    # The long, unbroken top rule identifies the family. The inner line
    # may be antialiased differently depending on the world behind it.
    colors = [
        ("currency", (185, 162, 120), (220, 201, 170)),
        ("magic", (145, 152, 215), (195, 201, 255)),
        ("normal", (156, 156, 140), (211, 209, 206)),
    ]
    for rarity, low, high in colors:
        mask = cv2.inRange(frame, low, high)
        bars = cv2.morphologyEx(mask, cv2.MORPH_OPEN, np.ones((1, 190), np.uint8))
        regions = cv2.connectedComponentsWithStats(bars, connectivity=8)[2][1:].tolist()
        for x, y, w, h, _ in regions:
            if not (220 <= w <= 1260 and h == 1 and y + 90 < 1340):
                continue
            red, green, blue = map(int, frame[y, x + w // 2])
            if rarity == "currency" and red - blue < 42:
                continue
            if rarity == "normal" and not (
                -3 <= red - blue < 24 and abs(red - green) < 12
            ):
                continue
            if rarity == "magic" and blue - red < 55:
                continue
            if any(
                y2 == y + 4
                and abs((x2 + w2 // 2) - (x + w // 2)) <= 10
                and 18 <= w - w2 <= 55
                for x2, y2, w2, _, _ in regions
            ):
                yield x + w // 2, y, w, rarity


def controller_button(frame, cx, y, stop):
    """Bound detection at the first controller footer, never infer an action from colour."""
    import cv2
    import numpy as np

    start, left = y + 140, max(0, cx - 224)
    if stop - start < 36:
        return None
    roi = frame[start:stop, left : cx + 224]
    red, green, blue = roi.transpose(2, 0, 1)
    yellow = (red > 206) & (green > 185) & (blue < 137)
    azure = (red < 149) & (green > 124) & (blue > 198)
    # The controller's Y and X are coloured glyphs on a circular grey button.
    for key, mask in (("Y", yellow), ("X", azure)):
        boxes = cv2.connectedComponentsWithStats(mask.astype("uint8"))[2][1:]
        for x, t, w, h, count in boxes.tolist():
            if not (11 <= w <= 18 and 16 <= h <= 21 and 85 <= count <= 140):
                continue
            col, row = x + w // 2, t + h // 2
            if col < 16 or row < 16:
                continue
            disc = roi[row - 15 : row + 16, col - 15 : col + 16].astype("int16")
            if (
                np.count_nonzero(
                    (np.ptp(disc, axis=2) < 12)
                    & (disc[:, :, 0] > 51)
                    & (disc[:, :, 0] < 112)
                )
                >= 420
            ):
                return key, left + col, start + row
    return None


def gem_band(frame):
    """Use the required turquoise title near x=866 to bound the gem properties."""
    import numpy as np

    r, g, b = frame[:1325, 854:950].astype("int16").transpose(2, 0, 1)
    teal = (g > 164) & (g - r > 20) & (b - r > 20)
    peaks = np.flatnonzero(np.convolve(teal.sum(axis=1), np.ones(22), "same") >= 80)
    if not len(peaks):
        raise Reject("RECIPE_TITLE")
    top = max(0, int(peaks[0]) - 36)
    return top, min(1325, top + 360)


def recipe_marker(frame):
    """The gold selection arrow is 34 pixels above its own reward line."""
    import numpy as np

    r, g, b = frame[350:1078, :50].transpose(2, 0, 1)
    mask = (r > 225) & (g > 182) & (b < 176)
    rows = np.flatnonzero(mask.sum(axis=1) > 10)
    if len(rows) < 6 or rows[-1] - rows[0] > 40:
        raise Reject("UNSURE")
    # Subpixel antialiasing can drop the last row of the arrow. Use its
    # nearest centre pixel, rounding a half row toward the reward.
    return int(np.median(rows) + 0.5) + 350


def corruption(frame, cx, y, stop, lines):
    """Require agreement between the centered red line and the actual label."""
    import numpy as np

    r, g, b = (
        frame[y + 83 : stop - 19, cx - 45 : cx + 46].astype("int16").transpose(2, 0, 1)
    )
    if len(r) < 28:
        raise Reject("UNSURE")
    red = (r > 180) & (r - g > 86) & (r - b > 66) & (g - b < 32) & (b > 55)
    # The missing attribute of an unequippable item is printed in red.
    # Exclude only the height of a complete, centred requirements row.
    for line in lines:
        if (
            abs(line.center[0] - cx) < 18
            and line.recognition >= 0.90
            and line.detection >= 0.8
            and REQUIREMENT.fullmatch(norm(line.text))
        ):
            _, top, _, bottom = line.box.bounds()
            if 18 <= bottom - top <= 36 and top >= y + 83 and bottom < stop - 19:
                red[top - y - 83 : bottom - y - 83] = False
    band = np.convolve(red.sum(axis=1), np.ones(28), "same")
    candidates = [
        line
        for line in lines
        if abs(line.center[0] - cx) < 40
        and y + 80 < line.center[1] < stop - 19
        and ("染" in norm(line.text) or "未鑑" in norm(line.text))
    ]
    if band.max() < 220 and not candidates:
        return False
    if len(candidates) == 1:
        line = candidates[0]
        if (
            norm(line.text) in ("已汙染", "已污染")
            and line.recognition >= 0.8
            and band.max() > 440
            and abs(line.center[1] - int(band.argmax()) - 83 - y) < 9
        ):
            return True
    raise Reject("UNSURE")


def select_action(lines, cx, y, *, frame=None):
    entries = []
    for line in lines:
        txt = norm(line.text)
        if (
            txt in ACTIONS
            and abs(line.center[0] - cx) <= 185
            and line.center[1] > y + 155
            and line.recognition >= 0.87
            and line.detection >= 0.53
        ):
            entries.append((txt, line))
    if not entries:
        return None
    rows = [line.center[1] for _, line in entries]
    if max(rows) - min(rows) > 9:
        raise Reject("UNSURE")
    roles = {ACTIONS[txt] for txt, _ in entries}
    if len(roles) == 1:
        return roles.pop(), rows[0]

    # A controller can equip straight from the stash. Only the paired
    # X Equip / Y Withdraw footer proves this case, never "Equip" alone.
    if frame is not None and len(entries) == 2:
        (left, equip), (right, take) = sorted(entries, key=lambda e: e[1].center[0])
        if (
            (left, right) == ("裝備", "從倉庫中取出")
            and abs(equip.center[0] - cx + 83) <= 18
            and abs(take.center[0] - cx - 86) <= 18
            and all(
                line.recognition >= 0.93 and line.detection >= 0.65
                for _, line in entries
            )
        ):
            button = controller_button(frame, cx, y, min(1335, max(rows) + 34))
            if (
                button
                and button[0] == "Y"
                and abs(button[1] - cx + 12) <= 12
                and all(abs(button[2] - row) <= 8 for row in rows)
            ):
                return "stash", min(rows)
    raise Reject("UNSURE")


class Reader:
    def __init__(self, *, keep_frame=False):
        self.keep_frame = keep_frame
        self.reader = None
        self.deadline = 0
        self.evidence = ""
        self.frame = None
        self.header_count = None
        self.View = View

    def check(self):
        if time.monotonic() > self.deadline:
            raise Reject("STALE")

    def confirm(self, frame, line, threshold, *, count=False):
        x, y, r, b = line.box.bounds()
        if x < 10 or y < 2 or r >= frame.shape[1] - 10 or b >= frame.shape[0] - 2:
            return ""
        text = norm(line.text)
        if line.recognition < threshold or line.detection < 0.51:
            return ""
        # A second crop of this line from the same frame. No second capture.
        second, score = self.reader.recognize(
            self.View(x - 5, y - 1, r + 5, b + 1)
            if count
            else self.View(x - 6, y + 1, r + 6, b - 1)
        )
        if norm(second) != text or score < threshold:
            return ""
        return text

    def recipe_row(self, im, frame):
        """Read only the reward aligned with the arrow, never an adjacent row."""
        y = recipe_marker(frame)
        lines = self.reader.read(im, self.View(0, 292, 777, 364))
        headings = [
            line
            for line in lines
            if abs(line.center[0] - 384) < 20 and abs(line.center[1] - 329) < 10
        ]
        if len(headings) != 1 or self.confirm(frame, headings[0], 0.90) != "符形組合":
            raise Reject("UNSURE")
        selected = [
            line
            for line in self.reader.read(im, self.View(178, y + 3, 763, y + 65))
            if abs(line.center[1] - y - 34) < 10 and 370 < line.center[0] < 715
        ]
        if len(selected) != 1:
            raise Reject("RECIPE_ROW")
        text = self.confirm(frame, selected[0], 0.92)
        if not text:
            raise Reject("RECIPE_ROW")
        return text

    def recipe(self, im, frame, title):
        row = RECIPE.fullmatch(self.recipe_row(im, frame))
        if not row or row[2] != title:
            raise Reject("RECIPE_TITLE")
        return int(row[1])

    def recipe_level(self, frame, line, explicit):
        # The tight box around the long max-level label can clip its
        # parentheses. Only retry when the selected row also specifies 20.
        text = norm(line.text)
        if line.recognition >= 0.91 or explicit != "20" or text != "等級:20(最高等級)":
            return self.confirm(frame, line, 0.91, count=True)
        x, y, r, b = line.box.bounds()
        if (
            line.recognition < 0.85
            or line.detection < 0.51
            or x < 7
            or y < 2
            or r + 7 > frame.shape[1]
            or b + 2 > frame.shape[0]
        ):
            return ""
        for dx, dy in ((5, 1), (7, 2)):
            value, score = self.reader.recognize(
                self.View(x - dx, y - dy, r + dx, b + dy)
            )
            if norm(value) != text or score < 0.91:
                return ""
        return text

    def recipe_gem(self, im, frame):
        # Skill rewards use an icon and a left-aligned teal title instead of
        # the centred currency trim. The row can omit the actual gem level.
        row = RECIPE_GEM.fullmatch(self.recipe_row(im, frame))
        if not row:
            raise Reject("RECIPE_TITLE")
        kind, explicit, name = row.groups()
        # Tall descriptions can push the header all the way to the top edge.
        top, bottom = gem_band(frame)
        lines = self.reader.read(im, self.View(774, top, 1615, bottom))
        titles = [
            line
            for line in lines
            if abs(line.box.bounds()[0] - 866) < 16 and norm(line.text) == name
        ]
        if len(titles) != 1 or self.confirm(frame, titles[0], 0.92) != name:
            raise Reject("RECIPE_TITLE")
        x, top, right, bottom = titles[0].box.bounds()
        r, g, b = frame[top:bottom, x:right].astype("int16").transpose(2, 0, 1)
        if ((g > 164) & (g - r > 20) & (b - r > 20)).sum() < 80:
            raise Reject("RECIPE_TITLE")
        # Only the item's own "等級: 18" qualifies. A requirement such as
        # "需求: 等級 78", a cost or a nearby recipe cannot supply the number.
        levels = [
            line
            for line in lines
            if abs(line.box.bounds()[0] - 796) < 16
            and top + 45 < line.center[1] < top + 265
            and norm(line.text).startswith("等級")
        ]
        stat = kind
        if kind == "技能" or explicit or levels:
            if len(levels) != 1:
                raise Reject("GEM_LEVEL")
            level = GEM_LEVEL.fullmatch(self.recipe_level(frame, levels[0], explicit))
            if (
                not level
                or (explicit and explicit != level[1])
                or (level[2] and level[1] != "20")
            ):
                raise Reject("GEM_LEVEL")
            stat += "等級:" + level[1]
        return dict(
            name=name, base=name, rarity="gem", stack=1, action="recipe", stats=[stat]
        )

    def recipe_title(self, frame, lines, cx, y):
        # OCR can split a level suffix from the item name. Require agreement
        # on both pieces and on the entire joined title in the same frame.
        band = sorted(
            [line for line in lines if abs(line.center[1] - y - 26) < 8],
            key=lambda line: line.center[0],
        )
        if len(band) == 1 and abs(band[0].center[0] - cx) < 18:
            return self.confirm(frame, band[0], 0.90)
        if len(band) != 2:
            return ""
        left, right = band
        x, top, end, bottom = left.box.bounds()
        start, t, r, b = right.box.bounds()
        if abs((x + r) / 2 - cx) > 16 or not -16 <= start - end <= 32:
            return ""
        if any(line.recognition < 0.91 or line.detection < 0.51 for line in band):
            return ""
        base, suffix = norm(left.text), norm(right.text)
        if not base or not re.fullmatch(r"\(等級(?:[1-9]|1\d|20)\)", suffix):
            return ""
        # When the two boxes overlap, expanding the left piece alone can
        # capture the opening bracket. Read the complete span twice instead.
        for inset in (0, 1):
            joined, score = self.reader.recognize(
                self.View(x - 5, min(top, t) + inset, r + 5, max(bottom, b) - inset)
            )
            if score < 0.91 or norm(joined) != base + suffix:
                return ""
        return base + suffix

    def on_ground(self, im, frame, title, stack):
        # Only the focused pickup label has the bright backing and controller
        # button. Require the label and right-hand tooltip to agree.
        import numpy as np

        labels = self.reader.read(im, self.View(655, 275, 1890, 1180))
        found = []
        for line in labels:
            text = norm(line.text)
            if not text.endswith(title):
                continue
            x, y, r, b = line.box.bounds()
            if x < 5 or y < 5 or r + 50 >= frame.shape[1] or b >= frame.shape[0]:
                continue
            red, green, blue = frame[y:b, x:r].transpose(2, 0, 1)
            light = (red >= 235) & (green >= 195) & (blue < 189)
            cr, cg, cb = (
                frame[y - 4 : b + 4, r : r + 50].astype("int16").transpose(2, 0, 1)
            )
            if (
                light.mean() < 0.42
                or np.count_nonzero((cg > 95) & (cg - cr > 30) & (cg - cb > 30)) < 60
            ):
                continue
            if text != self.confirm(frame, line, 0.91):
                raise Reject("UNSURE")
            prefix = text[: -len(title)]
            if prefix and not re.fullmatch(str(stack) + r"[xX×]?", prefix):
                raise Reject("UNSURE")
            found.append(text)
        return len(found) == 1

    def quantity(self, frame, lines, cx, y):
        counts = sorted(
            (
                line
                for line in lines
                if abs(line.center[0] - cx) < 128 and abs(line.center[1] - y - 78) < 10
            ),
            key=lambda line: line.center[0],
        )
        if len(counts) == 1 and abs(counts[0].center[0] - cx) < 22:
            match = STACK.fullmatch(self.confirm(frame, counts[0], 0.91, count=True))
            return int(match[1]) if match else None
        if len(counts) == 1:
            # On translucent panels the detector may see only the numerator
            # left of centre. Only two complete, agreeing reads can restore it.
            left = counts[0]
            prefix = norm(left.text)
            if not (
                22 <= cx - left.center[0] <= 48
                and left.recognition >= 0.91
                and left.detection >= 0.51
                and re.fullmatch(r"堆疊數量:[1-9]\d{0,5}", prefix)
            ):
                return None
            x, top, end, bottom = left.box.bounds()
            r = 2 * cx - x
            if not 18 <= r - end <= 96:
                return None
            expected = None
        elif len(counts) == 2:
            # Two fragments require their own confirmations as well.
            left, right = counts
            x, y0, lx, b = left.box.bounds()
            rx, y1, r, b1 = right.box.bounds()
            top, bottom = min(y0, y1), max(b, b1)
            if not (0 <= rx - lx < 26 and abs((x + r) // 2 - cx) < 14):
                return None
            prefix = self.confirm(frame, left, 0.91, count=True)
            rhs = self.confirm(frame, right, 0.91, count=True)
            expected = prefix + "/" + rhs
            if not STACK.fullmatch(expected):
                return None
        else:
            return None
        if not (
            x >= 6
            and top >= 3
            and r + 6 < frame.shape[1]
            and bottom + 2 < frame.shape[0]
        ):
            return None
        for inset in (-1, 1):
            text, score = self.reader.recognize(
                self.View(x - 5, top + inset, r + 5, bottom - inset)
            )
            value = norm(text)
            if (
                score < 0.91
                or not STACK.fullmatch(value)
                or not value.startswith(prefix + "/")
            ):
                return None
            if expected is not None and value != expected:
                return None
            expected = value
        return int(STACK.fullmatch(expected)[1])

    def listed_currency(self, frame, lines, cx, y, title):
        action = select_action(lines, cx, y)
        if not action or action[0] not in ("stash", "inventory", "shop", "vendor"):
            raise Reject("UNSURE")
        fields = {}
        hint = None
        gift = title.endswith("之胎贈")
        required = ("物品等級", "巢裔之血") if gift else ("區域等級", "試煉數量")
        for line in lines:
            if abs(line.center[0] - cx) > 45 or not y + 51 < line.center[1] < min(
                y + 195, action[1] - 15
            ):
                continue
            text = norm(line.text)
            if gift:
                if text.startswith("物品等級"):
                    label, pattern = "物品等級", GIFT_LEVEL
                elif text.startswith("需要") or text.endswith("巢裔之血"):
                    label, pattern = "巢裔之血", GIFT_COST
                else:
                    continue
                if (
                    label in fields
                    or not pattern.fullmatch(text)
                    or text != self.confirm(frame, line, 0.93, count=True)
                ):
                    raise Reject("UNSURE")
                fields[label] = text
            elif text in TRIAL_HINTS:
                if (
                    hint
                    or title != "最後通牒雕刻"
                    or text != self.confirm(frame, line, 0.93)
                ):
                    raise Reject("UNSURE")
                hint = text
            elif text.startswith(("區域等級", "試煉數量")):
                label = text.partition(":")[0]
                if (
                    label in fields
                    or not TRIAL_PROPERTY.fullmatch(text)
                    or text != self.confirm(frame, line, 0.93, count=True)
                ):
                    raise Reject("UNSURE")
                fields[label] = text
        if set(fields) != set(required):
            raise Reject("UNSURE")
        stats = [fields[k] for k in required]
        if hint:
            stats.append(hint)
        return dict(
            name=title,
            base=title,
            rarity="currency",
            stack=1,
            stats=stats,
            action=action[0],
        )

    def currency(self, im, frame, lines, cx, y, w):
        import numpy as np

        if abs(cx - w // 2 - 795) < 12 and np.median(frame[300:355, 100:650, 0]) > 165:
            title = self.recipe_title(frame, lines, cx, y)
            if not title:
                raise Reject("RECIPE_TITLE")
            qty = self.recipe(im, frame, title)
            return dict(
                name=title, base=title, rarity="currency", stack=qty, action="recipe"
            )
        names = [
            line
            for line in lines
            if abs(line.center[0] - cx) < 18 and abs(line.center[1] - y - 26) < 8
        ]
        if len(names) != 1:
            return None
        title = self.confirm(frame, names[0], 0.90)
        if not TEXT.fullmatch(title):
            return None
        if title in ("巨靈之幣", "最後通牒雕刻") or title.endswith("之胎贈"):
            return self.listed_currency(frame, lines, cx, y, title)
        if gem := UNCUT.fullmatch(title):
            # Uncut gems have a tier in their name and no stack fraction.
            # Check the level against the description when one is shown.
            engraving = False
            levels = []
            for line in lines:
                if not y + 53 < line.center[1] < y + 400:
                    continue
                if abs(line.center[0] - cx) < 110 and norm(line.text) in (
                    "銘刻技能寶石",
                    "銘刻輔助寶石",
                ):
                    engraving = bool(self.confirm(frame, line, 0.9))
                if abs(line.center[1] - y - 78) < 15:
                    levels.extend(re.findall(r"升級至(\d+)級", norm(line.text)))
            if levels and levels != [gem[2]]:
                raise Reject("UNSURE")
            if not engraving and not select_action(lines, cx, y):
                return None
            qty, role = 1, "uncut"
        else:
            qty = self.quantity(frame, lines, cx, y)
            if not qty:
                return None
            action = select_action(lines, cx, y)
            if action:
                role = action[0]
            elif cx > 1800 and self.on_ground(im, frame, title, qty):
                role = "ground"
            else:
                return None
        return dict(name=title, base=title, rarity="currency", stack=qty, action=role)

    def panel(self, frame, lines, cx, y, rarity):
        action = select_action(lines, cx, y, frame=frame)
        if not action:
            # An inventory item the character cannot equip can show only
            # the short Y prompt. Never accept a standalone stash heading.
            short = [
                line
                for line in lines
                if norm(line.text) == "倉庫"
                and abs(line.center[0] - cx - 27) < 9
                and line.center[1] > y + 155
                and line.recognition >= 0.94
                and line.detection >= 0.65
            ]
            if len(short) != 1:
                return None
            button = controller_button(frame, cx, y, min(1335, y + 1210))
            if (
                not button
                or button[0] != "Y"
                or abs(button[1] - cx + 25) > 8
                or abs(button[2] - short[0].center[1]) > 6
            ):
                return None
            action = ("inventory", short[0].center[1])
        role, stop = action
        titles = []
        for offset in (26,) if rarity in ("normal", "magic") else (23, 52):
            matches = [
                line
                for line in lines
                if abs(line.center[0] - cx) < 19
                and abs(line.center[1] - y - offset) < 8
            ]
            if len(matches) != 1:
                raise Reject("UNSURE")
            text = self.confirm(frame, matches[0], 0.875)
            if not TEXT.fullmatch(text):
                raise Reject("UNSURE")
            titles.append(text)
        name, base = titles[0], titles[-1]
        if rarity == "normal" and (
            name in ("巨靈之幣", "最後通牒雕刻") or name.endswith("之胎贈")
        ):
            return self.listed_currency(frame, lines, cx, y, name)
        # A Traditional/Simplified glyph variant, never edit distance.
        if rarity == "unique":
            name = name.replace("凛", "凜")
        corr = corruption(frame, cx, y, stop, lines)
        stats = []
        if rarity in ("rare", "magic", "normal"):
            levels = 0
            for line in lines:
                if (
                    abs(line.center[0] - cx) > 45
                    or not y + 85 < line.center[1] < stop - 20
                ):
                    continue
                text = norm(line.text)
                if text.startswith("物品等級:"):
                    # Even an unconfirmed or malformed second value removes
                    # the optional level. It cannot validate the first one.
                    levels += 1
                if not STAT.fullmatch(text) and not FLASK_STAT.fullmatch(text):
                    continue
                if stat := self.confirm(frame, line, 0.91):
                    stats.append(stat)
            if levels > 1:
                stats = [s for s in stats if not s.startswith("物品等級:")]
            if (
                len(stats) > 14
                or (not stats and rarity == "rare")
                or len(set(stats)) != len(stats)
            ):
                raise Reject("UNSURE")
        return dict(
            name=name,
            base=base,
            rarity=rarity,
            corrupted=corr,
            stats=stats,
            action=role,
        )

    def extract(self, im):
        import numpy as np

        frame = np.asarray(im)
        options = list(headers(frame)) + list(single_headers(frame))
        self.header_count = len(options)
        if not options and np.median(frame[300:355, 100:650, 0]) > 165:
            result = self.recipe_gem(im, frame)
            self.check()
            return result
        if not 1 <= len(options) <= 3:
            raise Reject("MISSING")
        found = []
        for cx, y, w, rarity in options:
            self.check()
            stop = min(1335, y + (525 if rarity == "currency" else 1210))
            button = None
            if (
                rarity == "currency"
                and abs(cx - w // 2 - 795) < 12
                and np.median(frame[300:355, 100:650, 0]) > 165
            ):
                # A recipe only uses the item's title and the selected row.
                stop = y + 72
            elif button := controller_button(frame, cx, y, stop):
                stop = min(stop, button[2] + 34)
            crop = self.View(
                max(0, cx - w // 2 - 35),
                max(0, y - 10) if rarity in ("currency", "normal", "magic") else y,
                min(2560, cx + w // 2 + 35),
                stop,
            )
            # Only the dark controller panels were validated with FX.
            # Recipes, ground labels and line confirmations read original RGB.
            if button:
                crop, preset = panel_view(crop, w)
                lines = self.reader.read(im, crop, preset=preset)
            else:
                lines = self.reader.read(im, crop)
            if rarity == "currency":
                result = self.currency(im, frame, lines, cx, y, w)
            else:
                result = self.panel(frame, lines, cx, y, rarity)
            if result:
                found.append(result)
        if len(found) != 1:
            raise Reject("UNSURE")
        self.check()
        return found[0]

    def once(self, req):
        self.evidence = ""
        self.frame = None
        self.header_count = None
        started = time.monotonic()
        origin = os.environ.get("WINDOWS_AGENT_HTTP_ORIGIN")
        if not origin:
            return {"error": "CAPTURE"}
        try:
            from PIL import Image

            with tempfile.TemporaryDirectory(prefix="poe-tooltip-") as work:
                proc = subprocess.run(
                    [
                        sys.executable,
                        str(CAPTURE),
                        "--json",
                        "--profile",
                        "native-png",
                        "--output-dir",
                        work,
                        "--no-cursor",
                        "--no-auto-restart",
                        "--timeout",
                        "4",
                        "--agent-url",
                        origin,
                    ],
                    cwd=ROOT,
                    capture_output=True,
                    timeout=5,
                )
                if proc.returncode:
                    return {"error": "CAPTURE"}
                meta = json.loads(proc.stdout)
                self.deadline = frame_deadline(
                    started, time.monotonic(), check_frame(meta, req)
                )
                png = Path(meta.get("png_path") or meta["image_path"]).resolve()
                if png.parent != Path(work).resolve() or png.suffix.lower() != ".png":
                    raise Reject("CAPTURE")
                data = png.read_bytes()
                if (
                    meta.get("profile") != "native-png"
                    or meta.get("format") != "png"
                    or hashlib.sha256(data).hexdigest() != meta.get("sha256")
                ):
                    raise Reject("OCR_EVIDENCE")
                with Image.open(io.BytesIO(data), formats=["PNG"]) as image:
                    if image.size != PROFILE:
                        raise Reject("PROFILE")
                    im = image.convert("RGB")
                self.check()
                self.reader = FrameOCR(origin, meta, im, self.deadline)
                # Retain only the original verified PNG and a small allowlist
                # of metadata for the caller. Never expose a window title,
                # a local path or the image in the wire reply.
                if self.keep_frame:
                    self.frame = (
                        data,
                        {
                            "captureId": self.reader.capture,
                            "capturedAt": meta["created_at"],
                            "ruleGeneration": self.reader.rule["generation"],
                            "sha256": self.reader.sha,
                            "width": im.width,
                            "height": im.height,
                        },
                    )
                try:
                    return {"tooltip": self.extract(im)}
                finally:
                    self.evidence = self.reader.summary()
                    self.reader.conn.close()
                    self.reader = None
        except Reject as err:
            return {"error": str(err)}
        except (subprocess.SubprocessError, OSError, ValueError, KeyError, TypeError):
            return {"error": "CAPTURE"}
        except (ImportError, RuntimeError):
            return {"error": "READER"}
