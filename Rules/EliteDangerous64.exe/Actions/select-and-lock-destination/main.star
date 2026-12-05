UI_SETTLE_MS = 1000
OBSERVATION_SETTLE_MS = 250
STABLE_ATTEMPTS = 4
MAX_PANEL_CYCLES = 3
MAX_UNKNOWN_PANEL_PROBES = 2
MAX_NAVIGATION = 8
MIN_DETECTION_CONFIDENCE = 0.45
MIN_RECOGNITION_CONFIDENCE = 0.60
MIN_TEXT_SIMILARITY = 0.75
MIN_TEXT_MARGIN = 0.15
LIST_MIN_Y = 320.0
LIST_MAX_Y = 760.0
LIST_MAX_X = 920.0

def emit_update(phase, target_name, target_state, observation, command, panel_cycles, navigation_count, opened_panel):
    stream.emit(
        type="action.select-and-lock-destination.update",
        payload={
            "phase": phase,
            "targetName": target_name,
            "targetState": target_state,
            "observation": observation,
            "command": command,
            "panelCycleCount": panel_cycles,
            "navigationCount": navigation_count,
            "openedPanel": opened_panel,
        },
    )

def normalize_text(text):
    normalized = ""
    upper = text.upper()
    for index in range(len(upper)):
        character = upper[index]
        if character in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789":
            normalized += character
    return normalized

def digits(text):
    result = ""
    for index in range(len(text)):
        if text[index] in "0123456789":
            result += text[index]
    return result

def edit_distance(left, right):
    previous = []
    for index in range(len(right) + 1):
        previous.append(index)
    for left_index in range(len(left)):
        current = [left_index + 1]
        for right_index in range(len(right)):
            insertion = current[right_index] + 1
            deletion = previous[right_index + 1] + 1
            substitution = previous[right_index]
            if left[left_index] != right[right_index]:
                substitution += 1
            best = insertion
            if deletion < best:
                best = deletion
            if substitution < best:
                best = substitution
            current.append(best)
        previous = current
    return previous[len(right)]

def similarity(left, right):
    maximum = len(left)
    if len(right) > maximum:
        maximum = len(right)
    if maximum == 0:
        return 0.0
    return 1.0 - float(edit_distance(left, right)) / float(maximum)

def bounds(region):
    minimum_x = region["referencePoints"][0]["x"]
    for point in region["referencePoints"]:
        if point["x"] < minimum_x:
            minimum_x = point["x"]
    points = region["referencePoints"]
    return {"left": minimum_x, "centerY": (points[0]["y"] + points[3]["y"]) / 2.0}

