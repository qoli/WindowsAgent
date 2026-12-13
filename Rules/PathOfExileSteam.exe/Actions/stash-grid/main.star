# Native 2560x1440 slot centres, grouped by visual row.
CURRENCY = [
    [240, [84, 165, 246, 354, 444, 534, 642, 723, 804]],
    [328, [84, 165, 246, 354, 444, 534, 804]],
    [420, [84, 165, 246, 399, 489]],
    [448, [624, 714, 804]],
    [508, [84, 165, 246]],
    [536, [714, 804]],
    [600, [84, 165, 246]],
    [652, [804]],
    [772, [309, 399, 489, 579]],
    [868, [201, 282, 363, 444, 525, 606, 687]],
    [948, [201, 282, 363, 444, 525, 606, 687]],
]
WIDTH = 848

def strip(top, pid):
    s = observer.screen.read_region(x=15, y=top*3//4, w=636, h=3, sampling="native")
    f, box, im = s["frame"], s["physicalRegion"], s["image"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or f["width"] != 2560 or f["height"] != 1440:
        return job.fail(code="STASH_PROFILE", message="Expected 2560x1440 Steam foreground")
    if pid and fg["processId"] != pid:
        return job.fail(code="STASH_PROCESS", message="Foreground changed during sweep")
    if s["sampling"] != "native" or box["left"] != 20 or box["top"] != top or box["width"] != WIDTH or box["height"] != 4:
        return job.fail(code="STASH_REGION", message="Unexpected native strip")
    if im["encoding"] != "rgb24-packed" or im["width"] != WIDTH or im["height"] != 4 or len(im["pixels"]) != WIDTH*4:
        return job.fail(code="STASH_PIXELS", message="Invalid strip pixels")
    return fg["processId"], f["capturedAt"], im["pixels"]

def heading(pixels):
    hits = 0
    for x in range(304, 580, 2):
        p = pixels[x-20]
        if p//65536 > 185 and p//65536 - p%256 > 22:
            hits += 1
    return hits >= 95

def edges(pixels, start, pitch, count):
    hits = 0
    for x in range(start, start+pitch*count, pitch):
        total, shadow = 0, 0
        for i in range(4):
            total += pixels[i*WIDTH+x-20]//65536
            shadow += pixels[i*WIDTH+x-21]//65536
        if total >= 4*60 and total-shadow > 4*32:
            hits += 1
    return hits

def grid_edges(pixels, start, count, rim=False):
    # Both item tints preserve the green step between the rail and its shadow.
    found = 0
    for x in range(start-20, start-20+70*count, 70):
        hits = 0
        for i in range(x, WIDTH*4, WIDTH):
            g = pixels[i]//256%256
            if g < 43 or pixels[i]//65536 <= g+4 or g-pixels[i-1]//256%256 <= 32:
                continue
            if rim:
                # Final edge at x=862, followed by a black gap and orange frame.
                gap, frame = pixels[i+1], pixels[i+2]
                if max(gap//65536, gap//256%256, gap%256) > 12:
                    continue
                if frame//65536 < 96 or frame//256%256 < 38 or frame//65536 < 2*(frame//256%256) or frame%256 > 16:
                    continue
            hits += 1
        if hits >= 3:
            found += 1
    return found

def currency_frame(pixels):
    # Seven separate flexible-slot top borders, each followed by a shadow.
    for x in range(201, 688, 81):
        if pixels[x-20]//65536 < 145 or pixels[2*WIDTH+x-20]//65536 > 35:
            return False
    return True

def currency_slot(pixels, x):
    lit, blue, visible = 0, 0, 0
    for y in range(4):
        for dx in range(-31, -7):
            p = pixels[y*WIDTH+x-20+dx]
            r, g, b = p//65536, p//256%256, p%256
            if r+g+b > 45:
                visible += 1
            if r+g+b > 450:
                lit += 1
            if b-r > 38:
                blue += 1
    if lit >= 5 and blue >= 8:
        return "OCCUPIED"
    if not lit and blue < 60 and visible >= 72:
        return "EMPTY"
    return "UNKNOWN"

def slot(pixels, x, half):
    lit, colour, mid = 0, 0, 0
    for y in range(4):
        for dx in range(-half, half, 2):
            p = pixels[y*WIDTH+x-20+dx]
            r, g, b = p//65536, p//256%256, p%256
            if r+g+b > 150:
                lit += 1
            if r+g+b > 50:
                mid += 1
            if abs(r-b) > 22 or abs(g-b) > 22:
                colour += 1
    if not lit and not colour and 2*half <= mid and mid < 4*half:
        return "EMPTY"
    if colour >= half or (colour >= 4 and lit >= half):
        return "OCCUPIED"
    return "UNKNOWN"

def main(ctx):
    layout = ctx.inputs["layout"]
    pid, stamp, title = strip(88, 0)
    if not heading(title):
        return job.fail(code="STASH_HEADER", message="Open the keyboard stash and clear overlays")
    times, cells = [stamp], []
    currency = layout == "CURRENCY"
    gems = layout in ["GEMS_FIRST_ROW", "GEMS_VISIBLE"]
    quad = layout in ["QUAD_TOP", "QUAD_BOTTOM"]
    start = 12 if layout == "QUAD_BOTTOM" else 0
    if currency:
        _, stamp, frame = strip(832, pid)
        times.append(stamp)
        if not currency_frame(frame):
            return job.fail(code="STASH_CURRENCY", message="Currency slots not found")
        rows = CURRENCY
    elif gems:
        # A new level group starts every 107 px when each fits on one row.
        # The parent checks the item count against the tab's capacity footer.
        rows = [(322+107*r, range(72, 840, 64)) for r in range(7 if layout == "GEMS_VISIBLE" else 1)]
    elif quad:
        rows = [(186+35*r, range(40, 880, 35)) for r in range(start, start+12)]
    else:
        rows = [(203+70*r, range(58, 898, 70)) for r in range(12)]
    shared_peak, extra_peak = 0, 0
    for row, pair in enumerate(rows):
        y, xs = pair
        fixed = currency and row < 9
        top = (y-16 if fixed else y-2)//4*4
        _, stamp, pixels = strip(top, pid)
        times.append(stamp)
        if gems and edges(pixels, 103, 64, 11) < 9:
            if layout == "GEMS_VISIBLE" and row > 0:
                break
            return job.fail(code="STASH_GEMS", message="First gem row not visible")
        if not gems and not currency:
            shared = grid_edges(pixels, 92, 11)
            extra = grid_edges(pixels, 57, 12)
            # A two-wide item may hide either parity of divider. Require the
            # full pitch signature within each half and 15 rails in every row.
            shared_peak, extra_peak = max(shared_peak, shared), max(extra_peak, extra)
            outer = grid_edges(pixels, 862, 1, rim=True) if quad else 0
            if (shared+extra+outer < 15 if quad else shared < 7 or extra > 5):
                return job.fail(code="STASH_GRID", message="Grid spacing not verified")
        for col, x in enumerate(xs):
            state = currency_slot(pixels, x) if fixed else slot(pixels, x, 14 if quad else 28)
            cells.append({"row": start+row+1, "column": col+1, "x": x, "y": y, "state": state})
    if quad and (shared_peak < 7 or extra_peak < 8):
        return job.fail(code="STASH_GRID", message="Quad pitch not verified")
    return {"processId": pid, "times": times, "source": "resident-wgc", "cells": cells}
