# All native bounds are multiples of four. Never use a scaled HUD as a target.
def read(x, y, w, h, pid=0):
    s = observer.screen.read_region(x=x*3//4, y=y*3//4, w=w*3//4, h=h*3//4, sampling="native")
    f, b, im = s["frame"], s["physicalRegion"], s["image"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or (pid and fg["processId"] != pid):
        return job.fail(code="SNAPSHOT_PROCESS", message="Steam foreground changed")
    if f["width"] != 2560 or f["height"] != 1440 or s["sampling"] != "native":
        return job.fail(code="SNAPSHOT_PROFILE", message="Expected native 2560x1440")
    if (b["left"], b["top"], b["width"], b["height"]) != (x, y, w, h):
        return job.fail(code="SNAPSHOT_REGION", message="Unexpected native bounds")
    if im["encoding"] != "rgb24-packed" or im["width"] != w or im["height"] != h or len(im["pixels"]) != w*h:
        return job.fail(code="SNAPSHOT_PIXELS", message="Invalid region pixels")
    return fg["processId"], f["capturedAt"], im["pixels"]

def dark(pixels, x, y):
    n = 0
    for i in range((y-76)*96+x-396, (y-76)*96+x-375):
        if pixels[i]//65536 < 90:
            n += 1
    return n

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

def rail(pixels, y):
    for dx in range(8, 32, 4):
        if not brass(pixels[(y-116)*32+dx]):
            return False
    return True

def index_rows(pixels):
    if not rail(pixels, 120):
        return 0, 0
    selected = 0
    for i in range(24):
        center = 139+i*63//2
        if not brass(pixels[(center-116)*32+3]):
            return 0, 0
        lit = 0
        for y in range(center-4, center+5, 2):
            for x in range(11, 27):
                p = pixels[(y-116)*32+x]
                if p//65536 > 95 and p//65536 - p%256 > 18:
                    lit += 1
        if lit >= 35:
            if selected:
                return 0, 0
            selected = i+1
        if rail(pixels, center+18) or rail(pixels, center+19):
            return selected, i+1
    return 0, 0

def dividers(row, start, pitch, count):
    found = 0
    for x in range(start-20, start-20+pitch*count, pitch):
        n = 0
        for i in range(x, 848*4, 848):
            if row[i]//65536 > 60 and row[i]//65536 - row[i-1]//65536 > 32:
                n += 1
        if n >= 3:
            found += 1
    return found

def selected_section(row, centers):
    matches = []
    for i, x in enumerate(centers):
        # A gold rail across every button, a brighter one on the selection.
        rail = [row[1696+x-20+dx] for dx in (-14, 0, 14)]
        if not all([p//65536 >= 145 and p//65536-p%256 >= 35 for p in rail]):
            return 0
        if all([p//65536 >= 210 for p in rail]):
            matches.append(i+1)
    return matches[0] if len(matches) == 1 else 0

def layout(pid):
    _, _, row = read(20, 832, 848, 4, pid)
    if all([row[x-20]//65536 >= 145 and row[1696+x-20]//65536 <= 35 for x in range(201, 688, 81)]):
        return "CURRENCY", 0
    _, _, row = read(20, 320, 848, 4, pid)
    if dividers(row, 103, 64, 11) >= 9:
        return "GEMS_VISIBLE", 0
    _, _, row = read(20, 196, 848, 4, pid)
    if dividers(row, 92, 70, 11) >= 7:
        small = dividers(row, 57, 70, 12)
        if small >= 8:
            return "QUAD", 0
        if small <= 5:
            return "NORMAL", 0
    _, _, row = read(20, 192, 848, 4, pid)
    active = selected_section(row, [218, 445, 670])
    if active:
        return "FRAGMENTS", active
    _, _, row = read(20, 176, 848, 4, pid)
    active = selected_section(row, [279, 362, 445, 528, 610])
    if active:
        return "SOCKETABLES", active
    _, _, row = read(20, 204, 848, 4, pid)
    if all([row[848+x-20]//65536 < 45 and row[1696+x-20]//65536 >= 140
            for x in [116, 210, 303, 397, 491, 584, 678, 771]]):
        return "WAYSTONES", 1
    return "UNSUPPORTED", 0

def main(ctx):
    pid, stamp, p = read(396, 76, 96, 36)
    panel = title(p)
    selected, count, kind, section = 0, 0, "NONE", 0
    if panel == "NONE":
        _, stamp, orb = read(60, 1300, 152, 8, pid)
        red = len([v for v in orb if v//65536 > max(v//256%256, v%256)+28])
        panel = "HUD" if red >= 520 else "UNKNOWN"
    if panel == "STASH":
        kind, section = layout(pid)
        _, stamp, sidebar = read(884, 116, 32, 776, pid)
        selected, count = index_rows(sidebar)
        if not selected:
            return job.fail(code="SNAPSHOT_TABS", message="Require a visible pinned stash list and one selected row")
    return {"processId": pid, "capturedAt": stamp, "panel": panel,
            "selected": selected, "tabCount": count, "layout": kind, "section": section}
