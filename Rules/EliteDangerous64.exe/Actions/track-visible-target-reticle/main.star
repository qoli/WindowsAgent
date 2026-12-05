WIDTH = 252
HEIGHT = 176
LABEL_WORDS = 148
FLOW_WORDS = 336

RESULT = native.struct(fields = [
    {"name": "status", "type": native.i32()},
    {"name": "x", "type": native.i32()},
    {"name": "y", "type": native.i32()},
    {"name": "radius", "type": native.i32()},
    {"name": "contrast", "type": native.i32()},
    {"name": "labelScore", "type": native.i32()},
    {"name": "labelTiles", "type": native.i32()},
    {"name": "flowX", "type": native.i32()},
    {"name": "flowY", "type": native.i32()},
    {"name": "flowSupport", "type": native.i32()},
    {"name": "candidates", "type": native.i32()},
    {"name": "leaderConnected", "type": native.i32()},
    {"name": "label", "type": native.array(native.i32(), LABEL_WORDS)},
    {"name": "flow", "type": native.array(native.i32(), FLOW_WORDS)},
])

REASONS = {
    0: "MULTI_ARC_NOT_VISIBLE",
    1: "TRACK_SEED_AWAITING_NEXT_CAPTURE",
    2: "CURRENT_FRAME_ARC_AND_LABEL_CONFIRMED",
    3: "TRACK_LABEL_NOT_CORROBORATED",
    4: "TRACK_CENTER_AMBIGUOUS",
    5: "TRACK_SEED_LABEL_NOT_VISIBLE",
    6: "TRACK_MOTION_NOT_CORROBORATED",
    7: "TRACK_LABEL_LEADER_DISCONNECTED",
}

def main(ctx):
    hint_x = ctx.inputs["hintX"]
    hint_y = ctx.inputs["hintY"]
    prior = ctx.inputs.get("trackState")
    seed = ctx.inputs.get("seedLabel")
    roi_x = max(0, min(1920 - WIDTH, hint_x - 88))
    roi_y = max(0, min(1080 - HEIGHT, hint_y - 88))
    geometry = [roi_x, roi_y, hint_x - roi_x, hint_y - roi_y]
    if seed == None:
        geometry.extend([0, 0, 0, 0])
    else:
        geometry.extend([seed["left"], seed["top"], seed["right"], seed["bottom"]])
    sample = observer.screen.read_region(x=roi_x, y=roi_y, w=WIDTH, h=HEIGHT, sampling="reference")
    image = sample["image"]
    if sample["sampling"] != "reference" or image["encoding"] != "rgb24-packed" or image["width"] != WIDTH or image["height"] != HEIGHT or len(image["pixels"]) != WIDTH * HEIGHT:
        return job.fail(code="VISIBLE_RETICLE_TRACK_EVIDENCE_INVALID", message="incomplete reference-space reticle crop")

    track = native.load_library("reticle-track").bind(
        name="elite_reticle_track",
        parameters=[
            native.array(native.u32(), WIDTH * HEIGHT),
            native.array(native.i32(), 8),
            native.array(native.i32(), LABEL_WORDS),
            native.array(native.i32(), FLOW_WORDS),
            native.out(RESULT),
        ],
        result=native.i32(),
    )
    result = track.call(
        image["pixels"], geometry,
        [0] * LABEL_WORDS if prior == None else prior["label"],
        [0] * FLOW_WORDS if prior == None else prior["flow"],
    )
    observation = result["out"][0]
    status = observation["status"]
    if result["result"] != 0 or status not in REASONS:
        return job.fail(code="VISIBLE_RETICLE_TRACK_FAILED", message="native tracker rejected its bounded evidence")

    seeded = status == 1
    tracked = status == 2
    measured = seeded or tracked
    if (seeded and seed == None) or (tracked and prior == None):
        return job.fail(code="VISIBLE_RETICLE_TRACK_FAILED", message="native tracker returned an inconsistent observation phase")
    x = observation["x"]
    y = observation["y"]
    if measured and (abs(x - hint_x) > 28 or abs(y - hint_y) > 28 or x < roi_x or x >= roi_x + WIDTH or y < roi_y or y >= roi_y + HEIGHT):
        return job.fail(code="VISIBLE_RETICLE_TRACK_FAILED", message="native tracker returned a center outside the bounded search")
    dx = x - 960
    dy = y - 540
    frame = sample["frame"]
    flow_support = observation["flowSupport"]
    return {
        "schemaVersion": 1,
        "trackStatus": "SEEDED" if seeded else ("TRACKED" if tracked else "UNKNOWN"),
        "target": {
            "state": "DETECTED" if measured else "UNKNOWN",
            "referenceX": x if measured else None,
            "referenceY": y if measured else None,
            "offsetX": dx if measured else None,
            "offsetY": dy if measured else None,
            "centerDistancePixels": math.hypot(dx, dy) if measured else None,
            "reason": REASONS[status],
        },
        "evidence": {
            "algorithm": "MULTI_ARC_PIXEL_FLOW",
            "capturedAt": frame["capturedAt"],
            "processId": frame["foreground"]["processId"],
            "radiusPixels": observation["radius"] if measured else None,
            "arcContrast": observation["contrast"] if measured else None,
            "labelMatchPermille": observation["labelScore"] if tracked else None,
            "labelTiles": observation["labelTiles"] if tracked else 0,
            "leaderConnected": observation["leaderConnected"] == 1,
            "flowX": observation["flowX"] if flow_support > 0 else None,
            "flowY": observation["flowY"] if flow_support > 0 else None,
            "flowSupport": flow_support,
            "arcCandidates": observation["candidates"],
        },
        "trackState": {"label": observation["label"], "flow": observation["flow"]} if measured else None,
    }
