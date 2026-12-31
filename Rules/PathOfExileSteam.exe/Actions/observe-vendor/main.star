# LABEL (1152, 188) 384 24
LABEL = (152, [1165, 4261, 7354, 8124, 2382, 7307, 4254, 5445, 6988, 449, 3507, 7773, 835, 8127, 472, 1629, 2780, 826, 5466, 8540, 4676, 8116, 2336, 1921], [5007, 3091, 433, 8465, 4297, 3073, 2000, 8500, 6945, 6594, 4653, 3131, 3132, 3903, 3924, 6158, 4665, 7696, 3547, 2008, 4273, 817, 1610, 4246])
# NAME (1164, 512) 108 28
NAME = (140, [416, 961, 2798, 403, 905, 653, 422, 1452, 912, 389, 277, 1199, 1246, 2137, 1048, 1042, 2281, 1789, 2554, 967, 1274, 2661, 1138, 288], [1222, 2327, 296, 824, 2772, 1693, 1298, 189, 892, 2265, 2611, 1085, 1501, 830, 2791, 2715, 639, 85, 61, 1039, 669, 1472, 1864, 19])
# TRADE (1416, 796) 164 24
TRADE = (148, [3226, 1930, 1395, 2417, 1725, 949, 2888, 2502, 1578, 3354, 940, 1696, 429, 1787, 769, 2058, 2093, 2874, 1788, 3195, 1019, 1037, 3596, 2668], [2792, 832, 1356, 1954, 2927, 1918, 2748, 2905, 907, 3658, 1539, 3110, 1429, 1755, 777, 3398, 3709, 3411, 2283, 1324, 726, 2696, 1098, 3307])
# BYE (1528, 860) 52 28
BYE = (148, [295, 773, 506, 1164, 711, 276, 606, 920, 685, 408, 437, 869, 500, 895, 900, 1125, 742, 659, 891, 635, 889, 405, 767, 894], [930, 1207, 1315, 369, 255, 1197, 975, 1161, 569, 1191, 753, 111, 364, 385, 361, 667, 978, 1332, 1305, 819, 793, 291, 148, 1097])
# TITLE (764, 264) 144 28
TITLE = (110, [3741, 2386, 2189, 979, 2641, 3498, 3109, 2014, 1266, 2700, 1486, 1210, 3128, 3318, 465, 1980, 3051, 452, 1103, 818, 587, 443, 3598, 2867], [1216, 1718, 773, 1531, 2799, 740, 3699, 2973, 2128, 1565, 3769, 1176, 4009, 2406, 1333, 3540, 3869, 1650, 1388, 3290, 2777, 3013, 714, 2749])
# EXIT (1256, 256) 24 28
EXIT = (110, [139, 399, 2, 561, 285, 584, 386, 67, 410, 520, 213, 441, 425, 47, 166, 49, 343, 261, 474, 490, 306, 439, 416, 453], [119, 170, 220, 171, 604, 174, 268, 552, 599, 243, 143, 124, 42, 147, 125, 173, 620, 219, 35, 420, 603, 102, 149, 101])
# BAG (2076, 76) 76 36
BAG = (110, [1839, 1332, 316, 1551, 2238, 1596, 2291, 2121, 2405, 1430, 1014, 1219, 1421, 1618, 1193, 2311, 546, 953, 1627, 727, 2015, 930, 89, 647], [1008, 1343, 787, 553, 1613, 1643, 1471, 2271, 1129, 1424, 1262, 2237, 2039, 1765, 1176, 1338, 1850, 1629, 1477, 775, 1797, 2481, 1537, 1856])

# Native red-channel stroke and background probes. All offsets are local
# to their strip, apart from LABEL which slides at the full strip stride.
STRIPS = [(1164,512,108,28), (1416,796,164,24), (1528,860,52,28),
          (764,264,144,28), (1256,256,24,28), (2076,76,76,36), (384,360,904,4)]

def matches(p, sig, start=0):
    threshold, bright, dark = sig
    misses = 0
    for a, b in zip(bright, dark):
        if p[start+a]//65536 < threshold or p[start+b]//65536 >= threshold:
            misses += 1
            if misses > 2:
                return False
    return True

