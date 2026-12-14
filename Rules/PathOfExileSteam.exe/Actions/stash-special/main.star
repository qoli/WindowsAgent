# Native row centres. Reserve whole logical positions, including the wide
# fragment sockets. One physical hover point per position is sufficient.
def spread(start, n):
    return range(start, start+90*n, 90)

def rows(ys, start, n):
    return [(y, spread(start, n)) for y in ys]

def slots(layout, section):
    if layout == "FRAGMENTS" and section == 1:
        return [
            (348, [364, 444, 525]), (392, [659]), (466, [149, 239, 445]),
            (555, [159, 409, 659]), (762, [112, 203, 363, 481, 570, 660, 777]),
            (896, [364, 444, 525]),
        ]
    if layout != "SOCKETABLES":
        return job.fail(code="STASH_SECTION", message="Invalid special section")
    if section == 1:
        upper = [(y, [85,166,247,364,445,526,643,724,805]) for y in [304,394,484,574]]
        return upper + [(664, [224,305,386,504,585,666]), (772, [85,175,265,355,625,715,805])] + rows([862,952], 85, 9)
    if section == 2:
        return [
            (304, spread(85, 9)), (394, list(spread(85, 6))+[670,760]),
            (493, spread(85, 9)), (583, spread(85, 7)), (673, spread(85, 9)),
            (763, spread(85, 4)), (862, spread(175, 7)), (952, list(spread(85, 7))+[805]),
        ]
    if section == 3:
        return rows([317,407,524], 130, 8) + rows([614,732], 175, 7) + rows([822], 220, 6) + rows([939], 310, 4)
    if section == 4:
        return rows([336], 130, 8) + rows([444], 220, 6) + rows([597,750], 175, 7) + rows([903], 355, 3)
    return rows([322,475], 310, 4) + rows([628], 445, 1) + rows([781,934], 310, 4)

def groups(layout, section):
    if layout == "WAYSTONES" and section == 1:
        return [(y, [84,178,271,365,459,552,646,739]) for y in [209,296]]
    if layout == "FRAGMENTS" and section in [2,3]:
        return [(294, [89,172,255,338,421,503,586,669,752] if section == 2 else [379,462])]
    return []

def read_rows(tops, height):
    boxes = [{"x": 15, "y": top*3//4, "w": 636, "h": height*3//4} for top in tops]
    s = observer.screen.read_regions(regions=boxes, sampling="native")
    f, regions = s["frame"], s["regions"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"]:
        return job.fail(code="SPECIAL_PROCESS", message="Expected Steam foreground")
    if (f["width"], f["height"]) != (2560, 1440) or s["sampling"] != "native":
        return job.fail(code="SPECIAL_PROFILE", message="Expected native 2560x1440")
    if len(regions) != len(tops):
        return job.fail(code="SPECIAL_REGION", message="Incomplete row batch")
    strips = []
    for top, region in zip(tops, regions):
        box, im = region["physicalRegion"], region["image"]
        if (box["left"], box["top"], box["width"], box["height"]) != (20, top, 848, height):
            return job.fail(code="SPECIAL_REGION", message="Unexpected native strip")
        if im["encoding"] != "rgb24-packed" or im["width"] != 848 or im["height"] != height or len(im["pixels"]) != 848*height:
            return job.fail(code="SPECIAL_PIXELS", message="Invalid strip pixels")
        strips.append(im["pixels"])
    return fg["processId"], f["capturedAt"], strips

def zero(pixels, x, y, small):
    # Accept only one closed zero, not a zero suffix or a missing number.
    rx, ry = (4, 6) if small else (5, 8)
    hits = []
    for dy in range(-ry, ry+1):
        center = (y+dy)*848+x-20
        row = []
        for dx in range(-12, 12):
            v = pixels[center+dx]
            if min(v//65536, v//256%256, v%256) >= 154:
                if dx < -rx or dx >= rx:
                    return False
                row.append(dx)
        if abs(dy) <= 2 and (len(row) < 3 or min(row) > -rx+1 or max(row) < rx-2 or 0 in row or -1 in row):
            return False
        hits.append(len(row))
    return min(hits[1:-1]) >= 3 and max(hits[:3]) >= 5 and max(hits[-3:]) >= 5

def fixed(pixels, x):
    # A metallic lip and inner shadow must still surround the slot.
    rail = [pixels[4*848+x-20+dx]//65536 for dx in range(-43, -32)]
    if max(rail)-min(rail) < 105 or min(rail) > 80:
        return "UNKNOWN"
    bright, dark, blue = 0, 0, 0
    for i in range(8):
        offset = i*848+x-20
        for p in pixels[offset-29:offset-5]:
            r, g, b = p//65536, p//256%256, p%256
            if r+g+b >= 450:
                bright += 1
            elif r+g+b > 30 and r+g+b < 395:
                dark += 1
            if b-r > 38:
                blue += 1
    if bright >= 5 and blue >= 8:
        return "OCCUPIED"
    if not bright and dark >= 175 and blue < 90:
        return "EMPTY"
    return "UNKNOWN"

def main(ctx):
    layout, section = ctx.inputs["layout"], ctx.inputs["section"]
    counters = groups(layout, section)
    measurements = counters or slots(layout, section)
    tops = [(pair[0]-(10 if counters else 18))//4*4 for pair in measurements]
    pid, stamp, strips = read_rows(tops, 24 if counters else 8)
    checked, candidates = 0, []
    for row, pair in enumerate(measurements):
        y, xs = pair
        top, pixels = tops[row], strips[row]
        for col, x in enumerate(xs):
            checked += 1
            if counters:
                state = "EMPTY" if zero(pixels, x, y-top, layout == "WAYSTONES") else "COUNTER"
            else:
                state = fixed(pixels, x)
            if state != "EMPTY":
                candidates.append({"row": row+1, "column": col+1, "x": x, "y": y, "state": state})
    return {"processId": pid, "capturedAt": stamp, "measurement": "COUNTERS" if counters else "FIXED_SLOTS",
            "checked": checked, "candidates": candidates}
