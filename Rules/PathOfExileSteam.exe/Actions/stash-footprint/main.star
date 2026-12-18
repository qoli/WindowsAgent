# A single item changes every cell of its footprint to the same translucent
# green. Measure the background around the icon, never the item's name.
def highlighted(pixels, stride, start, pitch):
    hits, required = 0, (pitch*pitch+79)//80
    for y in range(2, pitch-2, 2):
        for i in range(start+y*stride+2, start+y*stride+pitch-2, 2):
            p = pixels[i]
            g = p//256%256
            if p//65536 < 25 and p%256 < 25 and g >= 42 and g <= 90:
                hits += 1
                if hits >= required:
                    return True
    return False

def region(x, y, w, h):
    left, top = x//4*4, y//4*4
    return (left, top, (x-left+w+3)//4*4, (y-top+h+3)//4*4)

def main(ctx):
    n = 24 if ctx.inputs["layout"] == "QUAD" else 12
    x, y = ctx.inputs["column"]-1, ctx.inputs["row"]-1
    bag = ctx.inputs["layout"] == "BACKPACK"
    height_limit = 5 if bag else n
    if x >= n or y >= height_limit:
        return job.fail(code="STASH_COORDINATE", message="Cell outside page")
    pitch = 840//n
    x0, y0 = 22+x*pitch, 168+y*pitch
    if bag:
        x0, y0 = 1696+x*pitch, 788+y*pitch
    cols, rows = min(2, n-x), min(ctx.inputs.get("scanRows", 4), height_limit-y)
    boxes = [region(x0, y0, pitch*cols, pitch*rows)]
    guards = []
    if ctx.inputs.get("checkOrigin"):
        if x:
            guards.append((x0-pitch, y0))
        if y:
            guards.append((x0, y0-pitch))
    for gx, gy in guards:
        boxes.append(region(gx, gy, pitch, pitch))
    refs = [{"x": l*3//4, "y": t*3//4, "w": w*3//4, "h": h*3//4} for l, t, w, h in boxes]
    s = observer.screen.read_regions(regions=refs, sampling="native")
    f, parts = s["frame"], s["regions"]
    fg = f["foreground"]
    if not fg["processId"] or fg["executableName"].lower() != "pathofexilesteam.exe" or (f["width"], f["height"]) != (2560, 1440):
        return job.fail(code="STASH_FOOTPRINT_PROFILE", message="Unexpected Steam foreground or dimensions")
    if s["sampling"] != "native" or len(parts) != len(boxes):
        return job.fail(code="STASH_FOOTPRINT_BOX", message="Incomplete hover batch")
    guard = ""
    for i, part in enumerate(parts):
        b, im = part["physicalRegion"], part["image"]
        left, top, w, h = boxes[i]
        if (b["left"], b["top"], b["width"], b["height"]) != boxes[i]:
            return job.fail(code="STASH_FOOTPRINT_BOX", message="Unexpected hover region")
        if im["encoding"] != "rgb24-packed" or im["width"] != w or im["height"] != h or len(im["pixels"]) != w*h:
            return job.fail(code="STASH_FOOTPRINT_PIXELS", message="Invalid hover pixels")
        if i:
            gx, gy = guards[i-1]
            if highlighted(im["pixels"], w, (gy-top)*w+gx-left, pitch):
                guard = "BOTH_GUARDS" if guard else ("LEFT_GUARD" if gx < x0 else "ABOVE_GUARD")
    left, top, w, h = boxes[0]
    pixels = parts[0]["image"]["pixels"]
    width, height, count = 0, 0, 0
    middle = 0
    for row in range(rows):
        for col in range(cols):
            offset = (y0-top+row*pitch)*w + x0-left+col*pitch
            if highlighted(pixels, w, offset, pitch):
                width, height = max(width, col+1), max(height, row+1)
                count += 1
                if row == 1:
                    middle += col+1
    # One missing middle cell, all four corners present, no extension below.
    # This is evidence only. The ordinary rectangle remains unverified.
    if ctx.inputs.get("probeMiddle") and not guard and (width, height, count) == (2, 3, 5) and middle in [1, 2]:
        return dict(processId=fg["processId"], capturedAt=f["capturedAt"], width=0, height=0, middleGap=3-middle)
    if guard or width*height != count or not count:
        issue = guard or ("NON_RECTANGULAR" if count else "NO_HIGHLIGHT")
        rejected = dict(processId=fg["processId"], capturedAt=f["capturedAt"], width=0, height=0, issue=issue)
        if ctx.inputs["layout"] == "NORMAL" and guard in ["LEFT_GUARD", "ABOVE_GUARD"] and (width, height, count) == (1, 1, 1):
            rejected["singletonHighlight"] = True
        return rejected
    return {"processId": fg["processId"], "capturedAt": f["capturedAt"], "width": width, "height": height}
