# Binary stroke profiles of the 9, 1 and confirmation tick.
NINE = [0, 0, 0, 0, 4128768, 8355840, 14794752, 12697600, 12632064, 29409280, 29409280, 29474816, 32735232, 33521664, 30277632, 12582912, 12582912, 14680064, 6324224, 8372224, 2064384, 0, 0, 0, 0]
ONE = [0, 0, 0, 0, 14336, 15872, 15872, 12288, 12288, 12288, 12288, 12288, 12288, 12288, 12288, 12288, 12288, 12288, 12288, 130816, 130816, 0, 0, 0, 0]
TICK = [0, 0, 0, 117440512, 62914560, 66060288, 33030144, 16515072, 8257536, 4128768, 2064444, 2081272, 1048560, 524256, 262080, 262016, 130816, 65024, 32256, 15360, 14336, 4096, 0, 0]

def match(pixels, x, y, width, rows, tolerance):
    error = 0
    for j,bits in enumerate(rows):
        for i in range(width):
            lit = pixels[(y+j)*320+x+i]//256%256 > 150
            if lit != bool((bits >> i) & 1):
                error += 1
                if error > tolerance:
                    return False
    return True

def main(ctx):
    obs = observer.screen.read_region(x=276, y=105, w=240, h=90, sampling="native")
    f,b,im = obs["frame"], obs["physicalRegion"], obs["image"]
    fg = f["foreground"]
    if (fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"] or
        (f["width"], f["height"]) != (2560,1440) or obs["sampling"] != "native" or
        (b["left"], b["top"], b["width"], b["height"]) != (368,140,320,120) or
        im["encoding"] != "rgb24-packed" or (im["width"],im["height"],len(im["pixels"])) != (320,120,38400)):
        return job.fail(code="SOCKETABLE_VIEW",message="Invalid split frame")
    p = im["pixels"]
    ok = match(p,24,0,26,NINE,5) and match(p,260,0,28,ONE,4) and match(p,268,82,28,TICK,16)
    return dict(processId=fg["processId"],capturedAt=f["capturedAt"],source="resident-wgc",state="NINE_ONE" if ok else "UNKNOWN")
