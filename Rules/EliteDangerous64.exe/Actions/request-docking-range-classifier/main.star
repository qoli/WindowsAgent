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

def region_box(region, point_key = "referencePoints"):
    points = region[point_key]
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

def name_match(first, last, text, point_key):
    return {
        "text": text,
        "firstBox": region_box(first, point_key),
        "lastBox": region_box(last, point_key),
        "detectionConfidence": min(first["detectionConfidence"], last["detectionConfidence"]),
        "recognitionConfidence": min(first["recognitionConfidence"], last["recognitionConfidence"]),
    }

def matching_names(regions, expected_target_name, point_key = "referencePoints"):
    words = [normalized_name(word) for word in expected_target_name.split() if normalized_name(word)]
    if not words:
        fail("expectedTargetName must contain ASCII letters or digits")
    qualified = {}
    for region in regions:
        if region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE:
            qualified.setdefault(normalized_name(region["text"]), []).append(region)
    matches = [name_match(region, region, region["text"], point_key) for region in qualified.get("".join(words), [])]
    for split in range(1, len(words)):
        for first in qualified.get("".join(words[:split]), []):
            for last in qualified.get("".join(words[split:]), []):
                match = name_match(first, last, first["text"].strip() + " " + last["text"].strip(), point_key)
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

def named_distance_layout(distance_region, name, point_key = "referencePoints"):
    distance = region_box(distance_region, point_key)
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

def complete_distances(text):
    whole_text = "".join(text.upper().split())
    return [candidate for candidate in distance_candidates(text) if candidate["displayText"] == whole_text]


def first_adjacent_range_text(text):
    # A joined second range can inflate the detector box into the altitude row.
    # The prefix is only used to size the crop, never as a distance value.
    upper = "".join(text.upper().split())
    for index in range(1, len(upper)):
        unit = recognized_unit(upper, index)
        if unit != None:
            end = index + len(unit)
            if end < len(upper) and is_digit(upper[end]):
                return upper[:end]
    return None


def contains_digits(text):
    return any([is_digit(text[index]) for index in range(len(text))])


def nearest(value):
    return int(value + 0.5)


def upper_edge(value):
    edge = int(value)
    return edge + 1 if value > edge else edge


def choose_named_crop(raw):
    regions = raw["candidates"]
    if not regions:
        return {"crop": None, "reason": "DISTANCE_REGIONS_MISSING"}
    names = matching_names(regions, raw["parameters"]["targetName"], "points")
    if len(names) != 1:
        return {"crop": None, "reason": "TARGET_NAME_AMBIGUOUS" if names else "TARGET_NAME_UNCONFIRMED"}
    name = names[0]
    last = name["lastBox"]
    name_height = line_height(last)
    # The below-name digit row starts after the underline, before the timer.
    below_top = nearest(last["top"] + 0.35 * name_height + 21)
    below_height = 18
    choices = []
    for index in range(len(regions)):
        region = regions[index]
        layout = named_distance_layout(region, name, "points")
        if layout not in ("ABOVE", "BELOW") or not contains_digits(region["text"]):
            continue
        box = region_box(region, "points")
        prefix = first_adjacent_range_text(region["text"])
        # Below the name the first line must overlap the anchored strip. This
        # excludes the timer even when its colon disappears in the broad OCR.
        if layout == "BELOW" and (box["top"] > below_top + 0.5 * below_height or box["bottom"] <= below_top):
            if not complete_distances(region["text"]):
                continue
            layout = "BOX_BELOW"
        if region["detectionConfidence"] < MIN_DETECTION_CONFIDENCE and (layout != "BELOW" or prefix == None):
            continue
        choices.append((index, box, layout, prefix))
    if len(choices) != 1:
        return {"crop": None, "reason": "DISTANCE_TEXT_AMBIGUOUS" if choices else "DISTANCE_TEXT_INVALID"}
    index, box, layout, prefix = choices[0]
    if layout != "BELOW":
        left, top = int(box["left"]), int(box["top"])
        right, bottom = upper_edge(box["right"]), upper_edge(box["bottom"])
        reason = "ADJACENT_ABOVE" if layout == "ABOVE" else "ADJACENT_BELOW"
    else:
        left = min(nearest(last["left"] + 0.5 * name_height), int(box["left"]))
        top, bottom = below_top, below_top + below_height
        right = min(raw["window"]["width"], nearest(box["right"]) + 1)
        if prefix != None:
            # A six-character decimal readout occupies about 62 pixels here.
            # Terminate before the joined second number rather than reading it.
            right = min(right, nearest(box["left"]) + 10 * len(prefix) + 2)
        reason = "ANCHORED_BELOW"
    if left < 0 or top < 0 or right > raw["window"]["width"] or bottom > raw["window"]["height"] or left >= right or top >= bottom:
        return {"crop": None, "reason": "DISTANCE_CROP_UNAVAILABLE"}
    return {"crop": {"x": left, "y": top, "w": right - left, "h": bottom - top}, "regionIndex": index, "reason": reason}


def main(ctx):
    raw = ctx.inputs
    if "window" in raw:
        return choose_named_crop(raw)
    expected_target_name = raw.get("expectedTargetName")
    name_matches = [] if expected_target_name == None else matching_names(raw["regions"], expected_target_name)
    name = name_matches[0] if len(name_matches) == 1 else None
    candidates = []
    low_confidence_candidates = 0
    unassociated_upper_range_count = 0
    raw_texts = []
    refinement = raw["evidence"].get("lineRefinement") if expected_target_name != None else None
    for index in range(len(raw["regions"])):
        region = raw["regions"][index]
        raw_texts.append(region["text"])
        layout = None
        if expected_target_name != None:
            layout = None if name == None else named_distance_layout(region, name)
            if layout == None:
                continue
        detection_ok = region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE
        text, recognition_confidence = region["text"], region["recognitionConfidence"]
        if layout == "SEPARATE_ABOVE":
            if detection_ok and recognition_confidence >= MIN_RECOGNITION_CONFIDENCE:
                unassociated_upper_range_count += len(complete_distances(text))
            continue
        if refinement != None:
            reading = refinement.get("observation")
            if reading == None or refinement.get("regionIndex") != index:
                continue
            if reading["evidence"]["artifactId"] != raw["evidence"]["artifactId"]:
                fail("refined distance belongs to a different captured frame")
            text, recognition_confidence = reading["text"], reading["confidence"]
            if layout == "BELOW" and refinement["reason"] == "ANCHORED_BELOW" and first_adjacent_range_text(region["text"]) != None:
                # The exact name locates this strip. The merged detector box
                # contributes geometry and its original confidence for audit.
                detection_ok = True
        parsed = distance_candidates(text) if expected_target_name == None else complete_distances(text)
        confident = detection_ok and recognition_confidence >= MIN_RECOGNITION_CONFIDENCE
        for candidate in parsed:
            if not confident:
                low_confidence_candidates += 1
            else:
                candidate["regionIndex"] = index
                candidate["detectionConfidence"] = region["detectionConfidence"]
                candidate["recognitionConfidence"] = recognition_confidence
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
        reason = refinement["reason"] if refinement != None and "observation" not in refinement else "DISTANCE_TEXT_INVALID"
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

    evidence = {"models": raw["models"], "timing": raw["timing"]}
    if refinement != None:
        evidence["lineRefinement"] = refinement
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
        "evidence": evidence,
    }
