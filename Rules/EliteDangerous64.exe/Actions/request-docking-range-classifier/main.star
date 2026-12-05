MIN_DETECTION_CONFIDENCE = 0.70
MIN_RECOGNITION_CONFIDENCE = 0.75
THRESHOLD_METERS = 7500.0
WRAPPED_NAME_LEFT_TOLERANCE_PIXELS = 16.0
WRAPPED_NAME_MIN_CENTER_GAP_PIXELS = 12.0
WRAPPED_NAME_MAX_CENTER_GAP_PIXELS = 36.0

UNIT_MULTIPLIERS = {
    "M": 1.0,
    "KM": 1000.0,
    "MM": 1000000.0,
    "LS": 299792458.0,
    "LY": 9460730472580800.0,
}

def is_digit(character):
    return character in "0123456789"

def decimal_value(text):
    parts = text.split(".")
    if len(parts) > 2 or len(parts[0]) == 0:
        return None
    integer = 0
    for index in range(len(parts[0])):
        character = parts[0][index]
        if not is_digit(character):
            return None
        integer = integer * 10 + "0123456789".find(character)
    if len(parts) == 1:
        return float(integer)
    if len(parts[1]) == 0:
        return None
    fraction = 0
    denominator = 1
    for index in range(len(parts[1])):
        character = parts[1][index]
        if not is_digit(character):
            return None
        fraction = fraction * 10 + "0123456789".find(character)
        denominator *= 10
    return float(integer) + float(fraction) / float(denominator)

def recognized_unit(text, index):
    remaining = text[index:]
    for unit in ["KM", "MM", "LS", "LY", "M"]:
        if remaining.startswith(unit):
            return unit
    return None

def distance_candidates(text):
    candidates = []
    numeric = ""
    numeric_separated = False
    numeric_invalid = False
    upper = text.upper()
    for index in range(len(upper)):
        character = upper[index]
        if numeric_invalid:
            if character in " \t":
                numeric_invalid = False
            continue
        if is_digit(character):
            if numeric_separated:
                numeric = ""
            numeric += character
            numeric_separated = False
        elif character == ".":
            if numeric_separated:
                numeric = ""
            numeric += character
            numeric_separated = False
        elif character in " \t":
            if len(numeric) > 0:
                numeric_separated = True
        else:
            unit = recognized_unit(upper, index)
            value = decimal_value(numeric)
            if unit != None and value != None:
                unit_end = index + len(unit)
                if unit_end < len(upper) and upper[unit_end] not in " \t":
                    numeric = ""
                    numeric_invalid = True
                    continue
                candidates.append({
                    "displayText": numeric + unit,
                    "distanceValue": value,
                    "unit": unit,
                    "distanceMeters": value * UNIT_MULTIPLIERS[unit],
                })
            elif len(numeric) > 0 and not numeric_separated:
                numeric_invalid = True
            elif character in "+-" and index + 1 < len(upper) and is_digit(upper[index + 1]):
                numeric_invalid = True
            numeric = ""
            numeric_separated = False
    return candidates

