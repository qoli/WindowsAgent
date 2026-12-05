CAPTURE_X = 976
CAPTURE_Y = 448
CAPTURE_WIDTH = 177
CAPTURE_HEIGHT = 360
RECTIFIED_ROWS = 176
STRIP_COUNT = 4
SAMPLES_PER_STRIP = 16
STRIP_START = 0.61
STRIP_WIDTH = 0.20
MIN_SUPPORTING_STRIPS = 3
MIN_ROW_HEIGHT = 8
MAX_ROW_HEIGHT = 25

# The corners are the list body, excluding its header and the controls to its left.
LIST_CORNERS = [(445.5, 478.5), (1276.5, 444.0), (1291.5, 777.0), (469.5, 856.5)]

def list_projection():
    # Homography from the unit square to the list in reference coordinates.
    p0, p1, p2, p3 = LIST_CORNERS
    dx1, dy1 = p1[0] - p2[0], p1[1] - p2[1]
    dx2, dy2 = p3[0] - p2[0], p3[1] - p2[1]
    dx3, dy3 = p0[0] - p1[0] + p2[0] - p3[0], p0[1] - p1[1] + p2[1] - p3[1]
    determinant = dx1 * dy2 - dx2 * dy1
    g = (dx3 * dy2 - dx2 * dy3) / determinant
    h = (dx1 * dy3 - dx3 * dy1) / determinant
    return (
        p1[0] - p0[0] + g * p1[0], p3[0] - p0[0] + h * p3[0], p0[0],
        p1[1] - p0[1] + g * p1[1], p3[1] - p0[1] + h * p3[1], p0[1],
        g, h,
    )

def project(transform, u, v):
    a, b, c, d, e, f, g, h = transform
    denominator = g * u + h * v + 1.0
    return ((a * u + b * v + c) / denominator, (d * u + e * v + f) / denominator)

def orange_value(pixel):
    red = pixel // 65536
    green = pixel // 256 % 256
    blue = pixel % 256
    value = max(red, green, blue)
    chroma = value - min(red, green, blue)
    if chroma == 0 or 255 * chroma < 96 * value:
        return 0
    # The orange HSV hue range straddles red at the seam. Compare the
    # channels directly to avoid a conversion for each sample.
    if red == value and (green >= blue or 5 * (blue - green) < chroma):
        return value
    if green == value and 5 * (red - blue) > 4 * chroma:
        return value
    return 0

def sample_profiles(pixels, transform):
    profiles = []
    for strip in range(STRIP_COUNT):
        columns = [
            STRIP_START + STRIP_WIDTH * (strip * SAMPLES_PER_STRIP + sample + 0.5) / (STRIP_COUNT * SAMPLES_PER_STRIP)
            for sample in range(SAMPLES_PER_STRIP)
        ]
        profile = []
        for y in range(RECTIFIED_ROWS):
            values = []
            v = float(y) / (RECTIFIED_ROWS - 1)
            for u in columns:
                x, source_y = project(transform, u, v)
                pixel_x = int(x + 0.5) - CAPTURE_X
                pixel_y = int(source_y + 0.5) - CAPTURE_Y
                values.append(orange_value(pixels[pixel_y * CAPTURE_WIDTH + pixel_x]))
            # Sparse bright fragments leave this part of the strip dark.
            profile.append(sorted(values)[(SAMPLES_PER_STRIP - 1) * 36 // 100])
        profiles.append(profile)
    return profiles

def median(values):
    ordered = sorted(values)
    return (ordered[(len(ordered) - 1) // 2] + ordered[len(ordered) // 2]) / 2.0

def band_contrast(profiles, start, end):
    contrasts = []
    for profile in profiles:
        neighbours = profile[max(0, start - 8):max(0, start - 1)] + profile[min(RECTIFIED_ROWS, end + 1):min(RECTIFIED_ROWS, end + 8)]
        contrasts.append(median(profile[start:end]) - median(neighbours))
    return median(contrasts)

def find_bands(profiles):
    baselines = [median(profile) for profile in profiles]
    bands = []
    start = None
    for y in range(RECTIFIED_ROWS + 1):
        supporting_strips = 0
        if y < RECTIFIED_ROWS:
            for strip in range(STRIP_COUNT):
                value = profiles[strip][y]
                baseline = baselines[strip]
                if value - baseline >= 32 and 100 * (value + 12) >= 168 * (baseline + 12):
                    supporting_strips += 1
        if supporting_strips >= MIN_SUPPORTING_STRIPS:
            if start == None:
                start = y
        elif start != None:
            height = y - start
            if height >= MIN_ROW_HEIGHT and height <= MAX_ROW_HEIGHT:
                contrast = band_contrast(profiles, start, y)
                if contrast >= 25:
                    bands.append((start, y, contrast))
            start = None
    return bands

def row_geometry(transform, band):
    start, end, contrast = band
    top = max(0.0, (start - 0.5) / (RECTIFIED_ROWS - 1))
    bottom = min(1.0, (end - 0.5) / (RECTIFIED_ROWS - 1))
    points = []
    for u, v in [(0.0, top), (1.0, top), (1.0, bottom), (0.0, bottom)]:
        x, y = project(transform, u, v)
        points.append({"x": x, "y": y})
    return {"start": start, "end": end, "contrast": contrast, "referencePoints": points}

def main(ctx):
    sample = observer.screen.read_region(x=CAPTURE_X, y=CAPTURE_Y, w=CAPTURE_WIDTH, h=CAPTURE_HEIGHT, sampling="reference")
    image = sample["image"]
    if sample["sampling"] != "reference" or image["encoding"] != "rgb24-packed" or image["width"] != CAPTURE_WIDTH or image["height"] != CAPTURE_HEIGHT or len(image["pixels"]) != CAPTURE_WIDTH * CAPTURE_HEIGHT:
        return job.fail(code="NAVIGATION_FOCUSED_ROW_EVIDENCE_INVALID", message="Navigation focus strip does not match the reference capture")
    transform = list_projection()
    bands = find_bands(sample_profiles(image["pixels"], transform))
    frame = sample["frame"]
    row = row_geometry(transform, bands[0]) if len(bands) == 1 else None
    return {
        "schemaVersion": 1,
        "state": "FOCUSED" if row != None else "UNKNOWN",
        "reason": "UNIQUE_HIGHLIGHT_BAND" if row != None else ("FOCUSED_ROW_NOT_UNIQUE" if bands else "FOCUSED_ROW_NOT_VISIBLE"),
        "candidateCount": len(bands),
        "row": row,
        "evidence": {
            "capturedAt": frame["capturedAt"],
            "frame": {"width": frame["width"], "height": frame["height"], "foreground": frame["foreground"]},
        },
    }
