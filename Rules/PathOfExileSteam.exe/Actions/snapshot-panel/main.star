# Fixed native bounds. The first three boxes verify the HUD, panel and
# selectors. The narrow two-line button rows each map to one reference row.
BASE = {
    "TITLE": (396, 76, 96, 32),
    "ORB": (60, 1300, 152, 8),
    "INDEX": (884, 116, 52, 776),
}
# Sample the ornament inside fixed slots, away from both layouts' dividers.
SLOTS = {"SLOT%d" % y: (24, y, 840, 4) for y in [184,464,884]}
SPECIAL = {
    "CURRENCY": (68, 236, 592, 4),
    "GEMS_VISIBLE": (72, 212, 624, 4),
    "FRAGMENTS": (204, 193, 484, 2),
    "SOCKETABLES": (264, 177, 364, 2),
    "WAYSTONES": (116, 205, 656, 2),
}

def tab_center(index):
    return 139+(index-1)*63//2

def regions(verify, panel_only, tab):
    if panel_only:
        return {k: BASE[k] for k in ["TITLE", "ORB"]}
    boxes = dict(BASE)
    if not verify or verify in ["NORMAL", "QUAD"]:
        boxes.update(SLOTS)
        boxes.update(SPECIAL)
    elif verify in SPECIAL:
        boxes["INDEX"] = (884, 116, 32, 776)
        boxes[verify] = SPECIAL[verify]
    if tab:
        # Read both possible bottom-rail scanlines and all selectors.
        bottom = tab_center(tab["count"])+19
        boxes["INDEX"] = (884, 116, 32, (bottom-116+4)//4*4)
        if "SLOT184" in boxes:
            center = tab_center(tab["index"])
            boxes["ICON"] = (916, (center-7)//4*4, 20, 20)
    return boxes

def read_panel(boxes):
    refs = [{"x": x*3//4, "y": (y*3+3)//4, "w": w*3//4, "h": h*3//4} for x, y, w, h in boxes.values()]
    s = observer.screen.read_regions(regions=refs, sampling="native")
    f, regions = s["frame"], s["regions"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"]:
        return job.fail(code="SNAPSHOT_PROCESS", message="Steam foreground changed")
    if (f["width"], f["height"]) != (2560, 1440) or s["sampling"] != "native":
        return job.fail(code="SNAPSHOT_PROFILE", message="Expected native 2560x1440")
    if len(regions) != len(boxes):
        return job.fail(code="SNAPSHOT_REGION", message="Incomplete panel batch")
    pixels = {}
    for name, part in zip(boxes.keys(), regions):
        b, im = part["physicalRegion"], part["image"]
        x, y, w, h = boxes[name]
        if (b["left"], b["top"], b["width"], b["height"]) != boxes[name]:
            return job.fail(code="SNAPSHOT_REGION", message="Unexpected bounds for "+name)
        if im["encoding"] != "rgb24-packed" or im["width"] != w or im["height"] != h or len(im["pixels"]) != w*h:
            return job.fail(code="SNAPSHOT_PIXELS", message="Invalid pixels for "+name)
        pixels[name] = im["pixels"]
    return fg["processId"], f["capturedAt"], pixels

def dark(pixels, x, y):
    n = 0
    for i in range((y-76)*96+x-396, (y-76)*96+x-375):
        if pixels[i]//65536 < 90:
            n += 1
    return n

def entry_title(pixels):
    # A missing/hidden deck is not proof of a HUD. Use both ends of the
    # header and leave partial or contradictory evidence unresolved.
    votes=[]
    for x in [0,8,14,76,84,90]:
        hits=0
        for y in range(6):
            for v in pixels[y*96+x:y*96+x+6]:
                if v//65536>=165 and v//65536-v%256>=24:
                    hits+=1
        votes.append(hits)
    label=title(pixels)
    if label=="NONE":
        return label if max(votes)<=6 else "UNKNOWN"
    return label if min(votes)>=24 else "UNKNOWN"

def title(pixels):
    gold = 0
    for p in pixels[:192]:
        if p//65536 >= 190 and p//65536-p%256 >= 24:
            gold += 1
    if gold < 150:
        return "NONE"
    # 角色: horizontal strokes across the first character. 倉庫: bars in the second.
    if dark(pixels, 418, 90) >= 17 and dark(pixels, 418, 102) >= 17 and dark(pixels, 449, 105) < 7:
        return "CHARACTER"
    if dark(pixels, 418, 93) >= 13 and dark(pixels, 449, 94) >= 14 and dark(pixels, 449, 105) >= 17:
        return "STASH"
    return "UNKNOWN"

def brass(p):
    r, g, b = p//65536, p//256%256, p%256
    return r >= 85 and r <= 185 and r-g >= 10 and r-g <= 42 and g-b >= 12 and g-b <= 66

def rail(pixels, stride, y):
    for dx in range(8, 32, 4):
        if not brass(pixels[(y-116)*stride+dx]):
            return False
    return True

def index_rows(pixels, stride, limit):
    if not rail(pixels, stride, 120):
        return 0, 0, "TOP_RAIL", 0
    selected, gap = 0, 0
    for i in range(limit):
        center = tab_center(i+1)
        if not gap and not brass(pixels[(center-116)*stride+3]):
            # Continue for diagnostics only. A broken rail cannot authorize a page.
            gap = i+1
        # Fire can show through the index gutter. Both halves of the
        # opaque selector have bright strokes even over a dark background.
        lit, upper, lower = 0, 0, 0
        for y in range(center-4, center+5, 2):
            for x in range(11, 27):
                p = pixels[(y-116)*stride+x]
                if p//65536 > 95 and p//65536 - p%256 > 18:
                    lit += 1
                    if p//65536 >= 165:
                        if y < center:
                            upper += 1
                        elif y > center:
                            lower += 1
        # The dark channel between the two strokes excludes solid bright flames.
        dark = 0
        for x in range(15, 21):
            if pixels[(center-116)*stride+x]//65536 < 75:
                dark += 1
        if lit >= 35 and upper >= 3 and lower >= 3 and dark >= 5:
            # Both arms flank the same dark channel. Scattered map text
            # through the gutter can light both halves without this pairing.
            paired = 0
            for x in range(14, 23):
                top = pixels[(center-117)*stride+x]
                bottom = pixels[(center-115)*stride+x]
                if min(top//65536, bottom//65536) > 95 and min(top//65536-top%256, bottom//65536-bottom%256) > 18:
                    paired += 1
            if paired >= 5:
                if selected:
                    return selected, 0, "DUPLICATE_SELECTOR", i+1
                selected = i+1
        if rail(pixels, stride, center+18) or rail(pixels, stride, center+19):
            return selected, i+1, "SIDE_RAIL" if gap else ("OK" if selected else "NO_SELECTOR"), gap
    return selected, 0, "SIDE_RAIL" if gap else "BOTTOM_RAIL", gap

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

def tab_icon(samples, selected):
    center = tab_center(selected)
    if "ICON" in samples:
        sidebar, stride = samples["ICON"], 20
        icon = (center-(center-7)//4*4)*stride
    else:
        sidebar, stride = samples["INDEX"], 52
        icon = (center-116)*stride + (916-884)
    return sidebar, stride, icon

def regular_mark(samples, selected):
    sidebar, stride, icon = tab_icon(samples, selected)
    plain, silver = 0, 0
    for y in range(-6,7):
        for x in range(5,20):
            p = sidebar[icon+y*stride+x]
            r,g,b = p//65536,p//256%256,p%256
            if r > g+16 and g > b+30:
                plain += 1
            if min(r,g,b)>160 and max(r,g,b)-min(r,g,b)<50:
                silver += 1
    return plain >= 160 or silver >= 60

def quad_mark(samples, selected):
    sidebar, stride, icon = tab_icon(samples, selected)
    for dy in [-5, 4]:
        for dx in [8, 17]:
            gold = 0
            for y in range(dy-2, dy+3):
                for x in range(dx-2, dx+3):
                    p = sidebar[icon+y*stride+x]
                    r, g, b = p//65536, p//256%256, p%256
                    if min(r, g) >= 115 and abs(r-g) < 40 and min(r, g)-b > 55:
                        gold += 1
            if gold < 20:
                return False
    # Four squares have a narrow cross through their centre. A solid
    # yellow tab or the premium diamond is not a Quad tab.
    for x in [8, 17]:
        fill = min([sidebar[icon+dy*stride+x]//256%256 for dy in [-5, 4]])
        if min([sidebar[icon+dy*stride+x]//256%256 for dy in [-1, 0, 1]])+22 > fill:
            return False
    for y in [-5, 4]:
        fill = min([sidebar[icon+y*stride+x]//256%256 for x in [8, 17]])
        if sidebar[icon+y*stride+13]//256%256+22 > fill:
            return False
    return True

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

# Green-channel relief of the empty slot ornament. Its two lobes differ
# on a regular tab. Compare local contrast, not the absolute background.
LOBE = [[6,12,18,20,23,23,22,1,31,24,41,4,4], [12,5,0,38,26,28,4,24,23,25,25,18,5]]
SMALL = [24,6,20,20,25,27,25,24,26,24,23,19,10]

def relief(values, shape):
    delta = [v-s for v,s in zip(values,shape)]
    total = 0
    for d in delta:
        total += d
    bias = total//len(delta)
    distance = 0
    for d in delta:
        distance += abs(d-bias)
    return distance

def grid_type(samples, selected):
    large, small, packed = 0, 0, 0
    for key in SLOTS:
        strip = samples[key]
        tint, bright = 0, 0
        for n in range(24):
            pos = 840+3+35*n
            # Filled slots can tint and reduce relief contrast. Match the
            # interior motif with a shared brightness bias and bounded drift.
            patch = strip[pos:pos+26:2]
            for p in patch:
                r,g,b = p//65536,p//256%256,p%256
                if g < 32 and abs(r-b)>38 and max(r,b)<95:
                    tint += 1
                if g >= 100:
                    bright += 1
            best = []
            for dx in [0,-1,1]:
                values = [p//256%256 for p in strip[pos+dx:pos+dx+26:2]]
                span = max(values)-min(values)
                if max(values) > 65 or span < 10:
                    continue
                if span <= 16:
                    values = [v*3//2 for v in values]
                regular = relief(values, LOBE[n%2])
                quad = relief(values, SMALL)
                if regular <= 65 and regular+25 < quad:
                    best.append("NORMAL")
                if quad <= 42 and quad+25 < regular:
                    best.append("QUAD")
            if best and "QUAD" not in best:
                large += 1
            if best and "NORMAL" not in best:
                small += 1
        if tint >= 40 or (tint >= 24 and bright >= 96):
            packed += 1
    icon = selected and quad_mark(samples, selected)
    # Occupied cells can cover every ornament. Require a positive type
    # icon and loaded item backgrounds across the entire sampled area.
    if selected and packed == len(SLOTS):
        if icon and not large:
            return "QUAD"
        if not icon and not small and regular_mark(samples,selected):
            return "NORMAL"
    if small >= 2 and not large:
        return "QUAD"
    if large >= 2 and not small and not icon:
        return "NORMAL"
    return ""

def selected_section(row, centers, left, width):
    matches = []
    for i, x in enumerate(centers):
        # A gold rail across every button, a brighter one on the selection.
        rail = [row[width+x-left+dx] for dx in (-14, 0, 14)]
        if not all([p//65536 >= 145 and p//65536-p%256 >= 35 for p in rail]):
            return 0
        if all([p//65536 >= 210 for p in rail]):
            matches.append(i+1)
    return matches[0] if len(matches) == 1 else 0

def layout(samples, selected, verify):
    # Dedicated pages can contain regular storage slots below their controls.
    kind, section = special_layout(samples)
    if not kind and (not verify or verify in ["NORMAL", "QUAD"]):
        kind = grid_type(samples, selected)
    if verify and kind != verify:
        return job.fail(code="SNAPSHOT_LAYOUT_CHANGED", message="Requested layout does not match the selected page")
    return kind or "UNSUPPORTED", section

def special_layout(samples):
    if "CURRENCY" in samples:
        row = samples["CURRENCY"]
        if currency_art(row, 22-68, 592, 0):
            return "CURRENCY", 0
    if "GEMS_VISIBLE" in samples and gem_controls(samples["GEMS_VISIBLE"], 72, 624):
        return "GEMS_VISIBLE", 0
    for key, centers in [("FRAGMENTS", [218, 445, 670]), ("SOCKETABLES", [279, 362, 445, 528, 610])]:
        if key in samples:
            active = selected_section(samples[key], centers, SPECIAL[key][0], SPECIAL[key][2])
            if active:
                return key, active
    if "WAYSTONES" in samples:
        row = samples["WAYSTONES"]
        if all([row[x-116]//65536 < 45 and row[656+x-116]//65536 >= 140
                for x in [116, 210, 303, 397, 491, 584, 678, 771]]):
            return "WAYSTONES", 1
    return "", 0

def hud_mode(orb):
    # Both layouts have red life on the left. Only the controller has
    # mana on the right of this same orb. Ignore the divider and rim.
    life, red, blue = 0, 0, 0
    for i, v in enumerate(orb):
        r, g, b = v//65536, v//256%256, v%256
        if r > max(g, b)+28:
            life += 1
            if i%152 >= 108:
                red += 1
        elif i%152 >= 108 and b > max(r, g)+25:
            blue += 1
    if life >= 520:
        if red >= 280:
            return "KEYBOARD"
        if blue >= 280:
            return "CONTROLLER"
    return "UNKNOWN"

def guild_tabs(strip):
    # Horizontal green tabs, each separated by a gutter. Require both ends
    # of the centred strip and the gold + button past its final tab.
    starts, start = [], -1
    for i in range(848):
        p = strip[8*848+i]
        r, g, b = p//65536, p//256%256, p%256
        if g > 95 and g > r+12 and b < 25:
            if start < 0:
                start = i
        elif start >= 0:
            if abs(i-start-64) > 2 or (starts and abs(start-starts[-1]-80) > 2):
                return job.fail(code="GUILD_TAB_WIDTH", message="Incomplete horizontal tabs")
            starts.append(start)
            start = -1
    if start >= 0 or not starts or abs(starts[0]+starts[-1]+64-848) > 4 or starts[-1]+100 >= 848:
        return job.fail(code="GUILD_TAB_RANGE", message="Unbounded guild tabs")
    plus = starts[-1]+95
    for dx, dy in [(0, -10), (0, 10), (-10, 0), (10, 0), (0, 0)]:
        p = strip[(15+dy)*848+plus+dx]
        if p//65536 < 200 or p//256%256 < 140 or p%256 > 190:
            return job.fail(code="GUILD_TAB_END", message="Missing add-tab marker")
    active = []
    for n, left in enumerate(starts):
        # Both lower shoulders brighten on the selected tab.
        levels = [strip[32*848+left+x]//256%256 for x in [8, 12, 50, 54]]
        if min(levels) >= 155:
            active.append(n+1)
        elif min(levels) < 90 or max(levels) > 130:
            return job.fail(code="GUILD_TAB_STATE", message="Unclear tab %d" % (n+1))
    if len(active) != 1:
        return job.fail(code="GUILD_TAB_SELECTION", message="Expected one guild selection")
    return active[0], len(starts)

def guild_panel(tab, verify):
    boxes = dict(SLOTS, TITLE=BASE["TITLE"], TABS=(20, 128, 848, 36))
    pid, stamp, samples = read_panel(boxes)
    pixels = samples["TITLE"]
    # 公會倉庫 puts 會 and 倉 where the personal title shows 倉 and 庫.
    if (title(pixels) != "UNKNOWN" or dark(pixels, 418, 92) < 17 or dark(pixels, 418, 98) < 17 or
        dark(pixels, 418, 104) < 13 or dark(pixels, 449, 93) < 13 or dark(pixels, 449, 96) < 13 or
        dark(pixels, 449, 105) > 6):
        return job.fail(code="SNAPSHOT_STASH_KIND_CHANGED", message="Expected keyboard guild stash title")
    selected, count = guild_tabs(samples["TABS"])
    if tab and (selected != tab["index"] or count != tab["count"]):
        return job.fail(code="SNAPSHOT_TAB_CHANGED", message="Guild tab %d/%d" % (selected, count))
    kind, section = layout(samples, 0, verify)
    return dict(processId=pid, capturedAt=stamp, panel="STASH", stashKind="GUILD", inputMode="KEYBOARD",
                selected=selected, tabCount=count, layout=kind, section=section)

def main(ctx):
    verify = ctx.inputs.get("verifyLayout")
    panel_only = ctx.inputs.get("verifyPanel")
    tab = ctx.inputs.get("expectedTab")
    if tab and tab["index"] > tab["count"]:
        return job.fail(code="SNAPSHOT_TAB_RANGE", message="Selected row outside pinned list")
    if ctx.inputs.get("stashKind") == "GUILD":
        return guild_panel(tab, verify)
    boxes = regions(verify, panel_only, tab)
    viewport = ctx.inputs.get("gemViewport")
    if viewport:
        for x in [44,68,96]:
            boxes["GEM%d" % x] = (x, 252, 4, 744)
    pid, stamp, samples = read_panel(boxes)
    panel = entry_title(samples["TITLE"]) if ctx.inputs.get("entryPatch") else title(samples["TITLE"])
    selected, count, kind, section = 0, 0, "NONE", 0
    mode = "KEYBOARD" if panel in ["CHARACTER", "STASH"] else "UNKNOWN"
    if panel == "NONE":
        mode = hud_mode(samples["ORB"])
        panel = "HUD" if mode != "UNKNOWN" else "UNKNOWN"
    if (panel_only and panel != panel_only) or (tab and panel != "STASH"):
        return job.fail(code="SNAPSHOT_PANEL_MISMATCH", message="Unexpected panel")
    if panel == "STASH":
        sidebar = samples["INDEX"]
        stride = boxes["INDEX"][2]
        selected, count, reason, row = index_rows(sidebar, stride, tab["count"] if tab else 24)
        if tab:
            if ctx.inputs.get("probeSideRail") and reason == "SIDE_RAIL" and selected == tab["index"] and not count:
                return dict(processId=pid, capturedAt=stamp, panel="UNKNOWN", inputMode="UNKNOWN",
                            layout="NONE", section=0, selected=0, tabCount=0, obstructedRow=row)
            if reason == "OK":
                if count != tab["count"]:
                    reason = "TAB_COUNT"
                elif selected != tab["index"]:
                    reason = "WRONG_SELECTOR"
            if reason != "OK":
                detail = "reason=%s expected=%d/%d selected=%d count=%d row=%d at=%s" % (
                    reason, tab["index"], tab["count"], selected, count, row, stamp)
                return job.fail(code="SNAPSHOT_TAB_CHANGED", message=detail)
        elif reason != "OK" and not (reason == "TOP_RAIL" and verify in ["NORMAL", "QUAD"]):
            return job.fail(code="SNAPSHOT_TABS", message="reason=%s selected=%d count=%d row=%d" % (reason, selected, count, row))
        if viewport:
            if not gem_controls(samples["GEMS_VISIBLE"], 72, 624):
                return job.fail(code="SNAPSHOT_GEM_ROWS", message="Missing gem category icons")
            rows = gem_centres(samples["GEM44"], samples["GEM68"], samples["GEM96"])
            if not rows:
                return job.fail(code="SNAPSHOT_GEM_ROWS", message="Incomplete or inconsistent visible item groups")
            kind = "GEMS_VISIBLE"
        else:
            kind, section = layout(samples, selected, verify)
    result = {"processId": pid, "capturedAt": stamp, "panel": panel, "inputMode": mode,
              "selected": selected, "tabCount": count, "layout": kind, "section": section}
    if viewport:
        result["gemRows"] = rows
    return result