def inspect_target(raw, target_name):
    expected = normalize_text(target_name)
    candidates = []
    exact = []
    best = None
    runner_up_score = 0.0
    other_locked_text = None
    meaningful = 0
    for region in raw["regions"]:
        if len(region["referencePoints"]) != 4:
            continue
        box = bounds(region)
        if box["left"] >= LIST_MAX_X or box["centerY"] < LIST_MIN_Y or box["centerY"] > LIST_MAX_Y:
            continue
        normalized = normalize_text(region["text"])
        if region["detectionConfidence"] < MIN_DETECTION_CONFIDENCE or region["recognitionConfidence"] < MIN_RECOGNITION_CONFIDENCE or len(normalized) == 0:
            continue
        meaningful += 1
        candidate = {"region": region, "normalized": normalized}
        candidates.append(candidate)
        if normalized == expected:
            exact.append(candidate)
        elif "<" in region["text"] or ">" in region["text"]:
            other_locked_text = region["text"]
    if len(exact) == 1:
        best = exact[0]
        best["similarity"] = 1.0
        best["score"] = best["region"]["recognitionConfidence"]
    elif len(exact) > 1:
        return {"state": "UNKNOWN", "locked": None, "focused": None, "direction": None, "text": exact[0]["region"]["text"], "similarity": 1.0, "margin": 0.0, "meaningfulRegionCount": meaningful, "reason": "DUPLICATE_EXACT_TARGET_ROWS"}
    else:
        for candidate in candidates:
            # A different numeric identity is a different System or Station,
            # not an OCR-tolerable fuzzy name. This prevents, for example,
            # 23 ARIETIS from authorizing movement toward 47 ARIETIS.
            expected_digits = digits(expected)
            if len(expected_digits) > 0 and digits(candidate["normalized"]) != expected_digits:
                continue
            text_similarity = similarity(candidate["normalized"], expected)
            score = candidate["region"]["recognitionConfidence"] * text_similarity
            candidate["similarity"] = text_similarity
            candidate["score"] = score
            if best == None or score > best["score"]:
                if best != None and best["score"] > runner_up_score:
                    runner_up_score = best["score"]
                best = candidate
            elif score > runner_up_score:
                runner_up_score = score
    margin = 0.0 if best == None else best["score"] - runner_up_score
    unique_exact_match = len(exact) == 1
    if best == None or best["similarity"] < MIN_TEXT_SIMILARITY or (margin < MIN_TEXT_MARGIN and not unique_exact_match):
        return {"state": "UNKNOWN", "locked": None, "focused": None, "direction": None, "text": None if best == None else best["region"]["text"], "similarity": 0.0 if best == None else best["similarity"], "margin": margin, "meaningfulRegionCount": meaningful, "otherLockedText": other_locked_text, "reason": "TARGET_TEXT_NOT_CONFIRMED"}
    text = best["region"]["text"]
    has_leading_bracket = "<" in text
    has_trailing_bracket = ">" in text
    locked = has_leading_bracket or has_trailing_bracket
    bracket_evidence = "NONE"
    if has_leading_bracket and has_trailing_bracket:
        bracket_evidence = "BOTH"
    elif has_leading_bracket:
        bracket_evidence = "LEADING_ONLY"
    elif has_trailing_bracket:
        bracket_evidence = "TRAILING_ONLY"
    # These rows belong specifically to NAVIGATION: angle brackets are direct
    # LOCK DESTINATION evidence here. CONTACTS uses the same glyphs for a
    # different ship-target concept and is classified by another Action.
    return {
        "state": "LOCKED" if locked else "VISIBLE",
        "locked": locked,
        "bracketEvidence": bracket_evidence,
        "focused": None,
        "direction": None,
        "text": text,
        "targetReferencePoints": best["region"]["referencePoints"],
        "similarity": best["similarity"],
        "margin": margin,
        "meaningfulRegionCount": meaningful,
        "otherLockedText": other_locked_text,
        "reason": "NAVIGATION_DESTINATION_BRACKETS_CONFIRMED" if locked else "TARGET_TEXT_CONFIRMED",
    }

def edge_side(left, right, x, y):
    return (right["x"] - left["x"]) * (y - left["y"]) - (right["y"] - left["y"]) * (x - left["x"])

def row_relation(top, bottom, row):
    x = (top["x"] + bottom["x"]) / 2.0
    y = (top["y"] + bottom["y"]) / 2.0
    if x < min(row[0]["x"], row[3]["x"]) or x > max(row[1]["x"], row[2]["x"]):
        return None
    top_side = edge_side(row[0], row[1], x, y)
    bottom_side = edge_side(row[3], row[2], x, y)
    if top_side < 0:
        return "UP"
    if bottom_side > 0:
        return "DOWN"
    return "FOCUSED" if top_side > 0 and bottom_side < 0 else None

def apply_focused_row(observation, focus):
    observation["focusObservation"] = focus
    if focus["state"] == "UNKNOWN":
        observation["state"] = "UNKNOWN"
        observation["reason"] = focus["reason"]
        return
    row = focus["row"]["referencePoints"]
    text_box = observation["targetReferencePoints"]
    # Both ends of the text centerline must agree in the same reference
    # coordinates. A box that straddles two rows supplies no control.
    left = row_relation(text_box[0], text_box[3], row)
    right = row_relation(text_box[1], text_box[2], row)
    if left == None or left != right:
        observation["state"] = "UNKNOWN"
        observation["reason"] = "FOCUS_GEOMETRY_AMBIGUOUS"
    elif left == "FOCUSED":
        observation["state"] = "FOCUSED"
        observation["focused"] = True
        observation["reason"] = "TARGET_ROW_FOCUSED"
    else:
        observation["focused"] = False
        observation["direction"] = left
        observation["reason"] = "TARGET_ROW_VISIBLE"

