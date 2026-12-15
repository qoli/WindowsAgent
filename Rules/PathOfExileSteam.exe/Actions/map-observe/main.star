# Native search centers for the four reviewed campaign layouts.
SLOTS = {
    1: [
        (1724, 221, "round"),
        (1342, 323, "cave"),
        (1972, 378, "round"),
        (1296, 442, "round"),
        (1377, 539, "town"),
        (2221, 589, "cave"),
        (1116, 615, "empty"),
        (2251, 718, "cave"),
        (2269, 820, "cave"),
        (2078, 821, "round"),
        (675, 843, "cave"),
        (1518, 855, "round"),
        (582, 900, "round"),
        (909, 1052, "round"),
        (1169, 1083, "round"),
        (1789, 1110, "round"),
        (1952, 108, "shield"),
        (1376, 164, "shield"),
        (1872, 634, "shield"),
        (774, 767, "shield"),
        (1706, 825, "shield"),
    ],
    2: [
        (354, 384, "round"),
        (1893, 450, "cave"),
        (1325, 468, "town"),
        (559, 506, "round"),
        (1108, 513, "round"),
        (721, 544, "round"),
        (2265, 575, "round"),
        (1215, 576, "cave"),
        (1988, 591, "cave"),
        (615, 600, "round"),
        (2106, 649, "cave"),
        (2116, 725, "round"),
        (1550, 732, "round"),
        (1802, 769, "cave"),
        (1178, 857, "round"),
        (1666, 884, "cave"),
        (970, 959, "cave"),
        (1949, 1050, "round"),
        (1403, 1120, "round"),
        (1734, 385, "shield"),
        (1451, 518, "shield"),
        (1916, 727, "shield"),
        (2096, 862, "shield"),
    ],
    3: [
        (1420, 230, "round"),
        (474, 375, "cave"),
        (480, 441, "cave"),
        (245, 471, "cave"),
        (396, 580, "round"),
        (1346, 582, "round"),
        (689, 645, "round"),
        (1121, 653, "cave"),
        (841, 764, "round"),
        (1117, 855, "town"),
        (555, 1025, "round"),
        (1597, 1043, "round"),
        (1330, 1070, "cave"),
        (1488, 1112, "round"),
        (887, 978, "shield"),
        (1288, 1165, "shield"),
    ],
    4: [
        (1075, 214, "round"),
        (936, 291, "round"),
        (597, 360, "town"),
        (1332, 416, "round"),
        (1287, 484, "round"),
        (2238, 641, "question"),
        (1713, 862, "question"),
        (839, 871, "question"),
        (2224, 1069, "question"),
        (707, 1126, "question"),
        (2230, 902, "shield"),
    ],
}

