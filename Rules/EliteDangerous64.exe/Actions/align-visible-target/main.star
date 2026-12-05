SAMPLE_CADENCE_MS = 750
ESCAPE_VECTOR_SAMPLE_CADENCE_MS = 350
MAX_SLEEP_STEP_MS = 250
MAX_SAMPLES = 192
MAX_COMMANDS = 160
STABLE_CONFIRMATIONS = 3
CENTER_RADIUS_PIXELS = 12.0
DESTINATION_VERIFY_JITTER_RADIUS_PIXELS = 14.0
DESTINATION_VERIFY_JITTER_SAMPLES = 2
COARSE_DISTANCE_PIXELS = 120.0
FINE_DISTANCE_PIXELS = 40.0
NEAR_DISTANCE_PIXELS = 20.0
COARSE_HOLD_MS = 300
MEDIUM_HOLD_MS = 160
FINE_HOLD_MS = 120
NEAR_HOLD_MS = 80
DESTINATION_NEAR_YAW_HOLD_MS = 120
DESTINATION_TRACKING_SAFE_MAX_HOLD_MS = 120
DESTINATION_ADAPTIVE_COARSE_HOLD_MS = 200
DESTINATION_TRACKING_SEARCH_PIXELS = 28.0
DESTINATION_TRACKING_JITTER_PIXELS = DESTINATION_VERIFY_JITTER_RADIUS_PIXELS - CENTER_RADIUS_PIXELS
ESCAPE_VECTOR_COARSE_HOLD_MS = 500
ESCAPE_VECTOR_MEDIUM_HOLD_MS = 300
ESCAPE_VECTOR_FINE_HOLD_MS = 160
TRANSIENT_UNKNOWN_LIMIT = 8
MAX_DEADLINE_ERRORS = 5
MAX_WGC_CAPTURE_ERRORS = 5
MAX_HEAT_PERCENT = 75
HIGH_HEAT_CONFIRMATIONS = 2
MAX_UNKNOWN_HEAT_SAMPLES = 3
DESTINATION_HEAT_CHECKPOINT_SAMPLES = 8
DESTINATION_HEAT_UNKNOWN_RETRY_MS = 250
DESTINATION_HEAT_CHECKPOINT_INTERVAL = 8
BLUE_ZONE_GATE_SAMPLE_INTERVAL = 3
BLUE_ZONE_GATE_CONFIRMATIONS = 2
ESCAPE_CHARGE_LAST_KNOWN_MAX_PERCENT = 60
ESCAPE_CHARGE_UNKNOWN_GRACE_MS = 4000
HEAT_PROJECTION_MAX_AGE_MS = 20000
HEAT_PROJECTION_MIN_TREND_MS = 1000
HEAT_PROJECTION_MARGIN_PERCENT = 2.0
HEAT_PROJECTION_MIN_RISE_PER_SECOND = 2.0
HEAT_PROJECTION_RATE_MARGIN = 1.0
DESTINATION_IDENTITY_REVALIDATION_TRACKED_SAMPLES = 32
MIN_TRACKING_HINT = 70
MAX_TRACKING_HINT_X = 1850
MAX_TRACKING_HINT_Y = 1010
RELOCALIZATION_VALIDATION_MAX_DELTA_SQUARED = 12.0 * 12.0
SUPERCRUISE_ASSIST_TRACKING_BIAS_X = -30
SUPERCRUISE_ASSIST_TRACKING_BIAS_Y = -12

def emit_update(phase, target_name, sample, command_count, target=None, stable=0, command=None, hold_ms=None, reason=None, error_code=None, error=None, heat_state=None, heat_percent=None, heat_reason=None, observation_mode=None, flight_status=None, flight_prompt_text=None, blue_zone_confirmations=0, relocalization_state="INACTIVE", relocalization_attempt=0, confirmed_hint_profile="NONE", relocalization_hint_x=None, relocalization_hint_y=None, tracking_hint_x=None, tracking_hint_y=None, heat_projection=None, pulse_estimate=None):
    presentation = None
    occupied_bins = None
    angular_runs = None
    evidence_plane = None
    evidence_quality = None
    captured_at = None
    if target != None:
        presentation = target.get("presentation")
        occupied_bins = target.get("occupiedAngularBins")
        angular_runs = target.get("angularRuns")
        evidence_plane = target.get("reticleEvidencePlane", target.get("evidencePlane"))
        evidence_quality = target.get("reticleEvidenceQuality", target.get("evidenceQuality"))
        captured_at = target.get("reticleCapturedAt")
        tracking_hint_x = target.get("trackingHintX", tracking_hint_x)
        tracking_hint_y = target.get("trackingHintY", tracking_hint_y)
    stream.emit(
        type="action.align-visible-target.update",
        payload={
            "phase": phase,
            "targetName": target_name,
            "sample": sample,
            "commandCount": command_count,
            "targetState": None if target == None else target["state"],
            "targetReason": None if target == None else target.get("reason"),
            "observationMode": observation_mode,
            "offsetX": None if target == None else target["offsetX"],
            "offsetY": None if target == None else target["offsetY"],
            "centerDistancePixels": None if target == None else target["centerDistancePixels"],
            "stableConfirmations": stable,
            "command": command,
            "commandHoldMs": hold_ms,
            "measuredReticleTravelPixels": None if pulse_estimate == None else pulse_estimate["measuredTravel"],
            "projectedReticleTravelPixels": None if pulse_estimate == None else pulse_estimate["projectedTravel"],
            "heatState": heat_state,
            "heatPercent": heat_percent,
            "heatReason": heat_reason,
            "heatProjection": heat_projection,
            "presentation": presentation,
            "occupiedAngularBins": occupied_bins,
            "angularRuns": angular_runs,
            "reticleEvidencePlane": evidence_plane,
            "reticleEvidenceQuality": evidence_quality,
            "reticleCapturedAt": captured_at,
            "reticleDiagnostics": None if target == None else target.get("reticleDiagnostics"),
            "reticleTrackingEvidence": None if target == None else target.get("reticleTrackingEvidence"),
            "flightStatus": flight_status,
            "flightPromptText": flight_prompt_text,
            "blueZoneConfirmations": blue_zone_confirmations,
            "relocalizationState": relocalization_state,
            "relocalizationAttempt": relocalization_attempt,
            "confirmedHintProfile": confirmed_hint_profile,
            "relocalizationHintX": relocalization_hint_x,
            "relocalizationHintY": relocalization_hint_y,
            "trackingHintX": tracking_hint_x,
            "trackingHintY": tracking_hint_y,
            "reason": reason,
            "observationErrorCode": error_code,
            "observationError": error,
        },
    )