def capture_order(timestamp):
    parts = timestamp[:-1].split(".")
    fraction = "" if len(parts) == 1 else parts[1]
    return parts[0] + (fraction + "000000000")[:9]

def target_confirmation_key(observation, frame, verifying_lock):
    state = observation["state"]
    if state == "UNKNOWN" or (verifying_lock and state != "LOCKED"):
        return None
    return (state, normalize_text(observation["text"]), observation["direction"], frame)

def same_focused_band(previous, current):
    if current["state"] == "LOCKED":
        return True
    first = previous["focusObservation"]["row"]
    second = current["focusObservation"]["row"]
    first_center = (first["start"] + first["end"]) / 2.0
    second_center = (second["start"] + second["end"]) / 2.0
    return first["start"] <= second_center and second_center < first["end"] and second["start"] <= first_center and first_center < second["end"]

def observe_target_stable(target_name, phase, panel_cycles, navigation_count, opened_panel):
    previous_key = None
    previous_observation = None
    latest_capture = ""
    missed = 0
    seen = {}
    verifying_lock = phase == "VERIFYING_LOCK"
    for attempt in range(STABLE_ATTEMPTS):
        raw = action.call(id="elite-dangerous/navigation-list-text-regions", inputs={})
        observation = inspect_target(raw, target_name)
        evidence = raw["evidence"]
        artifact = evidence["artifactId"]
        captured = capture_order(evidence["capturedAt"])
        duplicate = artifact in seen or captured <= latest_capture
        seen[artifact] = True
        if duplicate:
            observation["state"] = "UNKNOWN"
            observation["reason"] = "REPEATED_NAVIGATION_CAPTURE"
        else:
            latest_capture = captured
            if not verifying_lock and observation["state"] == "VISIBLE":
                focus_started_ms = task.elapsed_milliseconds()
                focus = action.call(id="elite-dangerous/navigation-focused-row", inputs={})
                observation["focusObservationElapsedMs"] = task.elapsed_milliseconds() - focus_started_ms
                focus_evidence = focus["evidence"]
                if focus_evidence["frame"] != evidence["frame"]:
                    fail("Navigation OCR and focused row captures disagree on foreground or frame size")
                focus_captured = capture_order(focus_evidence["capturedAt"])
                if focus_captured < captured:
                    observation["state"] = "UNKNOWN"
                    observation["reason"] = "FOCUS_CAPTURE_PRECEDES_TARGET_TEXT"
                    observation["focusObservation"] = focus
                else:
                    # The next OCR capture must follow this focus capture. Its
                    # text will then sit between two agreeing focus samples.
                    latest_capture = focus_captured
                    apply_focused_row(observation, focus)
        key = None if duplicate else target_confirmation_key(observation, evidence["frame"], verifying_lock)
        confirmed = key != None and key == previous_key and same_focused_band(previous_observation, observation)
        observation["captureArtifactId"] = artifact
        observation["captureTimestamp"] = evidence["capturedAt"]
        observation["repeatCapture"] = duplicate
        observation["bridgedSamples"] = missed if confirmed else 0
        emit_update(phase, target_name, observation["state"], observation, None, panel_cycles, navigation_count, opened_panel)
        if confirmed:
            return {"confirmed": True, "observation": observation, "count": attempt + 1}
        if key != None:
            previous_key = key
            previous_observation = observation
            missed = 0
        else:
            transient = duplicate or observation["reason"] in ["TARGET_TEXT_NOT_CONFIRMED", "FOCUSED_ROW_NOT_VISIBLE"]
            if verifying_lock:
                transient = observation.get("otherLockedText") == None and (transient or observation["state"] == "VISIBLE")
            missed += 1
            if not transient or missed > 1:
                previous_key = None
                previous_observation = None
        if attempt + 1 < STABLE_ATTEMPTS:
            task.sleep(milliseconds=OBSERVATION_SETTLE_MS)
    if phase == "VERIFYING_NAVIGATION_SEMANTIC":
        return {"confirmed": False, "observation": observation, "count": STABLE_ATTEMPTS}
    if verifying_lock:
        fail("LOCK DESTINATION was not followed by two angle-bracketed target observations")
    fail("named Navigation target did not produce two agreeing current observations")

