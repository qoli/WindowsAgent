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

def read_rows(tops, height, width, viewport):
    boxes = [{"x": 15, "y": top*3//4, "w": width*3//4, "h": height*3//4} for top in tops]
    expected = [(20, top, width, height) for top in tops]
    if viewport:
        for left in [44,68,96,832]:
            boxes.append({"x": left*3//4, "y": 189, "w": 3, "h": 558})
            expected.append((left, 252, 4, 744))
    return read_strips(boxes, expected)

# Gem groups fill from the left. Sample two interior patches of the
# leading item and its artwork. A group label has no item backing.
def gem_backing(strip, offset):
    hits = 0
    for p in strip[offset:offset+4]:
        r, g, b = p//65536, p//256%256, p%256
        if b-max(r,g) >= 38 or (g < 32 and r-max(g,b) >= 38):
            hits += 1
    return hits >= 3

def gem_centres(left, art, right):
    # Only the ends of the coloured backing are exposed consistently.
    # Artwork may obscure either side in the middle.
    a, b, filled = [], [], []
    for k in range(0, 744*4, 4):
        a.append(gem_backing(left, k))
        b.append(gem_backing(right, k))
        filled.append(a[-1] or b[-1])
    rows, next_free = [], 3
    for start in range(3, 684):
        # Never pair a patch inside a proven item with the next group's
        # backing. A clipped group can still expose its lower/upper corner.
        if start < next_free:
            continue
        if filled[start-1] or not all(filled[start:start+6]) or len([v for v in a[start:start+9] if v]) < 5:
            continue
        for height in [61, 60]:
            end = start+height
            if end > 744 or (height == 60 and (start == 3 or end == 744)):
                continue
            if (end < 744 and filled[end]) or not all(filled[end-5:end]) or len([v for v in b[end-9:end] if v]) < 5:
                continue
            center = start+29
            body = [p//256%256 for p in art[(center-18)*4:(center+19)*4:2]]
            if max(body)-min(body) < 40 or max(body) < 75:
                return []
            if rows and center+252-rows[-1] not in [63,64,65,106,107,108]:
                return []
            rows.append(center+252)
            next_free = end
            break
    # Reject unmatched backing inside the visible area. Only clipped
    # fragments at the very top and bottom can lie outside complete rows.
    if rows:
        for center in rows:
            start = center-252-29
            for i in range(start, start+61):
                filled[i] = False
        run = 0
        for i in range(63, 684):
            run = run+1 if filled[i] else 0
            if run >= 6:
                return []
    return rows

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

def gem_controls(strip, left, width):
    # The four category icons stay visible even between level groups.
    for x in [84,285,484,684]:
        hits = 0
        for y in range(4):
            i = y*width+x-left
            for p in strip[i-7:i+7]:
                if p//65536 > 170 and p//256%256 > 145 and p%256 > 90:
                    hits += 1
        if hits < 34:
            return False
    return True

def gem_content(strip):
    # Legacy views can wrap. Only count known slot contents to locate
    # a visible row. An unresolved cell remains unknown in the output.
    hits = 0
    width = len(strip)//4
    for x in range(72,840,64):
        # Ignore the text between groups: an item has a textured icon
        # or a saturated backing, while an empty socket is dark.
        start = width+x-20
        patch = strip[start-24:start+24:2]
        reds = [p//65536 for p in patch]
        if max(reds) < 45 or max(reds)-min(reds) > 60 or len([p for p in patch if p%256-p//65536 > 38]) >= 8:
            if slot(strip,x,28) != "UNKNOWN":
                hits += 1
    return hits >= 8

def grid_rows(size, start):
    # First playable x=23. Keep the native centres in the input schemas.
    pitch = 840//size
    xs = [23+pitch//2+i*pitch for i in range(size)]
    return [(168+(pitch+1)//2+i*pitch, xs) for i in range(start, start+12)]

def currency_art(pixels, left, stride, start):
    # Three blue transmutation masks followed by gold, red and bronze art.
    # Inspect only the interiors. No quantity or ownership is inferred.
    for x in [62,143,224,332,422,512,620]:
        hits, low, high = 0, 255, 0
        for dy in range(4):
            i = start+dy*stride+left+x
            for p in pixels[i-12:i+12]:
                green = p//256%256
                low, high = min(low, green), max(high, green)
                colour = p%256-p//65536
                if (colour if x < 300 or x == 512 else -colour) >= 10:
                    hits += 1
        if hits < (28 if x == 512 else 60) or (x < 300 and high-low < 24):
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

# One bounded band of aligned native strips. Vote only on the central 6x6 patches.
def patch_band(q):
    layout, start = q["patchLayout"], q["startRow"]
    if layout == "BACKPACK":
        xs = [1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
        ys = [823,893,963,1033,1103]
        left = 1692
    elif layout == "SIDE_BAG":
        xs = [1579+70*i for i in range(12)]
        ys = [917+70*i for i in range(5)]
        left = 1540
    else:
        pitch = 35 if layout == "QUAD" else 70
        xs = [23+pitch//2+i*pitch for i in range(840//pitch)]
        ys = [(215 if layout == "SHOP" else 168)+(pitch+1)//2+i*pitch for i in range(len(xs))]
        left = 20
    if start not in [0,6,12,18] or start >= len(ys):
        job.fail(code="PATCH_RANGE",message="Invalid band")
    rows = ys[start:start+6]
    if start % 6:
        job.fail(code="PATCH_START",message="Misaligned band")
    expected = [(left,(y-3)//4*4,848,12) for y in rows]
    boxes = [dict(x=x*3//4,y=y*3//4,w=636,h=9) for x,y,_,_ in expected]
    pid, stamp, strips = read_strips(boxes,expected)
    states, confidence = [], []
    for (_,top,_,_),y,pixels in zip(expected,rows,strips):
        for x in xs:
            colour,black = 0,0
            for j in range(y-top-3,y-top+3):
                k = j*848+x-left-3
                for v in pixels[k:k+6]:
                    r,g,b = v//65536,v//256%256,v%256
                    if max(r,g,b)-min(r,g,b) >= 24 or r+g+b >= 190:
                        colour += 1
                    elif max(r,g,b) <= 32 and r+g+b >= 12:
                        black += 1
            states.append("O" if colour >= 26 else "E" if black >= 33 and not colour else "U")
            confidence.append(max(colour,black))
    return dict(processId=pid,source="resident-wgc",times=[stamp],patchLayout=layout,
                startRow=start,states="".join(states),votes=confidence)

def main(ctx):
    if "patchLayout" in ctx.inputs:
        return patch_band(ctx.inputs)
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
    tops = [88, 236] if currency else [88]
    if gems and not viewport:
        tops.append(212)
    offset = len(tops)
    for i, pair in enumerate(rows):
        tops.append((pair[0]-(16 if currency and i < 9 else 2))//4*4)
    # One wrap replaces a 107 px group step with a 64 px row step. Read
    # both paths in the same frame. The last gem sample is at x=802.
    visible = layout == "GEMS_VISIBLE"
    if visible and not viewport:
        tops.extend([(y-43-2)//4*4 for y, _ in rows[1:]])
    pid, stamp, strips = read_rows(tops, 4, 784 if visible else WIDTH, viewport)
    if not stamp.endswith("Z"):
        return job.fail(code="STASH_STALE", message="Invalid batch time")
    if not heading(strips[0]):
        return job.fail(code="STASH_HEADER", message="Open the keyboard stash and clear overlays")
    if currency and not currency_art(strips[1], 2, WIDTH, 0):
        return job.fail(code="STASH_CURRENCY", message="Currency slots not found")
    if gems and not viewport and not gem_controls(strips[1], 20, 784 if visible else WIDTH):
        return job.fail(code="STASH_GEMS", message="Missing gem category icons")
    if viewport:
        measured = gem_centres(strips[-4], strips[-3], strips[-2])
        if measured != viewport:
            return job.fail(code="STASH_GEMS", message="Gem rows changed expected=%s measured=%s" % (viewport, measured))
    cells, continuation = [], 0
    compact = ctx.inputs.get("compact")
    codes = {"EMPTY":"E","OCCUPIED":"O","UNKNOWN":"U"}
    for row, pair in enumerate(rows):
        y, xs = pair
        fixed = currency and row < 9
        pixels = strips[row+offset]
        if gems and not viewport:
            normal = gem_content(pixels)
            if row == 0 and not normal:
                return job.fail(code="STASH_GEMS", message="First gem row not visible")
            if row and (continuation or all([s["state"] == "OCCUPIED" for s in cells[-12:]])):
                shifted = strips[offset+len(rows)+row-1]
                has_shifted = gem_content(shifted)
                if normal and (continuation or has_shifted):
                    return job.fail(code="STASH_GEMS_AMBIGUOUS", message="Conflicting gem row contents")
                if has_shifted:
                    continuation = continuation or row+1
                    pixels, y = shifted, y-43
                elif not normal:
                    break
            elif not normal:
                break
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
