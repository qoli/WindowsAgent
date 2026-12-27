# PP-OCR locates the box. Verify the isolated 倉庫 strokes, including the
# space on BOTH sides: the two trailing characters of 公會倉庫 are identical.
def matches(pixels, margins, cx, cy):
    left, right = [], []
    for dy in range(-11, 12):
        i = (cy+dy)*96+cx
        if any(margins[i-35:i-26]) or any(margins[i+27:i+36]):
            return False
        left.append(len([p for p in pixels[i-24:i] if p]))
        right.append(len([p for p in pixels[i+1:i+25] if p]))
    # Roof, left wall and the separated horizontal bars of 倉.
    if max(left[:5]) > 10 or min([left[i] for i in (5, 8, 11, 13, 16, 21)]) < 12:
        return False
    if max([left[i] for i in (9, 12, 15, 19)]) > 9:
        return False
    # The paired long bars and intervening narrow gaps of 庫.
    if min([right[i] for i in (2, 3, 6, 7, 9, 12, 13, 15, 16, 18, 19)]) < 14:
        return False
    if max([right[i] for i in (4, 8, 17, 21)]) > 7:
        return False
    return True

def main(ctx):
    x, y = ctx.inputs["x"], ctx.inputs["y"]
    left, top = (x-48)//4*4, (y-20)//4*4
    s = observer.screen.read_region(x=left*3//4, y=top*3//4, w=72, h=30, sampling="native")
    f, b, im = s["frame"], s["physicalRegion"], s["image"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or (f["width"], f["height"]) != (2560, 1440):
        return job.fail(code="STASH_LABEL_PROFILE", message="Unexpected Steam foreground or dimensions")
    if s["sampling"] != "native" or (b["left"], b["top"], b["width"], b["height"]) != (left, top, 96, 40):
        return job.fail(code="STASH_LABEL_BOX", message="Unexpected label region")
    if im["encoding"] != "rgb24-packed" or im["width"] != 96 or im["height"] != 40 or len(im["pixels"]) != 3840:
        return job.fail(code="STASH_LABEL_PIXELS", message="Bad label pixels")
    mask = [1 if p//65536 > 163 and p//256%256 > 175 and p%256 > 175 else 0 for p in im["pixels"]]
    # Antialiasing can fill narrow gaps on bright translucent backdrops.
    # Require a complete paired profile at one threshold, with the original
    # sensitive margin veto in both cases. Count each alignment only once.
    core = [v and p//256%256 > 195 and p%256 > 195 for v, p in zip(mask, im["pixels"])]
    hits = [dy for dy in range(-3, 4) if matches(mask, mask, x-left, y-top+dy) or
            matches(core, mask, x-left, y-top+dy)]
    return {"processId": fg["processId"], "capturedAt": f["capturedAt"], "matched": len(hits) == 1}