def intensity(p):
    return (p//65536 + p//256%256 + p%256)//3

def average(pixels, color=False):
    total = 0
    for p in pixels[::4]:
        total += p//65536 - p%256 if color else intensity(p)
    return total//len(pixels[::4])

def radial(pixels, cx, cy, radius):
    total = 0
    for a in range(-4, 5):
        for dx, dy in [(a, radius), (a, -radius), (radius, a), (-radius, a)]:
            total += intensity(pixels[(cy+dy)*72+cx+dx])
    return total//36

def blue_profile(pixels, cx, cy):
    # Pre-hover native pixels. Separate the blue swirl from a cave's blue
    # background and a town's narrow blue rim around the building glyph.
    core, ring = 0, 0
    for dy in range(-23, 24):
        for dx in range(-23, 24):
            d = dx*dx + dy*dy
            if d >= 576 or (225 <= d and d < 400):
                continue
            p = pixels[(cy+dy)*72+cx+dx]
            blue = p%256
            if blue > 158 and blue-p//65536 > 54 and p//256%256 > 72:
                if d < 225:
                    core += 1
                else:
                    ring += 1
    return core >= 375, ring >= 155

def main(ctx):
    slot, popup = ctx.inputs["slot"], ctx.inputs["popup"]
    # Read tabs and title on the same frame as the node. Address slots by
    # chapter only after checking the actual active tab on this frame.
    boxes = [(1136, 32, 76, 16), (1352, 32, 64, 16)]
    for x in [1076, 1188, 1296, 1404]:
        boxes.append((x, 80, 80, 28))
    if slot:
        chapter = ctx.inputs["chapter"]
        if slot > len(SLOTS[chapter]):
            return job.fail(code="MAP_SLOT", message="Invalid map slot")
        x, y, icon = SLOTS[chapter][slot-1]
        left, top = x//4*4-36, y//4*4-36
        if popup:
            # The bottom of an upper panel is clear of the italic movement
            # line. At -100 long footers overlap both brightness samples.
            for dy, height in [(100,24), (-80,16)]:
                for dx in [-180, 152]:
                    boxes.append(((x+dx)//4*4, (y+dy)//4*4-height//2, 28, height))
        else:
            boxes.append((left, top, 72, 72))
    else:
        x, y, icon = 0, 0, ""
    refs = [{"x": a*3//4, "y": b*3//4, "w": w*3//4, "h": h*3//4} for a,b,w,h in boxes]
    s = observer.screen.read_regions(regions=refs, sampling="native")
    f = s["frame"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"]:
        return job.fail(code="MAP_FOREGROUND", message="Wrong foreground")
    if (f["width"],f["height"],s["sampling"]) != (2560,1440,"native") or len(s["regions"]) != len(boxes):
        return job.fail(code="MAP_DISPLAY", message="Need native 2560x1440 WGC batch")
    pixels = []
    for bounds, r in zip(boxes,s["regions"]):
        b, im = r["physicalRegion"], r["image"]
        if (b["left"], b["top"], b["width"], b["height"]) != bounds or im["encoding"] != "rgb24-packed" or (im["width"], im["height"]) != bounds[2:] or len(im["pixels"]) != bounds[2]*bounds[3]:
            return job.fail(code="MAP_GEOMETRY",message="Unexpected image geometry")
        pixels.append(im["pixels"])
    tabs = [average(p, True) for p in pixels[2:6]]
    active = [i+1 for i in range(4) if tabs[i] >= 25]
    if len(active)!=1 or min([average(p) for p in pixels[:2]]) < 165 or min([average(p, True) for p in pixels[:2]]) < 48:
        return job.fail(code="MAP_CHROME",message="Travel header and active chapter required")
    if slot and active[0] != chapter:
        return job.fail(code="MAP_CHANGED",message="Active chapter changed")
    side, contrast = "", 0
    core, ring = False, False
    if slot and not popup:
        center, inner, rim, outer = [radial(pixels[6], x-left, y-top, radius) for radius in [0,14,22,30]]
        # Progress can change a previously locked icon at the same slot.
        core, ring = blue_profile(pixels[6], x-left, y-top)
        if icon == "shield":
            if center < 165 or center-inner < 75:
                return job.fail(code="MAP_ICON",message="Unverified seasonal marker")
        elif center >= 216 and center-inner >= 80:
            icon = "round"
        elif center >= 155 and center-inner < 78:
            icon = "cave"
        elif icon == "question" and (rim > 75 or inner > 75):
            return job.fail(code="MAP_ICON",message="Changed question icon")
        elif icon == "empty" and center > 135:
            return job.fail(code="MAP_ICON",message="Changed empty icon")
        contrast = center-outer
        if contrast < (18 if icon == "empty" else 54) or center-inner < 18 or (icon != "question" and rim-outer < 18):
            return job.fail(code="MAP_ICON",message="Unverified map slot "+str(slot)+" profile "+str([center,inner,rim,outer]))
    if slot and popup:
        below = max([average(p) for p in pixels[6:8]])
        above = max([average(p) for p in pixels[8:10]])
        if below <= 55 and (above > 55 or y < 740):
            side = "BELOW"
        elif above <= 55:
            side = "ABOVE"
    return {"processId":fg["processId"],"capturedAt":f["capturedAt"],"chapter":active[0],
            "count":len(SLOTS[active[0]]),"x":x,"y":y,"icon":icon,"side":side,"contrast":contrast,
            "blueCore":core, "blueRing":ring}
