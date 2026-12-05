WIDTH = 256
HEIGHT = 144
PIXEL_COUNT = WIDTH * HEIGHT
REFERENCE_SCALE = 7.5
LIBRARY = "sphere-cv"
OK = 0

SPHERE_RESULT = native.struct(fields = [
    {"name": "state", "type": native.u32()},
    {"name": "control", "type": native.u32()},
    {"name": "centerXMilli", "type": native.i32()},
    {"name": "centerYMilli", "type": native.i32()},
    {"name": "radiusMilli", "type": native.u32()},
    {"name": "signedClearanceMilli", "type": native.i32()},
    {"name": "confidencePermille", "type": native.u32()},
    {"name": "occupiedAngularBins", "type": native.u32()},
    {"name": "inlierCount", "type": native.u32()},
    {"name": "boundaryPointCount", "type": native.u32()},
    {"name": "medianResidualMilli", "type": native.u32()},
    {"name": "otsuThreshold", "type": native.u32()},
    {"name": "blackPermille", "type": native.u32()},
    {"name": "whitePermille", "type": native.u32()},
    {"name": "candidateCount", "type": native.u32()},
])

CONTROLS = {
    1: "PITCH_UP", 2: "PITCH_DOWN", 3: "YAW_LEFT", 4: "YAW_RIGHT",
    5: "PITCH_UP_YAW_LEFT", 6: "PITCH_UP_YAW_RIGHT",
    7: "PITCH_DOWN_YAW_LEFT", 8: "PITCH_DOWN_YAW_RIGHT",
}

