# A single item changes every cell of its footprint to the same translucent
# green. Measure the background around the icon, never the item's name.
def highlighted(pixels, stride, start, pitch):
    hits = 0
    for y in range(2, pitch-2, 2):
        for i in range(start+y*stride+2, start+y*stride+pitch-2, 2):
            p = pixels[i]
            g = p//256%256
            if p//65536 < 25 and p%256 < 25 and g >= 42 and g <= 90:
                hits += 1
    return hits*80 >= pitch*pitch

def main(ctx):
    n = 24 if ctx.inputs["layout"] == "QUAD" else 12
    x, y = ctx.inputs["column"]-1, ctx.inputs["row"]-1
    if x >= n or y >= n:
        return job.fail(code="STASH_COORDINATE", message="Cell outside page")
    pitch = 840//n
    x0, y0 = 22+x*pitch, 168+y*pitch
    left, top = x0//4*4, y0//4*4
    cols, rows = min(2, n-x), min(4, n-y)
    w = (x0-left+pitch*cols+3)//4*4
    h = (y0-top+pitch*rows+3)//4*4
    s = observer.screen.read_region(x=left*3//4, y=top*3//4, w=w*3//4, h=h*3//4, sampling="native")
    f, b, im = s["frame"], s["physicalRegion"], s["image"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or (f["width"], f["height"]) != (2560, 1440):
        return job.fail(code="STASH_FOOTPRINT_PROFILE", message="Unexpected Steam foreground or dimensions")
    if s["sampling"] != "native" or (b["left"], b["top"], b["width"], b["height"]) != (left, top, w, h):
        return job.fail(code="STASH_FOOTPRINT_BOX", message="Unexpected hover region")
    if im["encoding"] != "rgb24-packed" or im["width"] != w or im["height"] != h or len(im["pixels"]) != w*h:
        return job.fail(code="STASH_FOOTPRINT_PIXELS", message="Invalid hover pixels")
    width, height, count = 0, 0, 0
    for row in range(rows):
        for col in range(cols):
            offset = (y0-top+row*pitch)*w + x0-left+col*pitch
            if highlighted(im["pixels"], w, offset, pitch):
                width, height = max(width, col+1), max(height, row+1)
                count += 1
    if width*height != count:
        width, height = 0, 0
    return {"processId": fg["processId"], "capturedAt": f["capturedAt"], "width": width, "height": height}