def reticle_diagnostics(evidence):
    planes = []
    for plane in evidence.get("planes", []):
        planes.append({
            "name": plane["name"],
            "state": plane["state"],
            "reason": plane["reason"],
            "pixelCount": plane["pixelCount"],
            "structuralCoverage": plane["structuralCoverage"],
            "circleFitPointCount": plane["circleFitPointCount"],
            "circleFitInlierCount": plane["circleFitInlierCount"],
            "circleFitResidualP95": plane["circleFitResidualP95"],
            "centerCovarianceTrace": plane["centerCovarianceTrace"],
            "centerModeCount": plane["centerModeCount"],
        })
    if len(planes) == 0:
        return None
    return {
        "region": evidence["region"],
        "requestedPolicy": evidence["requestedPolicy"],
        "selectionReason": evidence["selectionReason"],
        "planes": planes,
    }

def wait_for_cadence(started_ms, position_source):
    cadence_ms = ESCAPE_VECTOR_SAMPLE_CADENCE_MS if position_source == "ESCAPE_VECTOR" else SAMPLE_CADENCE_MS
    remaining = cadence_ms - (task.elapsed_milliseconds() - started_ms)
    while remaining > 0:
        step = min(remaining, MAX_SLEEP_STEP_MS)
        task.sleep(milliseconds=step)
        remaining -= step

def transient_wgc_region_capture_error(text):
    return "persistent WGC worker region capture" in text and "persistent region capture failed" in text

def choose_command(target, position_source):
    offset_x = target["offsetX"]
    offset_y = target["offsetY"]
    distance = target["centerDistancePixels"]
    hold_ms = FINE_HOLD_MS
    if position_source == "ESCAPE_VECTOR":
        if distance > 40.0:
            hold_ms = ESCAPE_VECTOR_COARSE_HOLD_MS
        elif distance > 20.0:
            hold_ms = ESCAPE_VECTOR_MEDIUM_HOLD_MS
        else:
            hold_ms = ESCAPE_VECTOR_FINE_HOLD_MS
    elif distance > COARSE_DISTANCE_PIXELS:
        hold_ms = COARSE_HOLD_MS
    elif distance > FINE_DISTANCE_PIXELS:
        hold_ms = MEDIUM_HOLD_MS
    elif distance <= NEAR_DISTANCE_PIXELS:
        hold_ms = NEAR_HOLD_MS
    if position_source == "DESTINATION" and hold_ms > DESTINATION_TRACKING_SAFE_MAX_HOLD_MS:
        # The local reticle tracker searches only within 28 reference pixels
        # of its current hint. Live Evidence measured a 300 ms Pitch pulse
        # moving the destination reticle by 50-53 pixels, which deterministically
        # discarded the fast track and fell back to multi-second OCR. A new
        # track starts here and can grow its pulse only from observed motion.
        hold_ms = DESTINATION_TRACKING_SAFE_MAX_HOLD_MS
    if abs(offset_x) >= abs(offset_y) and offset_x != 0:
        if position_source == "DESTINATION" and distance <= NEAR_DISTANCE_PIXELS:
            hold_ms = DESTINATION_NEAR_YAW_HOLD_MS
        return ["YAW_RIGHT" if offset_x > 0 else "YAW_LEFT", hold_ms]
    if offset_y != 0:
        # Reference Y grows downward; Pitch Down moves a visible front target upward.
        return ["PITCH_DOWN" if offset_y > 0 else "PITCH_UP", hold_ms]
    return None

def estimate_destination_pulse(target, sample, control, previous):
    distance = target["centerDistancePixels"]
    if previous == None or previous["sample"] + 1 != sample or previous["control"] != control or distance <= FINE_DISTANCE_PIXELS:
        return None
    delta_x = target["offsetX"] - previous["offsetX"]
    delta_y = target["offsetY"] - previous["offsetY"]
    if control == "YAW_LEFT":
        progress = delta_x
    elif control == "YAW_RIGHT":
        progress = -delta_x
    elif control == "PITCH_UP":
        progress = delta_y
    else:
        progress = -delta_y
    if progress <= DESTINATION_TRACKING_JITTER_PIXELS:
        return None
    measured_travel = abs(delta_x) + abs(delta_y)
    durations = (DESTINATION_ADAPTIVE_COARSE_HOLD_MS, MEDIUM_HOLD_MS) if distance > COARSE_DISTANCE_PIXELS else (MEDIUM_HOLD_MS,)
    for duration in durations:
        scale = float(duration) / float(previous["holdMs"])
        projected_travel = (measured_travel + DESTINATION_TRACKING_JITTER_PIXELS) * scale * scale
        if projected_travel <= DESTINATION_TRACKING_SEARCH_PIXELS:
            return {"holdMs": duration, "measuredTravel": measured_travel, "projectedTravel": projected_travel}
    return None

