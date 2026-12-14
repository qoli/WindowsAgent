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

def read_rows(tops, height, width):
    boxes = [{"x": 15, "y": top*3//4, "w": width*3//4, "h": height*3//4} for top in tops]
    s = observer.screen.read_regions(regions=boxes, sampling="native")
    f, regions = s["frame"], s["regions"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"]:
        return job.fail(code="STASH_PROCESS", message="Expected Steam foreground")
    if (f["width"], f["height"]) != (2560, 1440) or s["sampling"] != "native":
        return job.fail(code="STASH_PROFILE", message="Expected native 2560x1440")
    if len(regions) != len(tops):
        return job.fail(code="STASH_REGION", message="Incomplete row batch")
    strips = []
    for top, region in zip(tops, regions):
        box, im = region["physicalRegion"], region["image"]
        if (box["left"], box["top"], box["width"], box["height"]) != (20, top, width, height):
            return job.fail(code="STASH_REGION", message="Unexpected native strip")
        if im["encoding"] != "rgb24-packed" or im["width"] != width or im["height"] != height or len(im["pixels"]) != width*height:
            return job.fail(code="STASH_PIXELS", message="Invalid strip pixels")
        strips.append(im["pixels"])
    return fg["processId"], f["capturedAt"], strips

def heading(pixels):
    hits = 0
    for x in range(304, 580, 2):
        p = pixels[x-20]
        if p//65536 > 185 and p//65536 - p%256 > 22:
            hits += 1
    return hits >= 95

def edges(pixels, start, pitch, count):
    hits = 0
    width = len(pixels)//4
    for x in range(start, start+pitch*count, pitch):
        total, shadow = 0, 0
        for i in range(4):
            total += pixels[i*width+x-20]//65536
            shadow += pixels[i*width+x-21]//65536
        if total >= 4*60 and total-shadow > 4*32:
            hits += 1
    return hits

def grid_boundary(pixels):
    # The tab colour changes. The gold edge at x=862 and its black gutter
    # at x=863 stay outside the item art, including on a packed quad tab.
    hits = 0
    for i in range(862-20, WIDTH*4, WIDTH):
        edge, gap = pixels[i], pixels[i+1]
        g = edge//256%256
        if g >= 43 and edge//65536 > g+4 and max(gap//65536, gap//256%256, gap%256) <= 12:
            hits += 1
    return hits >= 3

def grid_rows(size, start):
    # First playable x=23. Keep the native centres in the input schemas.
    pitch = 840//size
    xs = [23+pitch//2+i*pitch for i in range(size)]
    return [(168+(pitch+1)//2+i*pitch, xs) for i in range(start, start+12)]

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
    width = len(pixels)//4
    for y in range(4):
        for dx in range(-half, half, 2):
            p = pixels[y*width+x-20+dx]
            r, g, b = p//65536, p//256%256, p%256
            if r+g+b > 150:
                lit += 1
            if r+g+b > 50:
                mid += 1
            if abs(r-b) > 22 or abs(g-b) > 22:
                colour += 1
        # Neither count can decrease. An empty decision still needs all rows.
        if colour >= half or (colour >= 4 and lit >= half):
            return "OCCUPIED"
    if not lit and not colour and 2*half <= mid and mid < 4*half:
        return "EMPTY"
    return "UNKNOWN"

def main(ctx):
    layout = ctx.inputs["layout"]
    currency = layout == "CURRENCY"
    gems = layout in ["GEMS_FIRST_ROW", "GEMS_VISIBLE"]
    quad = layout in ["QUAD_TOP", "QUAD_BOTTOM"]
    start = 12 if layout == "QUAD_BOTTOM" else 0
    if currency:
        rows = CURRENCY
    elif gems:
        rows = [(322+107*r, range(72, 840, 64)) for r in range(7 if layout == "GEMS_VISIBLE" else 1)]
    else:
        rows = grid_rows(24 if quad else 12, start)
    # The layout fixes all row positions before sampling, including the
    # candidate gem groups below the last visible group.
    tops = [88, 832] if currency else [88]
    offset = len(tops)
    for i, pair in enumerate(rows):
        tops.append((pair[0]-(16 if currency and i < 9 else 2))//4*4)
    # One wrap replaces a 107 px group step with a 64 px row step. Read
    # both paths in the same frame. The last gem sample is at x=802.
    visible = layout == "GEMS_VISIBLE"
    if visible:
        tops.extend([(y-43-2)//4*4 for y, _ in rows[1:]])
    pid, stamp, strips = read_rows(tops, 4, 784 if visible else WIDTH)
    if not stamp.endswith("Z"):
        return job.fail(code="STASH_STALE", message="Invalid batch time")
    if not heading(strips[0]):
        return job.fail(code="STASH_HEADER", message="Open the keyboard stash and clear overlays")
    if currency and not currency_frame(strips[1]):
        return job.fail(code="STASH_CURRENCY", message="Currency slots not found")
    cells, continuation = [], 0
    for row, pair in enumerate(rows):
        y, xs = pair
        fixed = currency and row < 9
        pixels = strips[row+offset]
        if gems:
            normal = edges(pixels, 103, 64, 11) >= 9
            if row == 0 and not normal:
                return job.fail(code="STASH_GEMS", message="First gem row not visible")
            if row and (continuation or all([s["state"] == "OCCUPIED" for s in cells[-12:]])):
                shifted = strips[offset+len(rows)+row-1]
                has_shifted = edges(shifted, 103, 64, 11) >= 9
                if normal and (continuation or has_shifted):
                    return job.fail(code="STASH_GEMS_AMBIGUOUS", message="Conflicting gem row dividers")
                if has_shifted:
                    continuation = continuation or row+1
                    pixels, y = shifted, y-43
                elif not normal:
                    break
            elif not normal:
                break
        if not gems and not currency and not grid_boundary(pixels):
            return job.fail(code="STASH_GRID", message="Missing grid boundary on %s row %d" % (layout, start+row+1))
        for col, x in enumerate(xs):
            state = currency_slot(pixels, x) if fixed else slot(pixels, x, 14 if quad else 28)
            cells.append({"row": start+row+1, "column": col+1, "x": x, "y": y, "state": state})
    result = {"processId": pid, "times": [stamp], "source": "resident-wgc", "cells": cells}
    if continuation:
        result["gemContinuationRow"] = continuation
    return result