def locate(p):
    found = None
    a, b = LABEL[1][0], LABEL[2][0]
    for y in range(len(p)//384-23):
        for x in range(288):
            i = y*384+x
            if p[i+a]//65536 < 152 or p[i+b]//65536 >= 152:
                continue
            if matches(p, LABEL, i):
                if found:
                    return None
                found = (1072+x, 147+y)
    return found

# Native WGC reference crops are multiples of four. Pad only the three
# shop anchors and use one translation for the entire panel.
PANEL_BOUNDS = STRIPS[:3] + [(x-4,y-4,w+8,h+8) for x,y,w,h in STRIPS[3:6]] + STRIPS[6:]

def panel(parts):
    name, trade, bye = parts[:3]
    tabs = parts[6]
    dialog = matches(name, NAME) and matches(trade, TRADE) and matches(bye, BYE)
    shop = None
    for dy in [-1,0,1]:
        for dx in [-1,0,1]:
            if (glyph(parts[3],PANEL_BOUNDS[3],3,dx,dy) and
                glyph(parts[4],PANEL_BOUNDS[4],4,dx,dy) and
                glyph(parts[5],PANEL_BOUNDS[5],5,dx,dy)):
                if shop:
                    return "UNKNOWN"
                shop = (dx,dy)
    if dialog and not shop:
        return "DIALOGUE"
    if shop and not dialog:
        # Read the continuous bottom edge, not three fixed samples.
        # Each additional buyback tab shifts stock left by ~46 pixels.
        runs = []
        start = -1
        for x in range(904):
            if tabs[(2+shop[1])*904+x]//65536 > 120:
                if start < 0:
                    start = x
            elif start >= 0:
                if x-start >= 24:
                    runs.append((384+start,x-start))
                start = -1
        if start < 0 and len(runs) == 1:
            left,width = runs[0]
            if width >= 66 and width <= 69 and any([abs(left-(803-46*n)) <= 2 for n in range(9)]):
                return "SHOP"
            if width >= 77 and width <= 81 and any([abs(left-(838+46*n)) <= 3 for n in range(-7,8)]):
                return "BUYBACK"
    return "UNKNOWN"

def coin(p):
    # Native gold stack immediately left of the offer digits, on black.
    hits = 0
    for y in range(6, 32):
        for x in range(4, 43):
            v = p[y*48+x]
            r, g, b = v//65536, v//256%256, v%256
            if r >= 145 and r > g and g > b+20:
                hits += 1
    return 110 <= hits and hits <= 560

def glyph(pixels, bounds, index, dx, dy):
    x,y,w,h = STRIPS[index]
    left,top,stride,_ = bounds
    start = (y+dy-top)*stride+x+dx-left
    threshold,bright,dark = [NAME,TRADE,BYE,TITLE,EXIT,BAG][index]
    misses = 0
    for a,b in zip(bright,dark):
        if pixels[start+a//w*stride+a%w]//65536 < threshold or pixels[start+b//w*stride+b%w]//65536 >= threshold:
            misses += 1
            if misses > 2:
                return False
    return True

def anchored(parts, bounds, cx, cy):
    found = None
    for dy in range(cy-526-8,cy-526+9):
        for dx in range(cx-1218-8,cx-1218+9):
            if not glyph(parts[0],bounds[0],0,dx,dy):
                continue
            # Each text run can round independently on both native axes.
            offsets = [[(u,v) for u in [-1,0,1] for v in [-1,0,1]
                        if glyph(parts[i],bounds[i],i,dx+u,dy+v)] for i in [1,2]]
            if offsets[0] and offsets[1]:
                if found or len(offsets[0]) != 1 or len(offsets[1]) != 1:
                    return None
                u,v = offsets[0][0]
                found = (1496+dx+u,808+dy+v)
    return found

def main(ctx):
    label = ctx.inputs["mode"] == "LABEL"
    bounds = [(1024,136,384,160)] if label else PANEL_BOUNDS
    anchor = ctx.inputs["mode"] == "ANCHOR"
    if anchor:
        cx,cy = ctx.inputs["anchorX"],ctx.inputs["anchorY"]
        bounds = [((x+cx-1218-8)//4*4,(y+cy-526-9)//4*4,w+20,h+24) for x,y,w,h in STRIPS[:3]]
    quote = ctx.inputs["mode"] == "QUOTE"
    if quote:
        bounds = PANEL_BOUNDS + [((ctx.inputs["textX"]-48)//4*4, (ctx.inputs["textY"]-20)//4*4, 48, 40)]
    refs = [dict(x=x*3//4, y=y*3//4, w=w*3//4, h=h*3//4) for x,y,w,h in bounds]
    batch = observer.screen.read_regions(regions=refs, sampling="native")
    f = batch["frame"]
    fg = f["foreground"]
    if fg["processId"] != ctx.inputs["expectedProcessId"] or fg["executableName"].lower() != "pathofexilesteam.exe" or (f["width"],f["height"]) != (2560,1440):
        return job.fail(code="VENDOR_PROFILE", message="Unexpected foreground, PID or size")
    if batch["sampling"] != "native" or len(batch["regions"]) != len(bounds):
        return job.fail(code="VENDOR_REGIONS", message="Unexpected vendor batch")
    parts = []
    for region, rect in zip(batch["regions"], bounds):
        b, im = region["physicalRegion"], region["image"]
        if (b["left"],b["top"],b["width"],b["height"]) != rect or (im["width"],im["height"]) != rect[2:] or im["encoding"] != "rgb24-packed" or len(im["pixels"]) != rect[2]*rect[3]:
            return job.fail(code="VENDOR_GEOMETRY", message="Invalid native crop")
        parts.append(im["pixels"])
    point = locate(parts[0]) if label else None
    if anchor:
        point = anchored(parts,bounds,cx,cy)
        state = "DIALOGUE" if point else "UNKNOWN"
    else:
        state = ("LABEL" if point else "UNKNOWN") if label else panel(parts[:len(STRIPS)])
    if quote:
        state = "QUOTE" if state == "SHOP" and coin(parts[-1]) else "UNKNOWN"
    x,y = point or (0,0)
    return dict(processId=fg["processId"], source="resident-wgc", capturedAt=f["capturedAt"], state=state, x=x, y=y)
