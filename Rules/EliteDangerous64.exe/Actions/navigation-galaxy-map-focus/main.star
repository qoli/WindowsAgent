SAMPLE_SIZE = 4
HIGHLIGHT_MINIMUM = 12
LIST_HEIGHT = 410
LIST_HIGHLIGHT_ROWS = 12
BUTTON_POINTS = [
    ("SET_FILTERS", 335, 450),
    ("CLEAR_FILTERS", 339, 515),
    ("GALAXY_MAP", 356, 738),
    ("SYSTEM_MAP", 361, 823),
]
BUTTONS_X = min([x for _, x, _ in BUTTON_POINTS])
BUTTONS_Y = min([y for _, _, y in BUTTON_POINTS])
BUTTONS_WIDTH = max([x for _, x, _ in BUTTON_POINTS]) + SAMPLE_SIZE - BUTTONS_X
BUTTONS_HEIGHT = max([y for _, _, y in BUTTON_POINTS]) + SAMPLE_SIZE - BUTTONS_Y

def is_highlight(pixel):
    red = pixel // 65536
    green = (pixel // 256) % 256
    blue = pixel % 256
    return red >= 180 and green >= 70 and green <= 220 and blue <= 90 and red >= green + 45

def sample_region(x, y, width, height):
    sample = observer.screen.read_region(x=x, y=y, w=width, h=height, sampling="reference")
    image = sample["image"]
    if sample["sampling"] != "reference" or image["width"] != width or image["height"] != height or image["encoding"] != "rgb24-packed" or len(image["pixels"]) != width * height:
        return job.fail(code="NAVIGATION_MAP_FOCUS_EVIDENCE_INVALID", message="navigation focus region shape or encoding is invalid")
    return sample

def highlight_count(pixels, width, x, y):
    count = 0
    for row in range(SAMPLE_SIZE):
        start = (y + row) * width + x
        for pixel in pixels[start:start + SAMPLE_SIZE]:
            if is_highlight(pixel):
                count += 1
    return count

def longest_list_highlight(sample):
    pixels = sample["image"]["pixels"]
    run = 0
    longest = 0
    for index in range(0, len(pixels), SAMPLE_SIZE):
        row = pixels[index:index + SAMPLE_SIZE]
        if all([is_highlight(pixel) for pixel in row]):
            run += 1
            longest = max(longest, run)
        else:
            run = 0
    return longest

def main(ctx):
    nav_tab = sample_region(475, 302, SAMPLE_SIZE, SAMPLE_SIZE)
    captured_at = nav_tab["frame"]["capturedAt"]
    nav_count = highlight_count(nav_tab["image"]["pixels"], SAMPLE_SIZE, 0, 0)
    samples = {"NAVIGATION": nav_count}
    focus = []
    if nav_count >= HIGHLIGHT_MINIMUM:
        buttons = sample_region(BUTTONS_X, BUTTONS_Y, BUTTONS_WIDTH, BUTTONS_HEIGHT)
        for name, x, y in BUTTON_POINTS:
            count = highlight_count(buttons["image"]["pixels"], BUTTONS_WIDTH, x - BUTTONS_X, y - BUTTONS_Y)
            samples[name] = count
            if count >= HIGHLIGHT_MINIMUM:
                focus.append(name)
        strip = sample_region(520, 432, SAMPLE_SIZE, LIST_HEIGHT)
        captured_at = strip["frame"]["capturedAt"]
        list_rows = longest_list_highlight(strip)
        samples["LIST_ROWS"] = list_rows
        if list_rows >= LIST_HIGHLIGHT_ROWS:
            focus.append("LIST")
    return {"schemaVersion": 1, "state": focus[0] if len(focus) == 1 else "UNKNOWN", "capturedAt": captured_at, "samples": samples}