def trackable_hint_coordinates(hint):
    return hint[0] >= MIN_TRACKING_HINT and hint[0] <= MAX_TRACKING_HINT_X and hint[1] >= MIN_TRACKING_HINT and hint[1] <= MAX_TRACKING_HINT_Y

def capture_order(timestamp):
    # WGC evidence carries a UTC timestamp with optional fractional seconds.
    parts = timestamp[:-1].split(".")
    fraction = "" if len(parts) == 1 else parts[1]
    return parts[0] + (fraction + "000000000")[:9]

def tracking_hint_for_target(target, confirmed_hint_profile, detected_center):
    hint_x = int(target["referenceX"])
    hint_y = int(target["referenceY"])
    if detected_center and confirmed_hint_profile == "SUPERCRUISE_ASSIST":
        hint_x += SUPERCRUISE_ASSIST_TRACKING_BIAS_X
        hint_y += SUPERCRUISE_ASSIST_TRACKING_BIAS_Y
    return [hint_x, hint_y]

def alternate_hint_for_profile(profile):
    if profile == "HYPERSPACE_CHARGE":
        return [800, 345]
    if profile == "SUPERCRUISE_ASSIST":
        return [930, 450]
    fail("centerHintConfirmed requires an explicit caller-owned confirmedHintProfile")

def normalize_prompt_text(text):
    normalized = ""
    upper = text.upper()
    for index in range(len(upper)):
        character = upper[index]
        if character in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789":
            normalized += character
    return normalized

def observe_blue_zone_gate(target_name, sample, command_count, stable, gate):
    if not gate["enabled"]:
        return False
    flight = action.call(id="elite-dangerous/flight-status", inputs={})
    state = flight["flightStatus"]["state"]
    prompt_text = flight["source"]["text"]
    gate["lastState"] = state
    gate["lastPromptText"] = prompt_text
    exact_prompt = normalize_prompt_text(prompt_text) == "MOVETHROTTLETOBLUEZONE"
    if state == "FSD_THROTTLE_UP_REQUIRED" or exact_prompt:
        gate["confirmations"] += 1
        reason = "BLUE_ZONE_ALIGNMENT_GATE_" + str(gate["confirmations"]) + "_OF_2"
    else:
        gate["confirmations"] = 0
        reason = "BLUE_ZONE_ALIGNMENT_GATE_NOT_CONFIRMED"
    emit_update(
        "GAME_ALIGNMENT_GATE",
        target_name,
        sample,
        command_count,
        stable=stable,
        reason=reason,
        flight_status=state,
        flight_prompt_text=prompt_text,
        blue_zone_confirmations=gate["confirmations"],
    )
    return gate["confirmations"] >= BLUE_ZONE_GATE_CONFIRMATIONS

def blue_zone_completion(target_name, sample, command_count, final_target, gate, thermal=None):
    if thermal != None and thermal["usingProjection"] and not heat_projection(thermal)["allowed"]:
        fail("heat projection expired before blue-zone completion")
    emit_update(
        "COMPLETED",
        target_name,
        sample,
        command_count,
        target=final_target,
        stable=0,
        reason="BLUE_ZONE_GAME_ALIGNMENT_CONFIRMED",
        flight_status=gate["lastState"],
        flight_prompt_text=gate["lastPromptText"],
        blue_zone_confirmations=gate["confirmations"],
    )
    stream.activity(message="Visible target alignment confirmed by the game blue-zone prompt", level="info")
    return {
        "schemaVersion": 2,
        "task": "ALIGN_VISIBLE_TARGET",
        "completed": True,
        "targetName": target_name,
        "sampleCount": max(sample, gate["confirmations"]),
        "commandCount": command_count,
        "stableConfirmations": 0,
        "blueZoneConfirmations": gate["confirmations"],
        "completionEvidence": "BLUE_ZONE_GAME_ALIGNMENT_CONFIRMED",
        "finalTarget": final_target,
        "heatProjectionUsed": False if thermal == None else thermal["everUsed"],
        "heatProjection": None if thermal == None else heat_projection(thermal),
    }

def new_heat_model(enabled):
    return {"enabled": enabled, "count": 0, "lastPercent": None, "lastMs": None, "lastCapture": None, "maxRise": 0.0, "usingProjection": False, "everUsed": False}

def invalidate_heat_model(model):
    model["count"] = 0
    model["lastPercent"] = None
    model["lastMs"] = None
    model["lastCapture"] = None
    model["usingProjection"] = False

def record_known_heat(model, observation, read_started_ms):
    captured_at = observation["profile"]["capturedAt"]
    if model["lastCapture"] != None and captured_at <= model["lastCapture"]:
        return False
    percent = observation["heat"]["percent"]
    if model["lastMs"] != None:
        interval = read_started_ms - model["lastMs"]
        if interval <= 0:
            return False
        model["maxRise"] = max(model["maxRise"], max(0.0, (percent - model["lastPercent"]) * 1000.0 / interval))
        model["count"] = model["count"] + 1 if interval >= HEAT_PROJECTION_MIN_TREND_MS else 1
    else:
        model["count"] = 1
    model["lastPercent"] = percent
    model["lastMs"] = read_started_ms
    model["lastCapture"] = captured_at
    model["usingProjection"] = False
    return model["count"] >= 2

