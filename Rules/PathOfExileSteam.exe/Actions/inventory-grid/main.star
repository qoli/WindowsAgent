# Offsets from the left of each 848-pixel strip.
CENTERS = [39, 109, 179, 250, 320, 390, 460, 530, 601, 671, 741, 811]

def strip(left, top, height):
    s = observer.screen.read_region(x=left*3//4, y=top*3//4, w=636, h=height*3//4, sampling="native")
    return validate(s["frame"], s["sampling"], s, left, top, height)

def validate(f, sampling, part, left, top, height):
    im, box = part["image"], part["physicalRegion"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or f["width"] != 2560 or f["height"] != 1440:
        return job.fail(code="INVENTORY_PROFILE", message="Expected 2560x1440 Steam foreground")
    if sampling != "native" or box["left"] != left or box["top"] != top or box["width"] != 848 or box["height"] != height:
        return job.fail(code="INVENTORY_REGION", message="Unexpected native strip")
    if im["encoding"] != "rgb24-packed" or im["width"] != 848 or im["height"] != height or len(im["pixels"]) != 848*height:
        return job.fail(code="INVENTORY_PIXELS", message="Invalid strip pixels")
    return fg["processId"], f["capturedAt"], im["pixels"]

def rail(pixels):
    for y in range(12):
        hits = 0
        for x in CENTERS:
            red, blue, below = 0, 0, 0
            for dx in range(-25, 25, 2):
                i = y*848 + x + dx
                red += pixels[i] // 65536
                blue += pixels[i] % 256
                below += pixels[i+1696] // 65536
            if 55*25 < red and red < 175*25 and red - blue > 10*25 and below < 25*25:
                hits += 1
        if hits == 12:
            return True
    return False

def blue_margins(pixels, x, offsets):
    # Wide glass bodies leave only a few pixels of the slot background.
    # Check both sides within the cell, outside the grid lines.
    for y in range(0, 12, 2):
        for dx in offsets:
            p = pixels[y*848 + x + dx]
            blue = p % 256
            if blue < 48 or blue - max(p // 65536, (p // 256) % 256) < 32:
                return False
    return True

def shaded_icon(pixels, x):
    # A dark helmet opening can mask the inner edge of a two-cell icon.
    # Require the outer blue background across all six scanlines.
    for y in range(0, 12, 2):
        for dx in [-32, -30, -28, -26]:
            v = pixels[y*848+x+dx]
            if v%256 < 48 or v%256-max(v//65536, v//256%256) < 32:
                return False
    return True

# A shaded icon may cover the inner edge of either half. Demand two
# uninterrupted outer margins across an independently supported pair.
def red_pair(pixels, left, right):
    for y in range(0,12,2):
        for d in [26,28,30,32]:
            for x in [left-d,right+d]:
                v = pixels[y*848+x]
                r = v//65536
                if r < 48 or r > 104 or r-max(v//256%256,v%256) < 32:
                    return False
    return True

def empty_texture(pixels, x):
    # Decimation can miss grooves at fractional column pitches. Check
    # the full native strip, including both recesses and the clear centre.
    dark, mid, left, right = 0, 0, 0, 0
    for y in range(12):
        base = 848*y+x
        lo, hi = False, False
        for dx in range(-30, 30):
            p = pixels[base+dx]
            r, g, b = p//65536, p//256%256, p%256
            total = r+g+b
            if total > 150 or max(r,g,b)-min(r,g,b) > 2:
                return False
            if total > 50:
                mid += 1
            elif abs(dx) <= 15:
                return False
            if total < 20:
                dark += 1
                if dx >= -27 and dx <= -18:
                    lo = True
                if dx >= 17 and dx <= 25:
                    hi = True
        if lo:
            left += 1
        if hi:
            right += 1
    return left >= 8 and right >= 8 and dark >= 4*4 and dark <= 4*38 and mid >= 4*100 and mid <= 4*158

def cell(pixels, x, right_occupied=False, paired=False, keyboard=False):
    dark, mid, lit, colour = 0, 0, 0, 0
    for y in range(0, 12, 2):
        for dx in range(-30, 30, 2):
            p = pixels[y*848 + x + dx]
            r, g, b = p // 65536, (p // 256) % 256, p % 256
            total = r + g + b
            if total < 20:
                dark += 1
            if total > 50:
                mid += 1
            if total > 150:
                lit += 1
            if abs(r-b) > 22 or abs(g-b) > 22:
                colour += 1
    if 4 <= dark and dark <= 38 and 100 <= mid and mid <= 158 and not lit and not colour:
        return "EMPTY","EMPTY",dark,mid,lit,colour
    if keyboard and 4 <= dark and dark <= 38 and mid > 158 and not lit and not colour and empty_texture(pixels, x):
        return "EMPTY","TEXTURE",dark,mid,lit,colour
    if mid >= 145 and dark <= 15 and (colour >= 60 or (colour >= 18 and lit >= 20)):
        return "OCCUPIED","COLOUR",dark,mid,lit,colour
    if (right_occupied and dark > 15 and dark <= 22 and mid >= 150 and
        colour >= 80 and lit >= 36 and shaded_icon(pixels, x)):
        return "OCCUPIED","SHADED",dark,mid,lit,colour
    if paired and mid >= 165 and dark <= 15 and colour >= 36:
        return "OCCUPIED","PAIR",dark,mid,lit,colour
    if mid == 180 and lit >= 150 and blue_margins(pixels, x, [-32, -30, 28, 30]):
        return "OCCUPIED","BLUE",dark,mid,lit,colour
    # Wide flask glass fills the inner margins. Require a fully lit strip.
    if lit == 180 and blue_margins(pixels, x, [-34, -33, 31, 32]):
        return "OCCUPIED","GLASS",dark,mid,lit,colour
    return "UNKNOWN","UNKNOWN",dark,mid,lit,colour

def probe():
    bounds = [("KEYBOARD", 1692, 1132), ("CONTROLLER", 1676, 1220)]
    refs = [{"x": x*3//4, "y": y*3//4, "w": 636, "h": 12} for _, x, y in bounds]
    batch = observer.screen.read_regions(regions=refs, sampling="native")
    if len(batch["regions"]) != 2:
        return job.fail(code="INVENTORY_REGION", message="Missing inventory rails")
    matches = []
    for (layout, x, y), part in zip(bounds, batch["regions"]):
        pid, stamp, pixels = validate(batch["frame"], batch["sampling"], part, x, y, 16)
        if rail(pixels):
            matches.append(layout)
    return {"processId": pid, "source": "resident-wgc", "capturedAt": stamp,
            "rail": matches[0] if len(matches) == 1 else ("AMBIGUOUS" if matches else "NONE")}

def time_key(stamp):
    # UTC RFC3339Nano uses variable precision. Compare equal instants equally.
    whole, dot, fraction = stamp[:-1].partition(".")
    if not stamp.endswith("Z") or len(whole) != 19 or (dot and (not fraction.isdigit() or len(fraction) > 9)):
        return job.fail(code="INVENTORY_TIME", message="Invalid UTC capture time")
    return whole + "." + (fraction + "000000000")[:9]

def check_start(args, pid, stamp):
    if pid != args.get("expectedProcessId", pid):
        return job.fail(code="INVENTORY_PROCESS", message="Unexpected foreground at the first inventory frame")
    first = time_key(stamp)
    if "after" in args and first <= time_key(args["after"]):
        return job.fail(code="INVENTORY_TIME", message="Inventory must postdate the preceding observation")
    return first

ROW_TOPS = [816, 888, 956, 1028, 1096]

def append_row(cells, row, keyboard=True, expected=None, diagnostics=None):
    line = [cell(row, x, keyboard=keyboard) for x in CENTERS]
    # Only independent, first-pass neighbours can corroborate a cell.
    for i, v in enumerate(line):
        if v[0] == "UNKNOWN" and i < 11 and line[i+1][0] == "OCCUPIED":
            v = cell(row, CENTERS[i], right_occupied=True)
        if keyboard and v[0] == "UNKNOWN":
            for j in [i-1,i+1]:
                if j >= 0 and j < 12 and line[j][0] == "OCCUPIED" and red_pair(row, CENTERS[min(i,j)], CENTERS[max(i,j)]):
                    v = cell(row, CENTERS[i], paired=True)
                    break
        # Compare only after the original neighbour decision. The tuple
        # carries its own counts, including any corroborated classification.
        index = len(cells)
        cells.append(v[0])
        if expected != None and len(diagnostics)<4 and v[0][0]!=expected[index]:
            diagnostics.append("R%dC%d@%d,%d:%s:%d/%d/%d/%d" % (
                index//12+1,i+1,1692+CENTERS[i],ROW_TOPS[index//12],v[1],v[2],v[3],v[4],v[5]))

def keyboard_frame(args):
    strips = [(1132, 16)] + [(top, 12) for top in ROW_TOPS]
    refs = [dict(x=1269, y=y*3//4, w=636, h=h*3//4) for y,h in strips]
    batch = observer.screen.read_regions(regions=refs, sampling="native")
    if len(batch["regions"]) != len(strips):
        return job.fail(code="INVENTORY_REGION", message="Incomplete inventory frame")
    cells, diagnostics = [], []
    expected = args.get("diagnoseAgainst")
    for (top, height), part in zip(strips, batch["regions"]):
        pid, stamp, pixels = validate(batch["frame"], batch["sampling"], part, 1692, top, height)
        if top == 1132:
            check_start(args, pid, stamp)
            if not rail(pixels):
                return job.fail(code="INVENTORY_RAIL", message="Open the selected inventory layout and clear overlays")
        else:
            append_row(cells, pixels, expected=expected, diagnostics=diagnostics)
    result = {"processId": pid, "source": "resident-wgc", "times": [stamp], "cells": cells}
    if diagnostics:
        result["diagnostics"] = diagnostics
    return result

def main(ctx):
    if ctx.inputs["layout"] == "KEYBOARD_FRAME":
        return keyboard_frame(ctx.inputs)
    if ctx.inputs["layout"] == "PROBE":
        result = probe()
        check_start(ctx.inputs, result["processId"], result["capturedAt"])
        return result
    pad = ctx.inputs["layout"] == "CONTROLLER"
    left, delta = (1676, 88) if pad else (1692, 0)
    pid, first, pixels = strip(left, 1132 + delta, 16)
    previous = check_start(ctx.inputs, pid, first)
    if not rail(pixels):
        return job.fail(code="INVENTORY_RAIL", message="Open the selected inventory layout and clear overlays")
    cells, stamps = [], [first]
    for top in ROW_TOPS:
        current, stamp, row = strip(left, top + delta, 12)
        if current != pid:
            return job.fail(code="INVENTORY_PROCESS", message="Foreground changed during inventory sweep")
        key = time_key(stamp)
        if key <= previous:
            return job.fail(code="INVENTORY_TIME", message="Inventory strips must advance in capture order")
        previous = key
        stamps.append(stamp)
        append_row(cells, row, keyboard=not pad)
    return {"processId": pid, "source": "resident-wgc", "times": stamps, "cells": cells}
