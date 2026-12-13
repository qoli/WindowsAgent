X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]

Y = [823, 893, 963, 1033, 1103]

def region(left, top, height):
    s = observer.screen.read_region(x=left*3//4, y=top*3//4, w=54, h=height*3//4, sampling="native")
    f, b, im = s["frame"], s["physicalRegion"], s["image"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or (f["width"], f["height"]) != (2560, 1440):
        return job.fail(code="GEM_PROFILE", message="Expected Steam keyboard inventory at 2560x1440")
    if s["sampling"] != "native" or (b["left"], b["top"], b["width"], b["height"]) != (left, top, 72, height):
        return job.fail(code="GEM_REGION", message="Unexpected placement region")
    if im["encoding"] != "rgb24-packed" or (im["width"], im["height"], len(im["pixels"])) != (72, height, 72*height):
        return job.fail(code="GEM_PIXELS", message="Invalid placement pixels")
    return fg["processId"], f["capturedAt"], im["pixels"]

def main(ctx):
    row, column = ctx.inputs.get("row", 5), ctx.inputs["column"]
    x, y = X[column-1], Y[row-1]
    left, top = (x-33)//4*4, (y-33)//4*4
    cx, cy = x-left, y-top
    # The bottom row includes the inventory rail. Elsewhere read just a
    # 4-pixel strip at the same column before sampling the actual preview.
    if row != 5:
        rail_pid, rail_at, rail = region(left, 1136, 4)
        line = 2
    pid, stamp, pixels = region(left, top, 72)
    if row == 5:
        rail, line = pixels, 70
    elif pid != rail_pid or not rail_at.endswith("Z") or rail_at[:-1] > stamp[:-1]:
        return job.fail(code="GEM_RAIL_FRAME", message="Inventory evidence changed while sampling")
    red, blue = 0, 0
    for dx in range(-25, 25):
        p = rail[line*72+cx+dx]
        red += p//65536
        blue += p%256
    if not (55*50 < red and red < 125*50 and red-blue > 10*50):
        return job.fail(code="GEM_RAIL", message="Missing inventory rail below destination")
    # Tall and diagonal gems can obscure two quadrants of an interior grid.
    # Sample the four 10x10 corners out to the last pixels inside the rim.
    offsets = list(range(-32, -22)) + list(range(23, 33))
    green, quadrants = 0, [0, 0, 0, 0]
    for dy in offsets:
        for dx in offsets:
            p = pixels[(cy+dy)*72+cx+dx]
            r, g, b = p//65536, p//256%256, p%256
            if r < 50 and g-r > 30 and g-b > 25:
                green += 1
                quadrants[(2 if dy >= 0 else 0)+(1 if dx >= 0 else 0)] += 1
    spread = len([q for q in quadrants if q >= 8])
    lit = 0
    for dy in range(-20, 20, 2):
        for dx in range(-20, 20, 2):
            p = pixels[(cy+dy)*72+cx+dx]
            if p//65536+p//256%256+p%256 >= 160:
                lit += 1
    return {"processId": pid, "source": "resident-wgc", "capturedAt": stamp,
            "row": row, "column": column, "green": green, "quadrants": spread, "lit": lit,
            "highlight": green >= 80 and spread >= 3 and lit >= 120}
