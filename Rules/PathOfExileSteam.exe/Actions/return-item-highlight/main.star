# One native batch. For a rectangular highlight, four adjacent cells
# suffice to reject an interior origin or a larger placement.
X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]

def highlight(im, size):
    pixels = im["pixels"]
    if im["encoding"] != "rgb24-packed" or im["width"] != size or im["height"] != size or len(pixels) != size*size:
        return job.fail(code="RETURN_PIXELS", message="Invalid native cell")
    # Stay inside the rim despite alignment to four native pixels.
    hits, spread = 0, [0, 0, 0, 0]
    half = size//2
    for y in range(2, size-2, 2):
        for x in range(2, size-2, 2):
            p = pixels[y*size+x]
            r, g, b = p//65536, p//256%256, p%256
            if r < 50 and g >= 42 and g-r > 30 and g-b > 25:
                hits += 1
                spread[(2 if y >= half else 0)+(1 if x >= half else 0)] += 1
    # Reject weak boundary evidence as ambiguous, never as clear.
    if hits >= size*size//64 and len([q for q in spread if q >= 3]) >= 3:
        return "GREEN"
    return "CLEAR" if hits <= 2 else "UNKNOWN"

def main(ctx):
    a = ctx.inputs
    bag = a["layout"] == "BACKPACK"
    n = 24 if a["layout"] == "QUAD" else 12
    rows = 5 if bag else n
    x, y, w, h = a["column"]-1, a["row"]-1, a["width"], a["height"]
    if x+w > n or y+h > rows:
        return job.fail(code="RETURN_BOUNDS", message="Rectangle outside panel")
    cells = [(i, j) for j in range(y, y+h) for i in range(x, x+w)]
    for i, j in [(x-1, y), (x+w, y), (x, y-1), (x, y+h)]:
        if i >= 0 and i < n and j >= 0 and j < rows:
            cells.append((i, j))
    size = 32 if n == 24 else 64
    pitch = 840//n
    boxes = []
    for i, j in cells:
        cx = X[i] if bag else 23+pitch//2+i*pitch
        cy = Y[j] if bag else 168+(pitch+1)//2+j*pitch
        boxes.append(((cx+2)//4*4-size//2, (cy+2)//4*4-size//2))
    refs = [dict(x=l*3//4, y=t*3//4, w=size*3//4, h=size*3//4) for l, t in boxes]
    result = observer.screen.read_regions(regions=refs, sampling="native")
    frame, parts = result["frame"], result["regions"]
    fg = frame["foreground"]
    if (not fg["processId"] or fg["executableName"].lower() != "pathofexilesteam.exe" or
        (frame["width"], frame["height"]) != (2560, 1440) or result["sampling"] != "native" or len(parts) != len(boxes)):
        return job.fail(code="RETURN_PROFILE", message="Unexpected foreground or native batch")
    matches = True
    for i, part in enumerate(parts):
        b = part["physicalRegion"]
        if (b["left"], b["top"]) != boxes[i] or b["width"] != size or b["height"] != size:
            return job.fail(code="RETURN_REGION", message="Cell mapping mismatch")
        if highlight(part["image"], size) != ("GREEN" if i < w*h else "CLEAR"):
            matches = False
    return dict(processId=fg["processId"], source="resident-wgc", capturedAt=frame["capturedAt"], matches=matches)