def observe_contacts_stable():
    previous = None
    last = None
    for attempt in range(STABLE_ATTEMPTS):
        observation = action.call(id="elite-dangerous/left-panel-tab-state", inputs={})
        last = observation
        state = observation["activeTab"]["state"]
        if state != "UNKNOWN" and state == previous:
            return {"observation": observation, "count": attempt + 1}
        previous = None if state == "UNKNOWN" else state
        if attempt + 1 < STABLE_ATTEMPTS:
            task.sleep(milliseconds=OBSERVATION_SETTLE_MS)
    return {"observation": last, "count": STABLE_ATTEMPTS}

def resolve_navigation_from_target(target_name, phase, panel_cycles, navigation_count, opened_panel):
    presence = observe_target_stable(target_name, phase, panel_cycles, navigation_count, opened_panel)
    if presence["confirmed"]:
        emit_update(phase, target_name, presence["observation"]["state"], {"evidence": "NAVIGATION_TARGET_TEXT_CONFIRMED", "target": presence["observation"]}, None, panel_cycles, navigation_count, opened_panel)
        return {"state": "NAVIGATION", "count": presence["count"], "observation": presence["observation"]}
    return {"state": "UNKNOWN", "count": presence["count"], "observation": presence["observation"]}

def probe_unknown_panel(target_name, contacts, panel_cycles, navigation_count, opened_panel):
    observation_count = 0
    last = contacts
    for probe in range(MAX_UNKNOWN_PANEL_PROBES):
        action.call(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
        if not opened_panel:
            opened_panel = True
            action.on_failure(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
        emit_update(
            "PROBING_UNKNOWN_PANEL",
            target_name,
            None,
            last,
            "FOCUS_LEFT_PANEL",
            panel_cycles,
            navigation_count,
            opened_panel,
        )
        task.sleep(milliseconds=UI_SETTLE_MS)
        stable = observe_contacts_stable()
        observation_count += stable["count"]
        last = stable["observation"]
        state = last["activeTab"]["state"]
        if state not in ["UNKNOWN", "ABSENT"]:
            return {"state": state, "contacts": last, "openedPanel": opened_panel, "count": observation_count, "probeCount": probe + 1}
    fail("left panel remained unknown after two bounded focus probes")

def inspect_action_label(raw):
    best = None
    for region in raw["regions"]:
        if region["detectionConfidence"] < MIN_DETECTION_CONFIDENCE or region["recognitionConfidence"] < MIN_RECOGNITION_CONFIDENCE:
            continue
        normalized = normalize_text(region["text"])
        lock_similarity = similarity(normalized, "LOCKDESTINATION")
        unlock_similarity = similarity(normalized, "UNLOCKDESTINATION")
        state = "LOCK" if lock_similarity >= unlock_similarity else "UNLOCK"
        score = lock_similarity if state == "LOCK" else unlock_similarity
        candidate = {"state": state if score >= MIN_TEXT_SIMILARITY else "UNKNOWN", "text": region["text"], "similarity": score, "recognitionConfidence": region["recognitionConfidence"], "referencePoints": region["referencePoints"]}
        if best == None or candidate["similarity"] * candidate["recognitionConfidence"] > best["similarity"] * best["recognitionConfidence"]:
            best = candidate
    if best == None:
        return {"state": "UNKNOWN", "text": None, "similarity": 0.0, "recognitionConfidence": None, "referencePoints": None}
    return best

def observe_detail_stable(target_name, panel_cycles, navigation_count, opened_panel):
    previous = None
    for attempt in range(STABLE_ATTEMPTS):
        button = action.call(id="elite-dangerous/lock-destination-button-state", inputs={})["button"]
        raw = action.call(id="elite-dangerous/lock-destination-text-regions", inputs={})
        label = inspect_action_label(raw)
        observation = {"button": button, "label": label, "timing": raw["timing"]}
        emit_update("VERIFYING_DETAIL", target_name, label["state"], observation, None, panel_cycles, navigation_count, opened_panel)
        key = label["state"] + ":" + button["state"]
        if label["state"] != "UNKNOWN" and button["state"] == "FOCUSED" and key == previous:
            return {"observation": observation, "count": attempt + 1}
        previous = key if label["state"] != "UNKNOWN" and button["state"] == "FOCUSED" else None
        if attempt + 1 < STABLE_ATTEMPTS:
            task.sleep(milliseconds=OBSERVATION_SETTLE_MS)
    fail("Navigation detail did not produce two consecutive focused LOCK or UNLOCK observations")

def close_panel(target_name, observation, panel_cycles, navigation_count, opened_panel):
    emit_update("RESTORING_VIEW", target_name, None, observation, "FOCUS_LEFT_PANEL", panel_cycles, navigation_count, opened_panel)
    action.call(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
    task.sleep(milliseconds=UI_SETTLE_MS)
    stable = observe_contacts_stable()
    if stable["observation"]["activeTab"]["state"] != "ABSENT":
        semantic = resolve_navigation_from_target(target_name, "VERIFYING_NAVIGATION_SEMANTIC", panel_cycles, navigation_count, opened_panel)
        if semantic["state"] == "NAVIGATION":
            fail("left panel remained visible after restoring the forward view")
    action.clear_on_failure()
    return True

def main(ctx):
    target_name = ctx.inputs["targetName"]
    if len(normalize_text(target_name)) < 2:
        fail("targetName must contain at least two letters or digits")
    opened_panel = False
    panel_cycles = 0
    navigation_count = 0
    observation_count = 0
    row_select_sent = False
    lock_select_sent = False

    contacts_stable = observe_contacts_stable()
    observation_count += contacts_stable["count"]
    contacts = contacts_stable["observation"]
    state = contacts["activeTab"]["state"]
    emit_update("OPENING_PANEL", target_name, None, contacts, None, panel_cycles, navigation_count, opened_panel)
    if state == "UNKNOWN":
        semantic = resolve_navigation_from_target(target_name, "VERIFYING_NAVIGATION_SEMANTIC", panel_cycles, navigation_count, opened_panel)
        observation_count += semantic["count"]
        state = semantic["state"]
        if state != "NAVIGATION":
            probed = probe_unknown_panel(target_name, contacts, panel_cycles, navigation_count, opened_panel)
            observation_count += probed["count"]
            state = probed["state"]
            contacts = probed["contacts"]
            opened_panel = probed["openedPanel"]
    if state == "ABSENT":
        action.call(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
        opened_panel = True
        action.on_failure(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
        emit_update("OPENING_PANEL", target_name, None, contacts, "FOCUS_LEFT_PANEL", panel_cycles, navigation_count, opened_panel)
        task.sleep(milliseconds=UI_SETTLE_MS)
        contacts_stable = observe_contacts_stable()
        observation_count += contacts_stable["count"]
        contacts = contacts_stable["observation"]
        state = contacts["activeTab"]["state"]
        if state == "ABSENT":
            fail("left panel remained absent after FOCUS_LEFT_PANEL")
        if state == "UNKNOWN":
            semantic = resolve_navigation_from_target(target_name, "VERIFYING_NAVIGATION_SEMANTIC", panel_cycles, navigation_count, opened_panel)
            observation_count += semantic["count"]
            state = semantic["state"]
            if state != "NAVIGATION":
                fail("left panel tab highlight was unknown and Navigation target text was not confirmed")
    for _ in range(MAX_PANEL_CYCLES):
        if state == "NAVIGATION":
            break
        state_before_cycle = state
        action.call(id="elite-dangerous/ui-control", inputs={"control": "NEXT_PANEL"})
        panel_cycles += 1
        emit_update("OPENING_PANEL", target_name, None, contacts, "NEXT_PANEL", panel_cycles, navigation_count, opened_panel)
        task.sleep(milliseconds=UI_SETTLE_MS)
        contacts_stable = observe_contacts_stable()
        observation_count += contacts_stable["count"]
        contacts = contacts_stable["observation"]
        state = contacts["activeTab"]["state"]
        if state == state_before_cycle:
            # The compact tab header remains visible in the forward cockpit
            # view. A notification can therefore look exactly like a selected
            # tab even though the left panel has no input focus. NEXT_PANEL is
            # ignored in that state, so recover by explicitly focusing the
            # panel and continue from the newly observed tab.
            action.call(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
            if not opened_panel:
                opened_panel = True
                action.on_failure(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
            emit_update("OPENING_PANEL", target_name, None, contacts, "FOCUS_LEFT_PANEL", panel_cycles, navigation_count, opened_panel)
            task.sleep(milliseconds=UI_SETTLE_MS)
            contacts_stable = observe_contacts_stable()
            observation_count += contacts_stable["count"]
            contacts = contacts_stable["observation"]
            state = contacts["activeTab"]["state"]
        if state == "ABSENT":
            fail("Left panel header became absent while selecting NAVIGATION")
        if state == "UNKNOWN":
            semantic = resolve_navigation_from_target(target_name, "VERIFYING_NAVIGATION_SEMANTIC", panel_cycles, navigation_count, opened_panel)
            observation_count += semantic["count"]
            state = semantic["state"]
            if state != "NAVIGATION":
                fail("panel tab highlight was unknown and Navigation target text was not confirmed")
    if state != "NAVIGATION":
        fail("NAVIGATION was not reached within three NEXT_PANEL inputs")

    final_observation = None
    result = None
    for _ in range(MAX_NAVIGATION + 1):
        stable = observe_target_stable(target_name, "LOCATING_TARGET", panel_cycles, navigation_count, opened_panel)
        observation_count += stable["count"]
        target = stable["observation"]
        final_observation = target
        if target["state"] == "LOCKED":
            result = "EXISTING"
            break
        if target["state"] == "FOCUSED":
            emit_update("OPENING_DETAIL", target_name, target["state"], target, "SELECT", panel_cycles, navigation_count, opened_panel)
            action.call(id="elite-dangerous/ui-control", inputs={"control": "SELECT"})
            row_select_sent = True
            task.sleep(milliseconds=UI_SETTLE_MS)
            detail = observe_detail_stable(target_name, panel_cycles, navigation_count, opened_panel)
            observation_count += detail["count"]
            label_state = detail["observation"]["label"]["state"]
            if label_state == "UNLOCK":
                final_observation = detail["observation"]
                result = "EXISTING"
                break
            if label_state != "LOCK":
                fail("focused Navigation detail action is not LOCK DESTINATION")
            emit_update("SELECTING_LOCK", target_name, label_state, detail["observation"], "SELECT", panel_cycles, navigation_count, opened_panel)
            action.call(id="elite-dangerous/ui-control", inputs={"control": "SELECT"})
            lock_select_sent = True
            task.sleep(milliseconds=UI_SETTLE_MS)
            verified = observe_target_stable(target_name, "VERIFYING_LOCK", panel_cycles, navigation_count, opened_panel)
            observation_count += verified["count"]
            final_observation = verified["observation"]
            result = "ACQUIRED"
            break
        if target["state"] != "VISIBLE" or target["direction"] == None:
            fail("named Navigation target or its unique focused row was not visually confirmed")
        if navigation_count >= MAX_NAVIGATION:
            fail("named Navigation target was not focused within eight directional inputs")
        command = target["direction"]
        emit_update("MOVING_FOCUS", target_name, target["state"], target, command, panel_cycles, navigation_count, opened_panel)
        action.call(id="elite-dangerous/ui-control", inputs={"control": command})
        navigation_count += 1
        task.sleep(milliseconds=UI_SETTLE_MS)

    if result == None:
        fail("named Navigation destination lock was not established")
    restored_view = close_panel(target_name, final_observation, panel_cycles, navigation_count, opened_panel)
    stream.activity(message="Navigation destination lock confirmed: " + target_name, level="info")
    emit_update("COMPLETED", target_name, "LOCKED", final_observation, None, panel_cycles, navigation_count, opened_panel)
    return {"schemaVersion": 1, "task": "SELECT_AND_LOCK_DESTINATION", "completed": True, "result": result, "targetName": target_name, "targetLocked": True, "rowSelectSent": row_select_sent, "lockSelectSent": lock_select_sent, "openedPanel": opened_panel, "restoredView": restored_view, "panelCycleCount": panel_cycles, "navigationCount": navigation_count, "observationCount": observation_count, "finalObservation": final_observation}
