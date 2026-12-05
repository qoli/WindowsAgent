MIN_BANNER_HEIGHT = 24
MIN_DETECTION_CONFIDENCE = 0.60
MIN_RECOGNITION_CONFIDENCE = 0.80
SUBMISSION_PROMPTS = ["THROTTLEZEROSUBMITTING", "SUBMITTINGTOINTERDICTION"]

def canonical_text(text):
    upper = text.upper()
    return "".join([upper[i] for i in range(len(upper)) if upper[i] in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"])

def current_banner(box, region):
    if box["detectionConfidence"] < MIN_DETECTION_CONFIDENCE or box["recognitionConfidence"] < MIN_RECOGNITION_CONFIDENCE:
        return False
    if canonical_text(box["text"]) not in SUBMISSION_PROMPTS:
        return False

    points = box["referencePoints"]
    for point in points:
        if point["x"] < region["x1"] or point["x"] >= region["x2"] or point["y"] < region["y1"] or point["y"] >= region["y2"]:
            return False
    left_height = abs(points[3]["y"] - points[0]["y"])
    right_height = abs(points[2]["y"] - points[1]["y"])
    return max(left_height, right_height) >= MIN_BANNER_HEIGHT

def main(ctx):
    cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
    if cockpit["cockpitHud"]["state"] != "PRESENT":
        return False

    raw = action.call(id="elite-dangerous/interdiction-alert-text-regions", inputs={})
    return any([current_banner(box, ctx.inputs) for box in raw["regions"]])