LIMB_REFERENCE_WIDTH = 1920
LIMB_STRIP_Y = [44, 134, 224, 314, 404, 494, 584, 674, 764]
LIMB_STRIP_HEIGHT = 3
LIMB_CELL_WIDTH = 120
LIMB_PIXEL_STRIDE = 15
LIMB_COLUMNS = LIMB_REFERENCE_WIDTH // LIMB_CELL_WIDTH
LIMB_CELL_SAMPLES = (LIMB_CELL_WIDTH // LIMB_PIXEL_STRIDE) * LIMB_STRIP_HEIGHT
LIMB_TOTAL_SAMPLES = (LIMB_REFERENCE_WIDTH // LIMB_PIXEL_STRIDE) * LIMB_STRIP_HEIGHT * len(LIMB_STRIP_Y)

def is_luminous(pixel):
    red = pixel // 65536
    green = (pixel // 256) % 256
    blue = pixel % 256
    return red >= 205 or (green >= 180 and blue >= 120) or (blue >= 215 and green >= 110)

def observe_stellar_limb():
    count = 0
    x_sum = 0
    left_edge = False
    right_edge = False
    first_capture = None
    last_capture = None
    dense_cells = {}
    for y in LIMB_STRIP_Y:
        strip = observer.screen.read_region(x=0, y=y, w=LIMB_REFERENCE_WIDTH, h=LIMB_STRIP_HEIGHT, sampling="reference")
        image = strip["image"]
        pixels = image["pixels"]
        if image["width"] != LIMB_REFERENCE_WIDTH or image["height"] != LIMB_STRIP_HEIGHT or image["encoding"] != "rgb24-packed" or len(pixels) != LIMB_REFERENCE_WIDTH * LIMB_STRIP_HEIGHT:
            return job.fail(code="STELLAR_LIMB_EVIDENCE_INVALID", message="stellar limb requires each full-width RGB reference strip")
        last_capture = strip["frame"]["capturedAt"]
        if first_capture == None:
            first_capture = last_capture
        for x in range(0, LIMB_REFERENCE_WIDTH, LIMB_CELL_WIDTH):
            cell_count = 0
            cell_x_sum = 0
            for row in range(LIMB_STRIP_HEIGHT):
                row_start = row * LIMB_REFERENCE_WIDTH
                for column in range(x + LIMB_PIXEL_STRIDE // 2, x + LIMB_CELL_WIDTH, LIMB_PIXEL_STRIDE):
                    if is_luminous(pixels[row_start + column]):
                        cell_count += 1
                        cell_x_sum += column
            if cell_count * 2 >= LIMB_CELL_SAMPLES:
                dense_cells[(y, x)] = (cell_count, cell_x_sum)
    strip_spacing = LIMB_STRIP_Y[1] - LIMB_STRIP_Y[0]
    for (y, x), (cell_count, cell_x_sum) in dense_cells.items():
        has_neighbor = (
            (y - strip_spacing, x) in dense_cells or (y + strip_spacing, x) in dense_cells or
            (y, x - LIMB_CELL_WIDTH) in dense_cells or (y, x + LIMB_CELL_WIDTH) in dense_cells
        )
        if has_neighbor:
            count += cell_count
            x_sum += cell_x_sum
            left_edge = left_edge or x == 0
            right_edge = right_edge or x == (LIMB_COLUMNS - 1) * LIMB_CELL_WIDTH
    return {
        "schemaVersion": 1,
        "stellarLimb": {
            "state": "VISIBLE" if count > 0 else "LOW_SIGNAL",
            "centerColumn": float(x_sum) / float(count) / REFERENCE_SCALE if count > 0 else None,
            "coveragePermille": count * 1000 // LIMB_TOTAL_SAMPLES,
            "leftEdge": left_edge,
            "rightEdge": right_edge,
            "firstCapturedAt": first_capture,
            "capturedAt": last_capture,
        },
    }

def main(ctx):
    if ctx.inputs.get("mode") == "STELLAR_LIMB":
        return observe_stellar_limb()
    sample = observer.screen.read_region(x=0, y=0, w=WIDTH, h=HEIGHT, sampling="reference")
    library = native.load_library(LIBRARY)
    analyze = library.bind(
        name="elite_supercruise_sphere_analyze",
        parameters=[native.array(native.u32(), PIXEL_COUNT), native.u32(), native.u32(), native.out(SPHERE_RESULT)],
        result=native.i32(),
    )
    called = analyze.call(sample["image"]["pixels"], WIDTH, HEIGHT)
    if called["result"] != OK:
        return job.fail(code="SPHERE_CV_FAILED", message="sphere CV rejected the current reference frame")
    result = called["out"][0]
    detected = result["state"] == 1
    state = "DETECTED" if detected else ("ABSENT" if result["state"] == 2 else "UNKNOWN")
    control = CONTROLS.get(result["control"])
    return {
        "schemaVersion": 1,
        "sphere": {
            "state": state,
            "centerX": float(result["centerXMilli"]) * REFERENCE_SCALE / 1000.0 if detected else None,
            "centerY": float(result["centerYMilli"]) * REFERENCE_SCALE / 1000.0 if detected else None,
            "radiusPixels": float(result["radiusMilli"]) * REFERENCE_SCALE / 1000.0 if detected else None,
            "signedLimbClearancePixels": float(result["signedClearanceMilli"]) * REFERENCE_SCALE / 1000.0 if detected else None,
            "confidencePermille": result["confidencePermille"],
            "occupiedAngularBins": result["occupiedAngularBins"],
            "inlierCount": result["inlierCount"],
            "boundaryPointCount": result["boundaryPointCount"],
            "medianResidualPixels": float(result["medianResidualMilli"]) * REFERENCE_SCALE / 1000.0 if detected else None,
            "candidateCount": result["candidateCount"],
            "reason": "CURRENT_FRAME_SPHERE_CONFIRMED" if detected else ("CURRENT_FRAME_NO_SPHERE_CANDIDATE" if state == "ABSENT" else "CURRENT_FRAME_SPHERE_AMBIGUOUS"),
        },
        "direction": {
            "state": "READY" if detected and control != None else "UNKNOWN",
            "control": control,
            "reason": "MOVE_AWAY_FROM_CURRENT_SPHERE_CENTER" if detected and control != None else "SPHERE_DIRECTION_NOT_AVAILABLE",
        },
        "evidence": {
            "sampling": "reference", "width": WIDTH, "height": HEIGHT,
            "capturedAt": sample["frame"]["capturedAt"],
            "algorithm": "GAUSSIAN_9X9_OTSU_ROBUST_CIRCLE_REFERENCE_256X144",
            "otsuThreshold": result["otsuThreshold"],
            "blackPermille": result["blackPermille"], "whitePermille": result["whitePermille"],
        },
    }
