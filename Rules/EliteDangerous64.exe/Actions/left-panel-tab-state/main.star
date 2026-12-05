SAMPLE_SIZE = 4
SELECTED_MINIMUM = 0.75
INACTIVE_MAXIMUM = 0.25
ABSENT_MAXIMUM = 0.25
OUTPUT_SCALE = 10000.0

TAB_POINTS = [
    {"name": "SYSTEM", "x": 328, "y": 295},
    {"name": "NAVIGATION", "x": 475, "y": 302},
    {"name": "TRANSACTIONS", "x": 720, "y": 298},
    {"name": "CONTACTS", "x": 929, "y": 296},
]

HEADER_X = min([point["x"] for point in TAB_POINTS])
HEADER_Y = min([point["y"] for point in TAB_POINTS])
HEADER_WIDTH = max([point["x"] for point in TAB_POINTS]) + SAMPLE_SIZE - HEADER_X
HEADER_HEIGHT = max([point["y"] for point in TAB_POINTS]) + SAMPLE_SIZE - HEADER_Y

def is_highlight(red, green, blue):
    return red >= 180 and green >= 70 and green <= 220 and blue <= 90 and red >= green + 45

def highlight_ratio(point, pixels):
    highlighted = 0
    x = point["x"] - HEADER_X
    y = point["y"] - HEADER_Y
    for row in range(SAMPLE_SIZE):
        start = (y + row) * HEADER_WIDTH + x
        for pixel in pixels[start:start + SAMPLE_SIZE]:
            red = pixel // 65536
            green = (pixel // 256) % 256
            blue = pixel % 256
            if is_highlight(red, green, blue):
                highlighted += 1
    return math.round(float(highlighted) / (SAMPLE_SIZE * SAMPLE_SIZE) * OUTPUT_SCALE) / OUTPUT_SCALE

def physical_bounds(point, viewport, reference):
    left = point["x"] * viewport["width"] // reference["width"]
    top = point["y"] * viewport["height"] // reference["height"]
    right = ((point["x"] + SAMPLE_SIZE) * viewport["width"] + reference["width"] - 1) // reference["width"]
    bottom = ((point["y"] + SAMPLE_SIZE) * viewport["height"] + reference["height"] - 1) // reference["height"]
    return {"left": left + viewport["left"], "top": top + viewport["top"], "width": right - left, "height": bottom - top}

def main(ctx):
    header = observer.screen.read_region(x=HEADER_X, y=HEADER_Y, w=HEADER_WIDTH, h=HEADER_HEIGHT, sampling="reference")
    image = header["image"]
    if header["sampling"] != "reference" or image["width"] != HEADER_WIDTH or image["height"] != HEADER_HEIGHT or image["encoding"] != "rgb24-packed":
        return job.fail(code="LEFT_PANEL_TAB_EVIDENCE_INVALID", message="tab header image shape or encoding is invalid")
    pixels = image["pixels"]
    if len(pixels) != HEADER_WIDTH * HEADER_HEIGHT:
        return job.fail(code="LEFT_PANEL_TAB_EVIDENCE_INVALID", message="tab header pixel count is incomplete")
    frame = header["frame"]
    reference = header["coordinateSpace"]

    samples = {}
    ratios = {}
    selected_tabs = []
    all_absent = True

    for point in TAB_POINTS:
        name = point["name"]
        ratio = highlight_ratio(point, pixels)
        samples[name] = {
            "referenceRegion": {"x": point["x"], "y": point["y"], "w": SAMPLE_SIZE, "h": SAMPLE_SIZE},
            "physicalRegion": physical_bounds(point, header["viewport"], reference),
            "capturedAt": frame["capturedAt"],
            "highlightRatio": ratio,
        }
        ratios[name] = ratio
        if ratio > ABSENT_MAXIMUM:
            all_absent = False
        if ratio >= SELECTED_MINIMUM:
            selected_tabs.append(name)

    state = "UNKNOWN"
    reason = "TAB_HIGHLIGHT_AMBIGUOUS"
    if all_absent:
        state = "ABSENT"
        reason = "LEFT_PANEL_HEADER_ABSENT"
    elif len(selected_tabs) == 1:
        candidate = selected_tabs[0]
        inactive_valid = True
        for name in ratios:
            if name != candidate and ratios[name] > INACTIVE_MAXIMUM:
                inactive_valid = False
        if inactive_valid:
            state = candidate
            reason = candidate + "_POINT_CONFIRMED"
        else:
            reason = "MULTIPLE_TAB_POINTS_AMBIGUOUS"
    elif len(selected_tabs) > 1:
        reason = "MULTIPLE_SELECTED_TAB_POINTS_AMBIGUOUS"

    return {
        "schemaVersion": 3,
        "profile": {
            "width": frame["width"],
            "height": frame["height"],
            "capturedFrom": frame["capturedAt"],
            "capturedThrough": frame["capturedAt"],
        },
        "coordinateSpace": reference,
        "samples": samples,
        "activeTab": {
            "state": state,
            "highlightRatios": ratios,
            "selectedMinimum": SELECTED_MINIMUM,
            "inactiveMaximum": INACTIVE_MAXIMUM,
            "absentMaximum": ABSENT_MAXIMUM,
            "reason": reason,
        },
    }