def heat_projection(model, lookahead_ms=0):
    if not model["enabled"]:
        return None
    age = None if model["lastMs"] == None else task.elapsed_milliseconds() - model["lastMs"]
    rate = max(HEAT_PROJECTION_MIN_RISE_PER_SECOND, model["maxRise"] + HEAT_PROJECTION_RATE_MARGIN)
    upper = None if age == None else model["lastPercent"] + HEAT_PROJECTION_MARGIN_PERCENT + rate * (age + lookahead_ms) / 1000.0
    reason = "PROJECTED_SAFE"
    if model["count"] < 2 or age == None or age < 0:
        reason = "TREND_NOT_ESTABLISHED"
    elif age + lookahead_ms > HEAT_PROJECTION_MAX_AGE_MS:
        reason = "PROJECTION_EXPIRED"
    elif upper >= MAX_HEAT_PERCENT:
        reason = "PROJECTED_HEAT_LIMIT_REACHED"
    return {"modelVersion": 1, "allowed": reason == "PROJECTED_SAFE", "reason": reason, "lastKnownPercent": model["lastPercent"], "lastKnownCapturedAt": model["lastCapture"], "ageMs": age, "lookaheadMs": lookahead_ms, "observedMaxRisePerSecond": model["maxRise"], "assumedRisePerSecond": rate, "measurementMarginPercent": HEAT_PROJECTION_MARGIN_PERCENT, "projectedUpperPercent": upper, "maximumAgeMs": HEAT_PROJECTION_MAX_AGE_MS}

def refresh_projected_heat(target_name, sample, command_count, stable, blue_zone_gate, model, lookahead_ms=0):
    if not model["usingProjection"]:
        return None
    projection = heat_projection(model, lookahead_ms)
    if projection["allowed"]:
        emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="RECENT_SAFE_HEAT_PROJECTION_ACCEPTED", heat_state="UNKNOWN", heat_projection=projection)
        return None
    emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="HEAT_PROJECTION_REQUIRES_FRESH_OCR", heat_state="UNKNOWN", heat_projection=projection)
    return observe_destination_heat_checkpoint(target_name, sample, command_count, stable, blue_zone_gate, model)

def observe_destination_heat_checkpoint(target_name, sample, command_count, stable, blue_zone_gate, model):
    high_heat_count = 0
    for checkpoint_sample in range(DESTINATION_HEAT_CHECKPOINT_SAMPLES):
        read_started_ms = task.elapsed_milliseconds()
        observation = action.call(id="elite-dangerous/ship-heat", inputs={})
        heat = observation["heat"]
        heat_state = heat["state"]
        heat_percent = heat["percent"]
        heat_reason = heat["evidence"]["reason"]
        if heat_state != "KNOWN":
            projection = heat_projection(model)
            if projection != None and projection["allowed"]:
                model["usingProjection"] = True
                model["everUsed"] = True
                emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="RECENT_SAFE_HEAT_PROJECTION_ACCEPTED", heat_state=heat_state, heat_reason=heat_reason, heat_projection=projection)
                return {"heat": None, "blueZoneConfirmed": False}
            emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="STRICT_HEAT_CHECKPOINT_UNKNOWN", heat_state=heat_state, heat_percent=heat_percent, heat_reason=heat_reason, heat_projection=projection)
            if checkpoint_sample + 1 < DESTINATION_HEAT_CHECKPOINT_SAMPLES:
                task.sleep(milliseconds=DESTINATION_HEAT_UNKNOWN_RETRY_MS)
            continue
        if heat_percent >= MAX_HEAT_PERCENT:
            if model["enabled"]:
                record_known_heat(model, observation, read_started_ms)
                invalidate_heat_model(model)
            high_heat_count += 1
            if high_heat_count >= HIGH_HEAT_CONFIRMATIONS:
                emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="MAX_HEAT_PERCENT_CONFIRMED", heat_state=heat_state, heat_percent=heat_percent, heat_reason=heat_reason)
                fail("visible target alignment crossed the confirmed 75 percent heat safety gate")
            emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="HIGH_HEAT_AWAITING_CONFIRMATION", heat_state=heat_state, heat_percent=heat_percent, heat_reason=heat_reason)
            continue
        high_heat_count = 0
        if model["enabled"] and not record_known_heat(model, observation, read_started_ms):
            emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="HEAT_TREND_REQUIRES_DISTINCT_KNOWN_SAMPLES", heat_state=heat_state, heat_percent=heat_percent, heat_reason=heat_reason, heat_projection=heat_projection(model))
            for _ in range(4):
                task.sleep(milliseconds=250)
            continue
        emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="STRICT_HEAT_CHECKPOINT_ACCEPTED", heat_state=heat_state, heat_percent=heat_percent, heat_reason=heat_reason)
        return {"heat": heat, "blueZoneConfirmed": False}
    if not model["enabled"] and blue_zone_gate["confirmations"] > 0 and observe_blue_zone_gate(target_name, sample, command_count, stable, blue_zone_gate):
        return {"heat": None, "blueZoneConfirmed": True}
    fail("visible target alignment did not obtain a safe strict heat checkpoint after eight samples")

