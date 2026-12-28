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

def read_strips(boxes, expected):
    s = observer.screen.read_regions(regions=boxes, sampling="native")
    f, regions = s["frame"], s["regions"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"]:
        return job.fail(code="STASH_PROCESS", message="Expected Steam foreground")
    if (f["width"], f["height"]) != (2560, 1440) or s["sampling"] != "native":
        return job.fail(code="STASH_PROFILE", message="Expected native 2560x1440")
    if len(regions) != len(expected):
        return job.fail(code="STASH_REGION", message="Incomplete strip batch")
    strips = []
    for (left, top, width, height), region in zip(expected, regions):
        box, im = region["physicalRegion"], region["image"]
        if (box["left"], box["top"], box["width"], box["height"]) != (left, top, width, height):
            return job.fail(code="STASH_REGION", message="Unexpected native strip")
        if im["encoding"] != "rgb24-packed" or im["width"] != width or im["height"] != height or len(im["pixels"]) != width*height:
            return job.fail(code="STASH_PIXELS", message="Invalid strip pixels")
        strips.append(im["pixels"])
    return fg["processId"], f["capturedAt"], strips

def read_rows(tops, height, width, gem_dividers):
    boxes = [{"x": 15, "y": top*3//4, "w": width*3//4, "h": height*3//4} for top in tops]
    expected = [(20, top, width, height) for top in tops]
    if gem_dividers:
        for left in [x-3 for x in gem_dividers] + [832]:
            boxes.append({"x": left*3//4, "y": 189, "w": 3, "h": 558})
            expected.append((left, 252, 4, 744))
    return read_strips(boxes, expected)

def gem_extent(strip, center, bevel=False):
    # Each divider must begin and end at the independently
    # measured boundaries, even if a small shift would still hit the art.
    if bevel and (center-31 < 255 or center+32 > 995):
        return False
    start = center-31 if bevel else center-30
    edge = 0
    for y in range(max(255, start), min(996, center+33)):
        k = (y-252)*4+3
        red = strip[k]//65536
        contrast = red-strip[k-1]//65536
        lit = red > 60 and contrast > 36
        if bevel:
            if y == center-30:
                edge = contrast
            if y in (center-29, center-28) and contrast <= 2*edge:
                return False
            if lit != (center-30 <= y and y <= center+30):
                return False
            continue
        if y == center+31 and center > 284 and y < 995:
            continue
        if lit != (center-29 <= y and y <= center+31):
            return False
    return True

def rail_lit(pixel):
    return pixel//65536 >= 60 and pixel//256%256 >= 50

def isolated_tip(rows, direction, rail):
    # An endpoint needs eight consecutive rows before a decoration gap.
    # A detached one-column pixel cannot be that endpoint. For a near
    # gap also require an independently solid two-column shoulder.
    i = 0 if direction == 1 else len(rows)-1
    distance = (rows[i+direction][0]-rows[i][0])*direction
    if rows[i][1] or distance <= 1:
        return False
    if distance > 17:
        return True
    start = rows[i+direction][0]
    if len(rows) < 9:
        return False
    outer, inner = True, True
    for k in range(8):
        y, both = rows[i+(k+1)*direction]
        if y != start+k*direction:
            return False
        offset = (y-252)*4
        outer = outer and both
        inner = inner and rail_lit(rail[offset+1]) and rail_lit(rail[offset+2])
    if outer:
        return True
    # A bevel may interrupt the outer column. The same inner pair must
    # support all eight rows and must not itself extend into the gap.
    if not inner:
        return False
    for y in range(rows[i][0], start, direction):
        if rail_lit(rail[(y-252)*4+1]):
            return False
    return True

def gem_scroll(rail):
    # The thumb's height depends on the entire list. Both ends must be
    # solid. Allow only a small interruption inside its decorated body.
    lit_rows = []
    for y in range(257, 996):
        i = (y-252)*4+2
        a, b = rail[i], rail[i+1]
        left, right = rail_lit(a), rail_lit(b)
        if left or right:
            lit_rows.append((y, left and right))
    if len(lit_rows) < 2:
        return "OTHER", []
    # Trim at most one tip. A second gap still fails the endpoint checks.
    if isolated_tip(lit_rows, 1, rail):
        lit_rows = lit_rows[1:]
    elif isolated_tip(lit_rows, -1, rail):
        lit_rows = lit_rows[:-1]
    first, last, lit, gap = lit_rows[0][0], 0, len(lit_rows), 0
    for y, _ in lit_rows:
        if last and y != last+1:
            if last-first < 7 or y-last > 17:
                return "OTHER", []
            gap = y
        last = y
    height = last-first+1
    if height < 60 or height >= 739 or height-lit > 20 or last-gap < 7:
        return "OTHER", []
    stop = "TOP" if first == 257 else "BOTTOM" if last == 995 else "MIDDLE"
    return stop, [first, last]

def cross_code(horizontal, vertical, ix, iy, taps):
    # Same bit order as the offline prototype builder. Ignore blue and
    # red slot backgrounds. Keep colour only at ten representative taps.
    mask, colour = 0, 0
    for i in range(30):
        pixel = horizontal[ix+taps[i]] if i < 15 else vertical[iy+2*taps[i-15]]
        r, g, b = pixel//65536, pixel//256%256, pixel%256
        if g >= 25 or max(r, b) > 102 or min(r, b) > 28 or max(r, b) < 48:
            mask |= 1 << i
            if i%3 == 1:
                code = 1 if r > b+15 else 2 if b > r+15 else 3 if r+2*g+b >= 320 else 0
                colour |= code << (2*(i//3))
    return mask | (colour << 30)

# A 12-cell full-height centre line is two pixels wide. Spend the
# same area on four cropped lines when the nonempty spans fit.
def column_spans(cells, size):
    spans = {}
    for slot in cells:
        if slot["state"] != "EMPTY":
            col, row = slot["column"]-1, slot["row"]-1
            spans[col] = (spans[col][0] if col in spans else row, row+1)
    extent = 0
    for first, end in spans.values():
        extent += end-first
    if size == 12 and len(spans) <= 8 and extent <= 36:
        return spans
    return {}

def column_batch(lines, pid, previous):
    boxes, expected = [], []
    for x, top, height in lines:
        # Each one-unit reference column maps to two native pixels.
        xref = x*3//4
        boxes.append({"x": xref, "w": 1, "y": top*3//4, "h": height*3//4})
        expected.append((xref*4//3, top, 2, height))
    next_pid, stamp, pixels = read_strips(boxes, expected)
    if next_pid != pid:
        return job.fail(code="STASH_PROCESS", message="Profile PID changed")
    if not stamp.endswith("Z") or stamp[:-1] <= previous[:-1]:
        return job.fail(code="STASH_STALE", message="Stale profile batch")
    columns = [(lines[i][0]-expected[i][0], strip) for i, strip in enumerate(pixels)]
    return stamp, columns

def detail_code(lines, offset):
    shape, bright = 0, 0
    bit = 1
    for dx, pixels in lines:
        for dy in [7, 12, 17, 23, 28, 33, 38, 43, 48, 54, 59, 64]:
            p = pixels[2*(offset+dy)+dx]
            r, g, b = p//65536, p//256%256, p%256
            if g >= 25 or max(r, b) > 102 or min(r, b) > 28 or max(r, b) < 48:
                shape |= bit
                if r+2*g+b > 480:
                    bright |= bit
            bit <<= 1
    return [shape, bright]

def profiles(cells, horizontal, tops, xs, start, pid, stamp):
    size = len(xs)
    pitch = 840//size
    taps = range(4, 33, 2) if size == 24 else [7, 11, 15, 19, 23, 27, 31, 36, 40, 44, 48, 52, 56, 60, 64]
    codes = [-1 if slot["state"] == "EMPTY" else -2 for slot in cells]
    if not any([slot["state"] == "OCCUPIED" for slot in cells]):
        return codes, [], []
    spans = column_spans(cells, size)
    details = [[] for _ in cells] if spans else []
    lines, columns, times = [], [], []
    if spans:
        for col, (first, end) in spans.items():
            # Round inwards by at most two pixels. First and last taps
            # are at least six pixels inside each cell.
            top = (168+first*pitch+3)//4*4
            bottom = (168+end*pitch)//4*4
            for x in [13, 24, 36, 52]:
                lines.append((22+col*pitch+x, top, bottom-top))
    else:
        lines = [(x, 168+start*pitch, 12*pitch) for x in xs]
    step = 16 if spans else 12
    for first in range(0, len(lines), step):
        stamp, batch = column_batch(lines[first:first+step], pid, stamp)
        times.append(stamp)
        columns.extend(batch)
    for j, col in enumerate(spans.keys() if spans else range(size)):
        center = 4*j+2 if spans else j
        dx, column = columns[center]
        for row in range(12):
            i = row*size+col
            # Low-chroma art can hide the slot background. Keep shape
            # information independent from the UNKNOWN occupancy state.
            if cells[i]["state"] == "EMPTY":
                continue
            top = 168+(start+row)*pitch
            dy = min(top+pitch//2+1-tops[row], 3)
            ix, offset = dy*WIDTH+2+col*pitch, top-lines[center][1]
            codes[i] = cross_code(horizontal[row], column, ix, 2*offset+dx, taps)
            if spans:
                details[i] = detail_code(columns[4*j:4*j+4], offset)
    return codes, times, details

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
    viewport = ctx.inputs.get("gemViewport")
    quad = layout in ["QUAD_TOP", "QUAD_BOTTOM"]
    start = 12 if layout == "QUAD_BOTTOM" else 0
    if currency:
        rows = CURRENCY
    elif viewport:
        for i in range(1, len(viewport)):
            if viewport[i]-viewport[i-1] not in [63, 64, 65, 106, 107, 108]:
                return job.fail(code="STASH_GEMS", message="Invalid viewport pitch")
        rows = [(y, range(72, 840, 64)) for y in viewport]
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
    if visible and not viewport:
        tops.extend([(y-43-2)//4*4 for y, _ in rows[1:]])
    # Reserve one region for the scroll thumb. When the viewport leaves
    # room, sample two more independent dividers in the same native frame.
    dividers = []
    if viewport:
        dividers = [231, 423, 615]
        if len(tops)+5+1 <= 16:
            dividers.extend([103, 487])
    pid, stamp, strips = read_rows(tops, 4, 784 if visible else WIDTH, dividers)
    if not stamp.endswith("Z"):
        return job.fail(code="STASH_STALE", message="Invalid batch time")
    if not heading(strips[0]):
        return job.fail(code="STASH_HEADER", message="Open the keyboard stash and clear overlays")
    if currency and not currency_frame(strips[1]):
        return job.fail(code="STASH_CURRENCY", message="Currency slots not found")
    cells, continuation = [], 0
    compact = ctx.inputs.get("compact")
    codes = {"EMPTY":"E","OCCUPIED":"O","UNKNOWN":"U"}
    for row, pair in enumerate(rows):
        y, xs = pair
        fixed = currency and row < 9
        pixels = strips[row+offset]
        if viewport:
            horizontal = edges(pixels, 103, 64, 11)
            # Preserve the original quorum. Two local bevels require a
            # majority of complete bands, never a union of partial strips.
            witnesses = [x for i, x in enumerate(dividers) if gem_extent(strips[len(tops)+i], y)]
            primary = [x for x in witnesses if x in dividers[:3]]
            bevels = []
            if witnesses and len(primary) < 2 and len(witnesses) < 3:
                bevels = [x for i, x in enumerate(dividers) if x not in witnesses and gem_extent(strips[len(tops)+i], y, bevel=True)]
            if horizontal < 9 or (len(primary) < 2 and len(witnesses) < 3 and len(bevels) < 2):
                return job.fail(code="STASH_GEMS", message="Gem row moved or missing row=%d center=%d horizontal=%d/11 matchedX=%s sampledX=%s bevelX=%s" % (row+1, y, horizontal, witnesses, dividers, bevels))
        elif gems:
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
            if compact:
                cells.append(codes[state])
                continue
            cells.append({"row": start+row+1, "column": col+1, "x": x, "y": y, "state": state})
    if compact:
        return dict(processId=pid, times=[stamp], source="resident-wgc", layout=layout,
                    xs=rows[0][1], ys=[row[0] for row in rows], states="".join(cells))
    result = {"processId": pid, "times": [stamp], "source": "resident-wgc", "cells": cells}
    if viewport:
        result["gemScroll"], result["gemThumb"] = gem_scroll(strips[-1])
    if ctx.inputs.get("profiles"):
        codes, times, details = profiles(cells, strips[offset:], tops[offset:], rows[0][1], start, pid, stamp)
        result.update(profiles=codes, profileTimes=times)
        if details:
            result["details"] = details
    if continuation:
        result["gemContinuationRow"] = continuation
    return result