def normalized_name(text):
    upper = text.upper()
    return "".join([upper[index] for index in range(len(upper)) if upper[index] in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"])

def region_box(region):
    points = region["referencePoints"]
    return {
        "left": min([point["x"] for point in points]),
        "right": max([point["x"] for point in points]),
        "top": min([point["y"] for point in points]),
        "bottom": max([point["y"] for point in points]),
    }

def adjacent_lines(upper, lower, line_height):
    gap = lower["top"] - upper["bottom"]
    return upper["top"] < lower["top"] and gap >= -0.25 * line_height and gap <= 1.5 * line_height

def line_height(box):
    return box["bottom"] - box["top"]

def name_match(first, last, text):
    return {
        "text": text,
        "firstBox": region_box(first),
        "lastBox": region_box(last),
        "detectionConfidence": min(first["detectionConfidence"], last["detectionConfidence"]),
        "recognitionConfidence": min(first["recognitionConfidence"], last["recognitionConfidence"]),
    }

def matching_names(regions, expected_target_name):
    words = [normalized_name(word) for word in expected_target_name.split() if normalized_name(word)]
    if not words:
        fail("expectedTargetName must contain ASCII letters or digits")
    qualified = {}
    for region in regions:
        if region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE:
            qualified.setdefault(normalized_name(region["text"]), []).append(region)
    matches = [name_match(region, region, region["text"]) for region in qualified.get("".join(words), [])]
    for split in range(1, len(words)):
        for first in qualified.get("".join(words[:split]), []):
            for last in qualified.get("".join(words[split:]), []):
                match = name_match(first, last, first["text"].strip() + " " + last["text"].strip())
                upper = match["firstBox"]
                lower = match["lastBox"]
                center_gap = (lower["top"] + lower["bottom"] - upper["top"] - upper["bottom"]) / 2.0
                if (
                    abs(upper["left"] - lower["left"]) <= WRAPPED_NAME_LEFT_TOLERANCE_PIXELS and
                    WRAPPED_NAME_MIN_CENTER_GAP_PIXELS <= center_gap and center_gap <= WRAPPED_NAME_MAX_CENTER_GAP_PIXELS and
                    adjacent_lines(upper, lower, max(line_height(upper), line_height(lower)))
                ):
                    matches.append(match)
    return matches

def named_distance_layout(distance_region, name):
    distance = region_box(distance_region)
    first = name["firstBox"]
    last = name["lastBox"]
    upper_height = max(line_height(distance), line_height(first))
    if upper_height > 0 and adjacent_lines(distance, first, upper_height) and abs(distance["right"] - first["right"]) <= upper_height:
        # The upper layout is flush against the name. The orbital altitude
        # scale can have the same right edge with a full text line of gap.
        return "ABOVE" if first["top"] - distance["bottom"] <= 0.5 * upper_height else "SEPARATE_ABOVE"
    lower_height = max(line_height(distance), line_height(last))
    if lower_height > 0 and adjacent_lines(last, distance, lower_height):
        indent = distance["left"] - last["left"]
        if indent >= -0.25 * lower_height and indent <= 2.0 * lower_height:
            return "BELOW"
    return None

def main(ctx):
    raw = ctx.inputs
    expected_target_name = raw.get("expectedTargetName")
    name_matches = [] if expected_target_name == None else matching_names(raw["regions"], expected_target_name)
    name = name_matches[0] if len(name_matches) == 1 else None
    candidates = []
    low_confidence_candidates = 0
    unassociated_upper_range_count = 0
    raw_texts = []
    for index in range(len(raw["regions"])):
        region = raw["regions"][index]
        raw_texts.append(region["text"])
        layout = None
        if expected_target_name != None:
            layout = None if name == None else named_distance_layout(region, name)
            if layout == None:
                continue
        parsed = distance_candidates(region["text"])
        if expected_target_name != None:
            # The forward distance occupies its own text region. A valid
            # numeric suffix inside a misread or merged region is insufficient.
            whole_text = "".join(region["text"].upper().split())
            parsed = [candidate for candidate in parsed if candidate["displayText"] == whole_text]
        confident = region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE
        if layout == "SEPARATE_ABOVE":
            if confident:
                unassociated_upper_range_count += len(parsed)
            continue
        for candidate in parsed:
            if not confident:
                low_confidence_candidates += 1
            else:
                candidate["regionIndex"] = index
                candidate["detectionConfidence"] = region["detectionConfidence"]
                candidate["recognitionConfidence"] = region["recognitionConfidence"]
                candidates.append(candidate)

    state = "UNKNOWN"
    allowed = None
    selected = None
    if len(raw["regions"]) == 0:
        reason = "DISTANCE_REGIONS_MISSING"
    elif expected_target_name != None and len(name_matches) != 1:
        reason = "TARGET_NAME_AMBIGUOUS" if len(name_matches) > 1 else "TARGET_NAME_UNCONFIRMED"
    elif len(candidates) == 0 and low_confidence_candidates > 0:
        reason = "DISTANCE_CONFIDENCE_LOW"
    elif len(candidates) == 0:
        reason = "DISTANCE_TEXT_INVALID"
    elif len(candidates) > 1:
        reason = "DISTANCE_TEXT_AMBIGUOUS"
    else:
        selected = candidates[0]
        if selected["distanceMeters"] < THRESHOLD_METERS:
            state = "ALLOWED"
            allowed = True
            reason = "DISPLAY_DISTANCE_BELOW_THRESHOLD"
        else:
            state = "DENIED"
            allowed = False
            reason = "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"

    return {
        "schemaVersion": 1,
        "distanceSource": "TARGET_LOCK_HUD_OCR" if expected_target_name == None else "FORWARD_NAMED_TARGET_HUD_OCR",
        "profile": {
            "width": raw["evidence"]["frame"]["width"],
            "height": raw["evidence"]["frame"]["height"],
            "capturedAt": raw["evidence"]["capturedAt"],
        },
        "coordinateSpace": raw["evidence"]["coordinateSpace"],
        "region": raw["evidence"]["referenceRegion"],
        "physicalRegion": raw["evidence"]["physicalRegion"],
        "requestDockingRange": {
            "state": state,
            "allowed": allowed,
            "displayText": None if selected == None else selected["displayText"],
            "distanceValue": None if selected == None else selected["distanceValue"],
            "unit": None if selected == None else selected["unit"],
            "distanceMeters": None if selected == None else selected["distanceMeters"],
            "thresholdMeters": THRESHOLD_METERS,
            "comparison": "LT",
            "evidence": {
                "reason": reason,
                "rawTexts": raw_texts,
                "regionCount": len(raw["regions"]),
                "candidateCount": len(candidates),
                "lowConfidenceCandidateCount": low_confidence_candidates,
                "unassociatedUpperRangeCount": unassociated_upper_range_count,
                "selectedRegionIndex": None if selected == None else selected["regionIndex"],
                "detectionConfidence": None if selected == None else selected["detectionConfidence"],
                "recognitionConfidence": None if selected == None else selected["recognitionConfidence"],
                "minimumDetectionConfidence": MIN_DETECTION_CONFIDENCE,
                "minimumRecognitionConfidence": MIN_RECOGNITION_CONFIDENCE,
                "expectedTargetName": expected_target_name,
                "matchedTargetName": None if name == None else name["text"],
                "targetNameDetectionConfidence": None if name == None else name["detectionConfidence"],
                "targetNameRecognitionConfidence": None if name == None else name["recognitionConfidence"],
            },
        },
        "evidence": {"models": raw["models"], "timing": raw["timing"]},
    }