def main(ctx):
    target_name = ctx.inputs["targetName"]
    stop_before_align = ctx.inputs["stopBeforeAlign"] if "stopBeforeAlign" in ctx.inputs else True
    position_source = ctx.inputs["positionSource"] if "positionSource" in ctx.inputs else "DESTINATION"
    heat_policy = ctx.inputs["heatPolicy"] if "heatPolicy" in ctx.inputs else "STRICT"
    center_hint_confirmed = ctx.inputs["centerHintConfirmed"] if "centerHintConfirmed" in ctx.inputs else False
    confirmed_hint_profile = ctx.inputs["confirmedHintProfile"] if "confirmedHintProfile" in ctx.inputs else "NONE"
    blue_zone_gate_enabled = ctx.inputs["blueZoneGateEnabled"] if "blueZoneGateEnabled" in ctx.inputs else False
    if heat_policy == "ESCAPE_VECTOR_CHARGE" and position_source != "ESCAPE_VECTOR":
        fail("ESCAPE_VECTOR_CHARGE heat policy requires the Escape Vector position source")
    if center_hint_confirmed and position_source != "DESTINATION":
        fail("centerHintConfirmed is valid only for the destination position source")
    if center_hint_confirmed and confirmed_hint_profile == "NONE":
        fail("centerHintConfirmed requires HYPERSPACE_CHARGE or SUPERCRUISE_ASSIST confirmedHintProfile")
    if not center_hint_confirmed and confirmed_hint_profile != "NONE":
        fail("confirmedHintProfile requires centerHintConfirmed")
    if blue_zone_gate_enabled and position_source != "DESTINATION":
        fail("blueZoneGateEnabled is valid only for the destination position source")
    if heat_policy == "RECENT_SAFE_PROJECTION" and position_source != "DESTINATION":
        fail("RECENT_SAFE_PROJECTION is valid only for destination heading alignment")
    thermal = new_heat_model(heat_policy == "RECENT_SAFE_PROJECTION")
    stable_confirmations_required = 2 if position_source == "ESCAPE_VECTOR" else STABLE_CONFIRMATIONS
    if stop_before_align:
        throttle = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
        emit_update("STOPPING", target_name, 0, 0, command="SET_THROTTLE_0", reason=throttle["control"])

    stable = 0
    entered_center_gate = False
    boundary_jitter_samples = 0
    command_count = 0
    unknown_count = 0
    deadline_count = 0
    wgc_capture_error_count = 0
    unknown_heat_count = 0
    high_heat_count = 0
    last_known_heat_percent = None
    last_known_heat_ms = None
    final_target = None
    previous_destination_pulse = None
    # An owning workflow may provide this Gate only after it has independently
    # confirmed the exact selected target and completed its identity-bound
    # Compass alignment. Explicit confirmed-hint profiles begin at their
    # reviewed caller-owned ROI as a candidate-only observation. No
    # screen-centre probe precedes it.
    tracked_target = None
    tracked_target_has_detected_center = False
    tracked_samples_since_identity = 0
    reticle_track = None
    relocalization_state = "TRIGGERED" if center_hint_confirmed else "INACTIVE"
    relocalization_attempt = 0
    relocalization_candidate = None
    alternate_hint = alternate_hint_for_profile(confirmed_hint_profile) if center_hint_confirmed else None
    blue_zone_gate = {"enabled": blue_zone_gate_enabled, "confirmations": 0, "lastState": None, "lastPromptText": None}
    if center_hint_confirmed:
        emit_update("OBSERVING", target_name, 0, command_count, stable=0, reason="PROFILE_HINT_RELOCALIZATION_TRIGGERED", observation_mode="RETICLE_RELOCALIZATION", relocalization_state=relocalization_state, relocalization_attempt=0, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=alternate_hint[0], relocalization_hint_y=alternate_hint[1], tracking_hint_x=alternate_hint[0], tracking_hint_y=alternate_hint[1])
    if observe_blue_zone_gate(target_name, 0, command_count, stable, blue_zone_gate):
        return blue_zone_completion(target_name, 0, command_count, final_target, blue_zone_gate, thermal)
    if position_source == "DESTINATION":
        initial_heat = observe_destination_heat_checkpoint(target_name, 0, command_count, stable, blue_zone_gate, thermal)
        if initial_heat["blueZoneConfirmed"]:
            return blue_zone_completion(target_name, 0, command_count, final_target, blue_zone_gate, thermal)
    for sample in range(1, MAX_SAMPLES + 1):
        started_ms = task.elapsed_milliseconds()
        heat_state = None
        heat_percent = None
        if position_source == "DESTINATION":
            refresh_projected_heat(target_name, sample, command_count, stable, blue_zone_gate, thermal)
            if sample % BLUE_ZONE_GATE_SAMPLE_INTERVAL == 0 and observe_blue_zone_gate(target_name, sample, command_count, stable, blue_zone_gate):
                return blue_zone_completion(target_name, sample, command_count, final_target, blue_zone_gate, thermal)
            if sample > 1 and (sample - 1) % DESTINATION_HEAT_CHECKPOINT_INTERVAL == 0:
                checkpoint = observe_destination_heat_checkpoint(target_name, sample, command_count, stable, blue_zone_gate, thermal)
                if checkpoint["blueZoneConfirmed"]:
                    return blue_zone_completion(target_name, sample, command_count, final_target, blue_zone_gate, thermal)
        else:
            heat = action.call(id="elite-dangerous/ship-heat", inputs={})["heat"]
            heat_state = heat["state"]
            heat_percent = heat["percent"]
            if heat_state == "KNOWN":
                unknown_heat_count = 0
                if heat_percent >= MAX_HEAT_PERCENT:
                    high_heat_count += 1
                    if high_heat_count >= HIGH_HEAT_CONFIRMATIONS:
                        emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="MAX_HEAT_PERCENT_CONFIRMED", heat_state=heat_state, heat_percent=heat_percent)
                        fail("visible target alignment crossed the confirmed 75 percent heat safety gate")
                    # A single constrained OCR frame can concatenate the real heat
                    # digits with a neighbouring HUD digit (23 -> 238). Stop
                    # steering for this cadence and require an independent high
                    # sample before treating it as real heat.
                    emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="HIGH_HEAT_AWAITING_CONFIRMATION", heat_state=heat_state, heat_percent=heat_percent)
                    wait_for_cadence(started_ms, position_source)
                    continue
                high_heat_count = 0
                last_known_heat_percent = heat_percent
                last_known_heat_ms = task.elapsed_milliseconds()
            else:
                high_heat_count = 0
                unknown_heat_count += 1
                charge_grace = (
                    heat_policy == "ESCAPE_VECTOR_CHARGE" and
                    last_known_heat_percent != None and
                    last_known_heat_percent <= ESCAPE_CHARGE_LAST_KNOWN_MAX_PERCENT and
                    task.elapsed_milliseconds() - last_known_heat_ms <= ESCAPE_CHARGE_UNKNOWN_GRACE_MS
                )
                if charge_grace:
                    emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="HEAT_UNKNOWN_ESCAPE_CHARGE_GRACE:" + str(last_known_heat_percent), heat_state=heat_state, heat_percent=heat_percent)
                elif unknown_heat_count >= MAX_UNKNOWN_HEAT_SAMPLES:
                    emit_update("SAFETY_GATE", target_name, sample, command_count, stable=stable, reason="HEAT_UNKNOWN_LIMIT_REACHED", heat_state=heat_state, heat_percent=heat_percent)
                    fail("visible target alignment heat remained UNKNOWN for three consecutive samples")
        observation_mode = "ESCAPE_VECTOR_POSITION"
        observation_hint = None
        if position_source == "ESCAPE_VECTOR":
            attempt = action.try_call(id="elite-dangerous/escape-vector-visible-position", inputs={})
        elif relocalization_state == "TRIGGERED":
            observation_mode = "RETICLE_RELOCALIZATION"
            relocalization_attempt = 1
            observation_hint = alternate_hint
            attempt = action.try_call(
                id="elite-dangerous/supercruise-visible-reticle-position",
                inputs={"hintX": alternate_hint[0], "hintY": alternate_hint[1], "evidencePolicy": "HUD_OVERLAY_AWARE"},
            )
        elif tracked_target != None and (reticle_track != None or tracked_samples_since_identity < DESTINATION_IDENTITY_REVALIDATION_TRACKED_SAMPLES) and trackable_hint_coordinates(tracking_hint_for_target(tracked_target, confirmed_hint_profile, tracked_target_has_detected_center)):
            observation_hint = tracking_hint_for_target(tracked_target, confirmed_hint_profile, tracked_target_has_detected_center)
            if reticle_track != None:
                track_inputs = {"hintX": observation_hint[0], "hintY": observation_hint[1]}
                if reticle_track["features"] == None:
                    observation_mode = "MULTI_ARC_SEED"
                    track_inputs["seedLabel"] = reticle_track["seedLabel"]
                else:
                    observation_mode = "MULTI_ARC_TRACKING"
                    track_inputs["trackState"] = reticle_track["features"]
                attempt = action.try_call(id="elite-dangerous/track-visible-target-reticle", inputs=track_inputs)
            else:
                observation_mode = "RETICLE_TRACKING"
                attempt = action.try_call(
                    id="elite-dangerous/supercruise-visible-reticle-position",
                    inputs={"hintX": observation_hint[0], "hintY": observation_hint[1], "evidencePolicy": "HUD_OVERLAY_AWARE"},
                )
        else:
            observation_mode = "IDENTITY_ACQUISITION"
            attempt = action.try_call(id="elite-dangerous/supercruise-target-position", inputs={"targetName": target_name, "reticleEvidencePolicy": "HUD_OVERLAY_AWARE"})
        if not attempt["ok"]:
            text = attempt["error"]
            bounded = text if len(text) <= 512 else text[:512]
            if attempt["errorCode"] == "JOB_DEADLINE_EXCEEDED":
                deadline_count += 1
                emit_update("OBSERVATION_ERROR", target_name, sample, command_count, stable=stable, reason="TARGET_POSITION_DEADLINE_RETRY", error_code=attempt["errorCode"], error=bounded, heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
                if deadline_count > MAX_DEADLINE_ERRORS:
                    fail("visible target deadline error limit exceeded after five skipped errors: " + text)
                wait_for_cadence(started_ms, position_source)
                continue
            if transient_wgc_region_capture_error(text):
                wgc_capture_error_count += 1
                emit_update("OBSERVATION_ERROR", target_name, sample, command_count, stable=stable, reason="TARGET_POSITION_WGC_CAPTURE_RETRY", error_code=attempt["errorCode"], error=bounded, heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
                if wgc_capture_error_count > MAX_WGC_CAPTURE_ERRORS:
                    fail("visible target WGC region capture error limit exceeded after five skipped errors: " + text)
                wait_for_cadence(started_ms, position_source)
                continue
            emit_update("OBSERVATION_ERROR", target_name, sample, command_count, stable=stable, reason="TARGET_POSITION_OBSERVATION_FAILED", error_code=attempt["errorCode"], error=bounded, heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
            fail("visible target observation failed: " + text)

        if refresh_projected_heat(target_name, sample, command_count, stable, blue_zone_gate, thermal) != None:
            stable = 0
            emit_update("OBSERVING", target_name, sample, command_count, reason="HEAT_REFRESH_DISCARDED_PREVIOUS_TARGET_FRAME")
            wait_for_cadence(started_ms, position_source)
            continue
        target = attempt["output"]["target"]
        if observation_hint != None:
            target["trackingHintX"] = observation_hint[0]
            target["trackingHintY"] = observation_hint[1]
        if observation_mode in ["RETICLE_TRACKING", "RETICLE_RELOCALIZATION"]:
            target["reticleCapturedAt"] = attempt["output"]["evidence"]["capturedAt"]
            target["reticleDiagnostics"] = reticle_diagnostics(attempt["output"]["evidence"])
        if observation_mode in ["MULTI_ARC_SEED", "MULTI_ARC_TRACKING"]:
            observation = attempt["output"]
            evidence = observation["evidence"]
            target["reticleCapturedAt"] = evidence["capturedAt"]
            target["reticleTrackingEvidence"] = evidence
            captured = capture_order(evidence["capturedAt"])
            if reticle_track["lastCapture"] != None and (captured <= reticle_track["lastCapture"] or evidence["processId"] != reticle_track["processId"]):
                emit_update("OBSERVATION_ERROR", target_name, sample, command_count, target=target, reason="MULTI_ARC_FRAME_PROVENANCE_CHANGED", observation_mode=observation_mode)
                fail("visible reticle tracking requires a new capture from the same foreground process")
            reticle_track["lastCapture"] = captured
            reticle_track["processId"] = evidence["processId"]
            if observation["trackStatus"] == "SEEDED" and observation_mode == "MULTI_ARC_SEED":
                tracked_target = target
                reticle_track["features"] = observation["trackState"]
                emit_update("OBSERVING", target_name, sample, command_count, target=target, reason="MULTI_ARC_SEEDED_AWAITING_CURRENT_LABEL_TRACK", observation_mode=observation_mode)
                wait_for_cadence(started_ms, position_source)
                continue
            if observation["trackStatus"] == "TRACKED" and observation_mode == "MULTI_ARC_TRACKING":
                reticle_track["features"] = observation["trackState"]
                reticle_track["retriedStationary"] = False
            elif observation["trackStatus"] != "UNKNOWN":
                fail("visible reticle tracking returned an inconsistent observation phase")
        final_target = target
        if observation_mode == "RETICLE_RELOCALIZATION":
            candidate_tracking_hint = tracking_hint_for_target(target, confirmed_hint_profile, True) if target["state"] == "DETECTED" else None
            if target["state"] != "DETECTED" or not trackable_hint_coordinates(candidate_tracking_hint):
                relocalization_state = "MISS"
                emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=0, reason="PROFILE_HINT_RELOCALIZATION_UNKNOWN", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
                fail("profile reticle hint did not produce an unambiguous current-frame position: " + target["reason"])
            tracked_target = target
            tracked_target_has_detected_center = True
            relocalization_candidate = target
            tracked_samples_since_identity = 0
            relocalization_state = "CANDIDATE_FOUND"
            unknown_count = 0
            stable = 0
            entered_center_gate = False
            boundary_jitter_samples = 0
            emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=0, reason="PROFILE_HINT_CANDIDATE_AWAITING_FRESH_TRACK", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
            wait_for_cadence(started_ms, position_source)
            continue
        if target["state"] != "DETECTED":
            unknown_count += 1
            stable = 0
            entered_center_gate = False
            boundary_jitter_samples = 0
            if observation_mode in ["MULTI_ARC_SEED", "MULTI_ARC_TRACKING"]:
                if observation_mode == "MULTI_ARC_TRACKING" and not reticle_track["retriedStationary"] and target["reason"] != "TRACK_CENTER_AMBIGUOUS":
                    reticle_track["retriedStationary"] = True
                    unknown_reason = "MULTI_ARC_REOBSERVE_WITHOUT_STEERING"
                else:
                    tracked_target = None
                    tracked_target_has_detected_center = False
                    reticle_track = None
                    unknown_reason = "RETICLE_TRACKING_LOST_REACQUIRE_IDENTITY"
            elif observation_mode == "RETICLE_TRACKING":
                if relocalization_state == "CANDIDATE_FOUND":
                    relocalization_state = "MISS"
                    emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=stable, reason="RELOCALIZED_CANDIDATE_LOCAL_VALIDATION_UNKNOWN", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
                    fail("relocalized reticle candidate was not confirmed by the next current-frame local track")
                elif center_hint_confirmed:
                    # The caller has already bound identity and the previous
                    # current-frame local result supplied this hint. Preserve
                    # that hint only for bounded stationary re-observation; an
                    # UNKNOWN frame still sends no input and eight consecutive
                    # misses still fail.
                    tracked_samples_since_identity = 0
                    unknown_reason = "RETICLE_TRACKING_LOST_RETRY_CONFIRMED_HINT"
                else:
                    tracked_target = None
                    tracked_target_has_detected_center = False
                    tracked_samples_since_identity = 0
                    unknown_reason = "RETICLE_TRACKING_LOST_REACQUIRE_IDENTITY"
            else:
                unknown_reason = "VISIBLE_TARGET_UNKNOWN"
            emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=stable, reason=unknown_reason, heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
            if unknown_count >= TRANSIENT_UNKNOWN_LIMIT:
                fail("visible target remained UNKNOWN after its bounded observation window")
            wait_for_cadence(started_ms, position_source)
            continue
        unknown_count = 0
        if observation_mode == "RETICLE_TRACKING":
            if relocalization_state == "CANDIDATE_FOUND":
                delta_x = target["referenceX"] - relocalization_candidate["referenceX"]
                delta_y = target["referenceY"] - relocalization_candidate["referenceY"]
                validation_delta_squared = delta_x * delta_x + delta_y * delta_y
                if validation_delta_squared > RELOCALIZATION_VALIDATION_MAX_DELTA_SQUARED:
                    relocalization_state = "CONTRADICTED"
                    emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=0, reason="RELOCALIZED_CANDIDATE_LOCAL_VALIDATION_CONTRADICTED_SQUARED:" + str(validation_delta_squared), heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
                    fail("relocalized reticle candidate contradicted the next current-frame local track")
                relocalization_state = "VALIDATED"
                emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=0, reason="RELOCALIZED_CANDIDATE_VALIDATED_BY_FRESH_LOCAL_TRACK", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, relocalization_state=relocalization_state, relocalization_attempt=relocalization_attempt, confirmed_hint_profile=confirmed_hint_profile, relocalization_hint_x=None if alternate_hint == None else alternate_hint[0], relocalization_hint_y=None if alternate_hint == None else alternate_hint[1])
        if position_source == "DESTINATION":
            tracked_target = target
            tracked_target_has_detected_center = True
            if observation_mode == "IDENTITY_ACQUISITION":
                tracked_samples_since_identity = 0
                reticle_track = None
                if not center_hint_confirmed and target.get("presentation") == "SOLID" and target.get("labelBounds") != None:
                    reticle_track = {"seedLabel": target["labelBounds"], "features": None, "lastCapture": None, "processId": None, "retriedStationary": False}
                # The sequential OCR bands supply identity and a hint. A
                # subsequent current-frame track must establish position.
                stable = 0
                entered_center_gate = False
                boundary_jitter_samples = 0
                emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=stable, reason="IDENTITY_ACQUIRED_AWAITING_FRESH_RETICLE_TRACK", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode)
                continue
            else:
                tracked_samples_since_identity += 1

        if target["centerDistancePixels"] <= CENTER_RADIUS_PIXELS:
            entered_center_gate = True
            stable += 1
            emit_update("VERIFYING_CENTER", target_name, sample, command_count, target=target, stable=stable, reason="VISIBLE_TARGET_CENTER_CANDIDATE", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode)
            if stable >= stable_confirmations_required:
                emit_update("COMPLETED", target_name, sample, command_count, target=target, stable=stable, reason="VISIBLE_TARGET_STABLY_CENTERED", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode)
                stream.activity(message="Visible target precisely aligned", level="info")
                return {
                    "schemaVersion": 2,
                    "task": "ALIGN_VISIBLE_TARGET",
                    "completed": True,
                    "targetName": target_name,
                    "sampleCount": sample,
                    "commandCount": command_count,
                    "stableConfirmations": stable,
                    "blueZoneConfirmations": blue_zone_gate["confirmations"],
                    "completionEvidence": "VISIBLE_TARGET_STABLY_CENTERED",
                    "finalTarget": final_target,
                    "heatProjectionUsed": thermal["everUsed"],
                    "heatProjection": heat_projection(thermal),
                }
            wait_for_cadence(started_ms, position_source)
            continue

        if position_source == "DESTINATION" and entered_center_gate and target["centerDistancePixels"] <= DESTINATION_VERIFY_JITTER_RADIUS_PIXELS:
            if boundary_jitter_samples < DESTINATION_VERIFY_JITTER_SAMPLES:
                stable = 0
                boundary_jitter_samples += 1
                emit_update("OBSERVING", target_name, sample, command_count, target=target, stable=stable, reason="CENTER_BOUNDARY_JITTER_TOLERATED", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode)
                wait_for_cadence(started_ms, position_source)
                continue
            emit_update("OBSERVING", target_name, sample, command_count, target=target, reason="CENTER_BOUNDARY_JITTER_BUDGET_EXHAUSTED", heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode)

        stable = 0
        entered_center_gate = False
        boundary_jitter_samples = 0
        if command_count >= MAX_COMMANDS:
            fail("visible target alignment exhausted the bounded command limit")
        pulse = choose_command(target, position_source)
        if pulse == None:
            fail("visible target remained outside center but no correction command was available")
        command = pulse[0]
        hold_ms = pulse[1]
        pulse_estimate = None
        if observation_mode in ["RETICLE_TRACKING", "MULTI_ARC_TRACKING"] and confirmed_hint_profile == "NONE":
            pulse_estimate = estimate_destination_pulse(target, sample, command, previous_destination_pulse)
            if pulse_estimate != None:
                hold_ms = pulse_estimate["holdMs"]
        if refresh_projected_heat(target_name, sample, command_count, stable, blue_zone_gate, thermal, hold_ms) != None:
            emit_update("OBSERVING", target_name, sample, command_count, reason="HEAT_REFRESH_DISCARDED_PREVIOUS_TARGET_FRAME")
            wait_for_cadence(started_ms, position_source)
            continue
        result = action.call(id="elite-dangerous/ship-attitude-control", inputs={"control": command, "holdMs": hold_ms})
        if observation_mode in ["RETICLE_TRACKING", "MULTI_ARC_TRACKING"]:
            previous_destination_pulse = {"sample": sample, "control": command, "holdMs": hold_ms, "offsetX": target["offsetX"], "offsetY": target["offsetY"]}
        command_count += 1
        stream.activity(message=command + " visible-target pulse for " + str(hold_ms) + " ms", level="info")
        emit_update("ALIGNING", target_name, sample, command_count, target=target, command=command, hold_ms=hold_ms, reason=result["control"], heat_state=heat_state, heat_percent=heat_percent, observation_mode=observation_mode, pulse_estimate=pulse_estimate)
        wait_for_cadence(started_ms, position_source)

    fail("visible target did not reach stable center before the sample limit")
