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
    if layout == "FRAGMENTS" and section == 2:
        return [(294, [89,172,255,338,421,503,586,669,752])]
    return []

def read_rows(tops, heights):
    boxes = [{"x": 15, "y": top*3//4, "w": 636, "h": h*3//4} for top, h in zip(tops, heights)]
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
    for top, height, region in zip(tops, heights, regions):
        box, im = region["physicalRegion"], region["image"]
        if (box["left"], box["top"], box["width"], box["height"]) != (20, top, 848, height):
            return job.fail(code="SPECIAL_REGION", message="Unexpected native strip")
        if im["encoding"] != "rgb24-packed" or im["width"] != 848 or im["height"] != height or len(im["pixels"]) != 848*height:
            return job.fail(code="SPECIAL_PIXELS", message="Invalid strip pixels")
        strips.append(im["pixels"])
    return fg["processId"], f["capturedAt"], strips

def zero(pixels, x, y, small):
    # Recenter the complete stroke run before testing the closed counter.
    # Inspect the original margins too so a leading digit cannot disappear.
    w = 16 if small else 24
    ry = 6 if small else 8
    cols = []
    for dy in range(-ry, ry+1):
        i = (y+dy)*848+x-20
        for dx in range(-w, w):
            p = pixels[i+dx]
            rgb = [p//65536,p//256%256,p%256]
            if min(rgb) >= 154 and max(rgb)-min(rgb) < 17:
                cols.append(dx)
    if not cols:
        return False
    shift = (min(cols)+max(cols)+1)//2
    if abs(shift)>2:
        return False
    x += shift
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
    bright, dark, blue = 0, 0, 0
    low, high = 255, 0
    for i in range(8):
        offset = i*848+x-20
        for p in pixels[offset-29:offset-5]:
            r, g, b = p//65536, p//256%256, p%256
            low, high = min(low, g), max(high, g)
            if r+g+b >= 450:
                bright += 1
            elif r+g+b > 30 and r+g+b < 395:
                dark += 1
            if b-r > 38:
                blue += 1
    if bright >= 5 and blue >= 8:
        return "OCCUPIED"
    if not bright and dark >= 175 and blue < 90 and high-low >= 4:
        return "EMPTY"
    return "UNKNOWN"

# Native decimal font. Each digit is a 4 x 6 histogram of white stroke
# area in 3 x 3 blocks. Never infer a total from the visible grid.
DIGITS = [
    "155054446036603663451771", "144015600360036003604664",
    "388120450045018117104664", "388110360482026520263873",
    "008305932763847533752342", "399533003983002620264871",
    "069444016763641854181783", "699700530170035006300420",
    "188253362873546561183783", "387161366236166610453860",
]

def trial_count(pixels, x):
    # Require the dark badge above the numeral and inspect the whole
    # possible number, including the margins on both sides.
    for dx in [-10, 0, 10]:
        p = pixels[x-20+dx]
        r, g, b = p//65536, p//256%256, p%256
        if r < 43 or r > 68 or g < 34 or g > 60 or b < 30 or b > 56:
            return None
    marks = []
    for y in range(18):
        offset = (y+1)*848+x-20
        for dx in range(-24, 24):
            p = pixels[offset+dx]
            rgb = [p//65536, p//256%256, p%256]
            if min(rgb) >= 154 and max(rgb)-min(rgb) < 17:
                marks.append((dx, y))
    if not marks:
        return None
    left, right = min(marks)[0], max(marks)[0]
    n = (right-left+6)//12
    shift = (left+right+1)//2
    if abs(shift) > 2:
        return None
    left, right = left-shift, right-shift
    if n < 1 or n > 3 or left not in [-6*n, 1-6*n] or right not in [6*n-1, 6*n-2]:
        return None
    blocks = [0]*(24*n)
    for dx, y in marks:
        col = dx-shift+6*n
        blocks[(col//12)*24+(y//3)*4+col%12//3] += 1
    value = 0
    for i in range(n):
        mark = blocks[24*i:24*(i+1)]
        scores = []
        for digit, shape in enumerate(DIGITS):
            distance = 0
            for j in range(24):
                distance += abs(mark[j]-int(shape[j]))
            scores.append((distance, digit))
        best, second = sorted(scores)[:2]
        # Bound antialiasing error relative to the observed stroke area.
        mass = 0
        for v in mark:
            mass += v
        if best[0] > max(18, mass//3) or second[0]-best[0] < 10:
            return None
        if not i and not best[1]:
            return 0 if n == 1 and zero(pixels, x, 10, False) else None
        value = value*10+best[1]
    return value if value <= 576 else None

def trial_selection(strip, centers, group):
    chosen = []
    raised, idle_max = 256, 0
    for i, x in enumerate(centers):
        hits = 0
        for dx in [-15, 0, 15]:
            p = strip[(848 if group else 0)+x-20+dx]
            r, g, b = p//65536, p//256%256, p%256
            if group:
                active = r >= 220 and r-g > 70
                idle = r >= 120 and r <= 180 and r-g > 0 and r-g < 40
            else:
                active = g >= 145 and g-r >= 20 and b <= 10
                idle = g >= 85 and g < 145 and g-r >= 12 and b <= 10
                if active:
                    raised = min(raised, g)
                else:
                    idle_max = max(idle_max, g)
            if not active and not idle:
                return 0
            if active:
                hits += 1
        if hits == 3:
            chosen.append(i+1)
        elif hits:
            return 0
    return chosen[0] if len(chosen) == 1 and raised-idle_max >= 24 else 0

def trial_slot(strip, x):
    coloured, lit, mid = 0, 0, 0
    for y in range(4):
        start = y*848+x-20
        for p in strip[start-24:start+24:2]:
            r, g, b = p//65536, p//256%256, p%256
            if max(r,g,b)-min(r,g,b) > 22:
                coloured += 1
            if r+g+b > 150:
                lit += 1
            elif r+g+b > 50:
                mid += 1
    if coloured >= 24 or (coloured >= 4 and lit >= 24):
        return "OCCUPIED"
    return "EMPTY" if not lit and not coloured and mid >= 60 and mid <= 90 else "UNKNOWN"

def trials():
    ys = [461,526,591,656,720,785,850,915]
    xs = [90,155,220,285,350,414,479,544,609,674,738,803]
    pid, stamp, strips = read_rows([284,344,416]+[y//4*4 for y in ys], [24]+[4]*10)
    group = trial_selection(strips[1], [402,485], True)
    page = trial_selection(strips[2], range(246, 647, 80), False)
    if not group or not page:
        return job.fail(code="SPECIAL_TRIAL_SELECTION", message="Expected one trial category and page")
    counts = [trial_count(strips[0], x) for x in [379,462]]
    candidates = []
    for row, strip in enumerate(strips[3:]):
        for col, x in enumerate(xs):
            state = trial_slot(strip, x)
            if state != "EMPTY":
                candidates.append(dict(row=row+1, column=col+1, x=x, y=ys[row], state=state))
    return dict(processId=pid, capturedAt=stamp, measurement="TRIAL_GRID", checked=96,
                trialCounts=counts, trialGroup=group, trialPage=page, candidates=candidates)

# The smaller tier badges use a different font size than Trials. Summarise
# 8x12 strokes in 2x2 blocks. Refuse uncertain digits and leading zeroes.
TIER_DIGITS = [
    "144322044204420422041433", "133003300330033003303443",
    "244210140014003103303444", "144310040233022310043333",
    "002302330323310344440003", "344330003432000410043333",
    "033330003432410441041332", "444400030032023003100310",
    "144322041423233341042323", "133241044134233400031331",
]

def tier_count(pixels, x, y):
    for dx in [-10, 0, 10]:
        v = pixels[(y-9)*848+x-20+dx]
        if not (43 <= v//65536 and v//65536 <= 68 and 34 <= v//256%256 and v//256%256 <= 60 and 30 <= v%256 and v%256 <= 56):
            return None
    marks = []
    for row in range(13):
        for dx in range(-16, 16):
            v = pixels[(y-6+row)*848+x-20+dx]
            rgb = [v//65536, v//256%256, v%256]
            if min(rgb) >= 154 and max(rgb)-min(rgb) < 17:
                marks.append((dx, row))
    if not marks:
        return None
    left, right = min(marks)[0], max(marks)[0]
    n = (right-left+5)//9
    if n < 1 or n > 3 or abs(left+right) > 4 or right-left < 9*n-4:
        return None
    start = (left+right-9*(n-1)-7)//2
    # Narrow outer strokes can shift the bounding-box midpoint by one
    # pixel. All digits must share one pitch and fit the same origin.
    values = {}
    for origin in ([start-1, start, start+1] if n > 1 else [start]):
        if left >= origin and right < origin+9*n:
            value = tier_digits(marks, n, origin)
            if value != None:
                values[value] = True
    return list(values.keys())[0] if len(values) == 1 else None

def tier_digits(marks, n, start):
    blocks = [0]*(24*n)
    for dx, row in marks:
        col = dx-start
        if col < 0 or col >= 9*n:
            return None
        if row < 12 and col%9 < 8:
            blocks[col//9*24+row//2*4+col%9//2] += 1
    total = 0
    for i in range(n):
        scores = []
        for digit, pattern in enumerate(TIER_DIGITS):
            distance = 0
            for j in range(24):
                distance += abs(blocks[i*24+j]-int(pattern[j]))
            scores.append((distance, digit))
        best, second = sorted(scores)[:2]
        if best[0] > 22 or second[0]-best[0] < 5 or (not i and not best[1]):
            return None
        total = total*10+best[1]
    return total if total <= 576 else None

def tier_selection(rows):
    chosen = []
    for i, strip in enumerate(rows):
        for j, x in enumerate([117,210,304,397,491,585,678,772]):
            values = [strip[(1-i)*848+x-20+dx]//65536 for dx in [-5,0,5]]
            if min(values) >= 130:
                chosen.append(8*i+j+1)
            elif max(values) > 70:
                return 0
    return chosen[0] if len(chosen) == 1 else 0

# Page state and all 96 slot observations share one native frame.
def endgame_grid(maps):
    ys = [489,554,619,684,748,813,878,943] if maps else [461,526,591,656,720,785,850,915]
    xs = [89,153,218,283,348,413,477,542,607,672,737,801] if maps else [90,155,220,285,350,414,479,544,609,674,738,803]
    tops = ([208,296,440] if maps else [344,416])+[y//4*4 for y in ys]
    pid, stamp, strips = read_rows(tops, [4]*len(tops))
    group = tier_selection(strips[:2]) if maps else trial_selection(strips[0], range(112,777,83), True)
    page = trial_selection(strips[-9], range(246,647,80), False)
    if not group or not page:
        return job.fail(code="ENDGAME_SELECTION", message="Expected one category and one numbered page")
    candidates = []
    for row, strip in enumerate(strips[-8:]):
        for col, x in enumerate(xs):
            state = trial_slot(strip, x)
            if state != "EMPTY":
                candidates.append(dict(row=row+1, column=col+1, x=x, y=ys[row], state=state))
    return dict(processId=pid, capturedAt=stamp, measurement="ENDGAME_GRID", checked=96,
                group=group, page=page, candidates=candidates)

# The visible fragment deck exposes a numbered page but no group index.
# Require coherent 6x6 patches on all three portions of every badge.
def group_patch(section):
    centers=[402,485] if section==3 else range(112,777,83)
    pid,stamp,strips=read_rows([340],[12])
    pixels=strips[0]
    chosen=[]
    votes=[]
    for i,x in enumerate(centers):
        samples=[]
        for dx in [-15,0,15]:
            hot,idle=0,0
            for y in range(2,8):
                k=848*y+x-20+dx-3
                for v in pixels[k:k+6]:
                    r,g=v//65536,v//256%256
                    if r>=220 and r-g>70:
                        hot+=1
                    elif r>=120 and r<=180 and r>g and r-g<40:
                        idle+=1
            samples.append(hot if hot>=24 else -idle if idle>=24 else 0)
        if min(samples)>=24:
            chosen.append(i+1)
        elif max(samples)>-24:
            job.fail(code="SPECIAL_PATCH_UNKNOWN",message="Inconclusive category patch")
        votes.append(min([abs(v) for v in samples]))
    if len(chosen)!=1:
        job.fail(code="SPECIAL_PATCH_SELECTION",message="Expected exactly one active category")
    return dict(processId=pid,capturedAt=stamp,measurement="GROUP_PATCH",checked=len(centers),
                group=chosen[0],votes=votes,candidates=[])

def slot_patch(pixels,x):
    # Sample the established stack-label area, not the socket illustration.
    # Every 6x6 tile must be quiet before accepting a negative observation.
    votes=[]
    low,high,bright,blue=255,0,0,0
    for dx in [-29,-23,-17,-11]:
        quiet=0
        for y in range(1,7):
            k=848*y+x-20+dx
            for v in pixels[k:k+6]:
                r,g,b=v//65536,v//256%256,v%256
                low,high=min(low,g),max(high,g)
                if r+g+b>=450:
                    bright+=1
                elif r+g+b>30 and r+g+b<395:
                    quiet+=1
                if b-r>38:
                    blue+=1
        votes.append(quiet)
    if bright>=5 and blue>=8:
        return "OCCUPIED"
    if not bright and min(votes)>=28 and votes[0]+votes[1]+votes[2]+votes[3]>=132 and blue<68 and high-low>=4:
        return "EMPTY"
    return "UNKNOWN"

def main(ctx):
    layout, section = ctx.inputs["layout"], ctx.inputs["section"]
    patch=ctx.inputs.get("patch",False)
    if patch and (ctx.inputs.get("grid") or layout=="WAYSTONES"):
        job.fail(code="SPECIAL_PATCH_LAYOUT",message="Unexpected category")
    if patch and layout=="FRAGMENTS" and section in [2,3]:
        return group_patch(section)
    if layout == "FRAGMENTS" and section == 3:
        return trials()
    counters = groups(layout, section)
    if ctx.inputs.get("grid"):
        if not counters:
            return job.fail(code="ENDGAME_LAYOUT", message="Expected endgame counters")
        return endgame_grid(layout == "WAYSTONES")
    counts = []
    measurements = counters or slots(layout, section)
    tops = [(pair[0]-(10 if counters else 18))//4*4 for pair in measurements]
    pid, stamp, strips = read_rows(tops, [24 if counters else 8]*len(tops))
    checked, candidates = 0, []
    for row, pair in enumerate(measurements):
        y, xs = pair
        top, pixels = tops[row], strips[row]
        for col, x in enumerate(xs):
            checked += 1
            if counters:
                if zero(pixels, x, y-top, layout == "WAYSTONES"):
                    count = 0
                elif layout == "WAYSTONES":
                    count = tier_count(pixels, x, y-top)
                else:
                    count = trial_count(pixels, x)
                counts.append(count)
                state = "EMPTY" if count == 0 else "COUNTER"
            else:
                state = slot_patch(pixels,x) if patch else fixed(pixels, x)
            if state != "EMPTY":
                candidates.append({"row": row+1, "column": col+1, "x": x, "y": y, "state": state})
    if counters:
        return dict(processId=pid, capturedAt=stamp, measurement="COUNTERS", checked=checked, counts=counts, candidates=candidates)
    return {"processId": pid, "capturedAt": stamp, "measurement": "FIXED_SLOTS",
            "checked": checked, "candidates": candidates}
