ROI_X = 512
ROI_Y = 344
ROI_W = 498
ROI_H = 68
CHECKBOXES = [(529, 354), (987, 354), (529, 403), (987, 403)]
MIN_OUTLINE_CONTRAST = 60
MIN_CHECKED_CONTRAST = 100
MAX_EMPTY_CONTRAST = 20

def red_patch(pixels, x, y, half_width):
    total = 0
    for row in range(y - 2, y + 3):
        offset = (row - ROI_Y) * ROI_W - ROI_X
        for column in range(x - half_width, x + half_width + 1):
            total += pixels[offset + column] // 65536
    return total // (5 * (2 * half_width + 1))

def outlined(pixels, x, y, background, direction):
    for offset in range(8, 13):
        stroke = red_patch(pixels, x + direction * offset, y, 0)
        if abs(stroke - background) >= MIN_OUTLINE_CONTRAST:
            return True
    return False

def main(ctx):
    sample = observer.screen.read_region(x=ROI_X, y=ROI_Y, w=ROI_W, h=ROI_H, sampling="reference")
    space = sample["coordinateSpace"]
    image = sample["image"]
    pixels = image["pixels"]
    if sample["sampling"] != "reference" or space["width"] != 1920 or space["height"] != 1080 or space["fit"] != "centered-16:9":
        return job.fail(code="MARKET_FILTER_EVIDENCE_INVALID", message="expected centered 1920x1080 reference sampling")
    if image["width"] != ROI_W or image["height"] != ROI_H or image["encoding"] != "rgb24-packed" or len(pixels) != ROI_W * ROI_H:
        return job.fail(code="MARKET_FILTER_EVIDENCE_INVALID", message="unexpected checkbox pixel region shape or encoding")

    outline_count = 0
    states = []
    for x, y in CHECKBOXES:
        background = red_patch(pixels, x + 15, y, 2)
        state = None
        if outlined(pixels, x, y, background, -1) and outlined(pixels, x, y, background, 1):
            outline_count += 1
            difference = abs(red_patch(pixels, x, y, 2) - background)
            if difference >= MIN_CHECKED_CONTRAST:
                state = True
            elif difference <= MAX_EMPTY_CONTRAST:
                state = False
        states.append(state)
    return {
        "schemaVersion": 1, "layoutDetected": outline_count == len(CHECKBOXES),
        "options": states, "capturedAt": sample["frame"]["capturedAt"],
    }
