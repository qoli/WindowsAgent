POLL_MS = 250
BASELINE_MAX_SAMPLES = 5
NAMED_BASELINE_MAX_SAMPLES = 10
MAX_DISTANCE_STEP_METERS = 1000.0
TREND_EPSILON_METERS = 10.0
MOVING_AWAY_LIMIT = 2
PROJECTION_MAX_AGE_MS = 5000
PROJECTION_LOOKAHEAD_MS = 1500
PROJECTION_RATE_FLOOR_MPS = 500.0
DISPLAY_ROUNDING_METERS = 100.0
STOPPED_CONFIRMATIONS = 3
DISTANCE_CONFIRMATIONS = 2

def emit_update(phase, sample, commanded_throttle, observed_distance, accepted_distance, target_distance, elapsed_ms, remaining_ms, trend, last_command=None, reason=None, distance_evidence=None, distance_source=None, projection=None, stop_evidence=None):
    stream.emit(
        type="action.advance-toward-station.update",
        payload={
            "phase": phase,
            "sample": sample,
            "commandedThrottle": commanded_throttle,
            "observedStationDistanceMeters": observed_distance,
            "acceptedStationDistanceMeters": accepted_distance,
            "stopAtStationDistanceMeters": target_distance,
            "elapsedMs": elapsed_ms,
            "remainingMs": remaining_ms,
            "stationDistanceTrend": trend,
            "evidenceSource": distance_source if distance_source != None else ("TARGET_LOCK_HUD_OCR" if distance_evidence == None else distance_evidence["source"]),
            "lastCommand": last_command,
            "reason": reason,
            "distanceEvidence": distance_evidence,
            "distanceProjection": projection,
            "stopEvidence": stop_evidence,
        },
    )

def observe_station_distance(target_name):
    inputs = {} if target_name == None else {"targetName": target_name}
    source = "TARGET_LOCK_HUD_OCR" if target_name == None else "FORWARD_NAMED_TARGET_HUD_OCR"
    started_ms = task.elapsed_milliseconds()
    attempt = action.try_call(id="elite-dangerous/request-docking-range", inputs=inputs)
    if not attempt["ok"]:
        return {"ok": False, "childFailed": True, "reason": "STATION_DISTANCE_OBSERVATION_FAILED: " + attempt["error"][:384], "distance": None, "startedMs": started_ms, "evidence": {
            "state": None, "displayText": None, "unit": None, "rawTexts": [],
            "detectionConfidence": None, "recognitionConfidence": None,
            "capturedAt": None, "errorCode": attempt["errorCode"],
            "source": source, "expectedTargetName": target_name, "matchedTargetName": None,
        }}
    gate = attempt["output"]["requestDockingRange"]
    evidence = {
        "state": gate["state"],
        "displayText": None if gate.get("displayText") == None else gate["displayText"][:128],
        "unit": gate.get("unit"),
        "rawTexts": [text[:128] for text in gate["evidence"].get("rawTexts", [])[:8]],
        "detectionConfidence": gate["evidence"].get("detectionConfidence"),
        "recognitionConfidence": gate["evidence"].get("recognitionConfidence"),
        "capturedAt": attempt["output"].get("profile", {}).get("capturedAt"),
        "errorCode": None,
        "source": source,
        "expectedTargetName": target_name,
        "matchedTargetName": gate["evidence"].get("matchedTargetName"),
    }
    if gate["state"] == "UNKNOWN" or gate["distanceMeters"] == None:
        return {"ok": False, "childFailed": False, "reason": "STATION_DISTANCE_UNKNOWN: " + gate["evidence"]["reason"], "distance": None, "startedMs": started_ms, "evidence": evidence}
    return {"ok": True, "childFailed": False, "reason": gate["evidence"]["reason"], "distance": gate["distanceMeters"], "startedMs": started_ms, "evidence": evidence}

def newer_capture(current, previous):
    # The observer emits UTC RFC3339Nano. Strip Z so an exact second sorts
    # before the fractional timestamps in that same second.
    return current != None and (previous == None or current.rstrip("Z") > previous.rstrip("Z"))

def named_distance_has_current_evidence(observation, previous):
    evidence = observation["evidence"]
    return (observation["ok"] and evidence["unit"] in ["M", "KM"] and
            evidence["matchedTargetName"] != None and
            newer_capture(evidence["capturedAt"], previous))

def has_flag(flags, flag):
    return (flags // flag) % 2 == 1

def require_compatible_flight_mode():
    status = action.call(id="elite-dangerous/filesystem/status", inputs={})
    if status["state"] != "AVAILABLE":
        fail("Station approach projection requires available Status.json flight flags")
    data = status["data"]
    flags = data.get("Flags")
    flags2 = data.get("Flags2")
    if flags == None or flags2 == None:
        fail("Station approach projection could not read Status.json flight flags")
    # Docked, landed, Supercruise, Flight Assist off, or FSD charging.
    if any([has_flag(flags, bit) for bit in [1, 2, 16, 32, 131072]]) or has_flag(flags2, 524288):
        fail("Station approach projection requires normal space with Flight Assist engaged")
    # The game can leave the file timestamp unchanged while its mode is
    # unchanged. These flags are a contradiction check, not the range clock.
    return {"timestamp": status["source"]["sourceTimestamp"], "freshness": status["freshness"]}

def observed_closing_speed(anchor, observation):
    interval_ms = observation["startedMs"] - anchor["startedMs"]
    if interval_ms <= 0:
        return 0.0
    return max(0.0, (anchor["distance"] - observation["distance"]) * 1000.0 / interval_ms)

def named_distance_step(anchor, observed_at_ms, rate_limit):
    age_ms = max(0, observed_at_ms - anchor["startedMs"])
    return min(MAX_DISTANCE_STEP_METERS, DISPLAY_ROUNDING_METERS + rate_limit * age_ms / 1000.0)

def project_distance(anchor, closing_speed, rate_limit, stop_distance, now_ms, flight_mode=None):
    age_ms = max(0, now_ms - anchor["startedMs"])
    projected = max(0.0, anchor["distance"] - closing_speed * age_ms / 1000.0)
    lower_bound = max(0.0, anchor["distance"] - DISPLAY_ROUNDING_METERS - rate_limit * (age_ms + PROJECTION_LOOKAHEAD_MS) / 1000.0)
    reason = "HEADROOM_AVAILABLE"
    if age_ms + PROJECTION_LOOKAHEAD_MS > PROJECTION_MAX_AGE_MS:
        reason = "ANCHOR_EXPIRED"
    elif lower_bound <= stop_distance:
        reason = "STOP_DISTANCE_WITHIN_PROJECTION_MARGIN"
    return {
        "allowed": reason == "HEADROOM_AVAILABLE",
        "reason": reason,
        "anchorDistanceMeters": anchor["distance"],
        "anchorCapturedAt": anchor["evidence"]["capturedAt"],
        "ageMs": age_ms,
        "closingSpeedMetersPerSecond": closing_speed,
        "assumedUpperSpeedMetersPerSecond": rate_limit,
        "estimatedDistanceMeters": projected,
        "lowerDistanceAfterLookaheadMeters": lower_bound,
        "lookaheadMs": PROJECTION_LOOKAHEAD_MS,
        "statusTimestamp": None if flight_mode == None else flight_mode["timestamp"],
        "statusFreshness": None if flight_mode == None else flight_mode["freshness"],
    }

def recover_approach_view(target_name):
    require_compatible_flight_mode()
    alignment = action.call(id="elite-dangerous/align-station-target", inputs={
        "targetName": target_name, "mode": "ALIGN", "targetMotion": "STATIC",
        "alignmentPurpose": "DOCKING_APPROACH", "dockingAimOffsetX": -6,
        "stopBeforeAlign": False, "controlProfile": "NORMAL_SPACE",
    })
    if not alignment["completed"] or alignment["finalPhase"] != "COMPLETED" or alignment["stableConfirmations"] < 3:
        fail("Station approach Compass correction did not settle")

def verify_braked_distance(target_name, anchor, sample, target_distance, started_ms, max_duration_ms, rate_limit, allow_compass_recovery, last_recovery_distance):
    stopped_count = 0
    previous_speed_capture = None
    range_count = 0
    candidate = None
    previous_range_capture = anchor["evidence"]["capturedAt"]
    while task.elapsed_milliseconds() - started_ms < max_duration_ms:
        observation = observe_station_distance(target_name)
        sample += 1
        now_ms = task.elapsed_milliseconds()
        elapsed_ms = now_ms - started_ms
        if observation["childFailed"]:
            emit_update("STOPPING", sample, 0, None, anchor["distance"], target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "UNKNOWN", reason=observation["reason"], distance_evidence=observation["evidence"])
            fail("Station distance observation failed while braking: " + str(observation["evidence"]["errorCode"]))

        distance = observation["distance"]
        # Require a plausible step from the last accepted reading. Successful
        # readings refresh this local track even while the ship is coasting.
        reference = anchor if candidate == None else candidate
        valid = named_distance_has_current_evidence(observation, previous_range_capture) and abs(distance - reference["distance"]) <= named_distance_step(reference, now_ms, rate_limit)
        closing_speed = 0.0
        if valid:
            previous_range_capture = observation["evidence"]["capturedAt"]
            if candidate != None and (candidate["distance"] <= target_distance) == (distance <= target_distance):
                range_count += 1
                closing_speed = observed_closing_speed(candidate, observation)
            else:
                range_count = 1
            candidate = observation

        speed_state = None
        speed_capture = None
        fresh_speed = False
        latest_measurement = anchor if candidate == None else candidate
        can_realign = allow_compass_recovery and (
            last_recovery_distance == None or latest_measurement["distance"] <= last_recovery_distance - DISPLAY_ROUNDING_METERS
        )
        view_lost = can_realign and now_ms - latest_measurement["startedMs"] >= PROJECTION_MAX_AGE_MS
        verifying_arrival = candidate != None and candidate["distance"] <= target_distance
        if (verifying_arrival or view_lost) and elapsed_ms < max_duration_ms:
            speed_observation = action.call(id="elite-dangerous/ship-speed", inputs={})
            speed_state = speed_observation["speed"]["state"]
            speed_capture = speed_observation["profile"]["capturedAt"]
            fresh_speed = newer_capture(speed_capture, previous_speed_capture)
            if fresh_speed:
                previous_speed_capture = speed_capture
                if speed_state == "STOPPED":
                    stopped_count += 1
                elif speed_state in ["MOVING", "LOW_SPEED"]:
                    stopped_count = 0
            elapsed_ms = task.elapsed_milliseconds() - started_ms
        else:
            stopped_count = 0

        stop_evidence = {"speedState": speed_state, "speedCapturedAt": speed_capture, "stoppedConfirmations": stopped_count, "distanceConfirmations": range_count}
        trend = "REACQUIRING_MEASURED_DISTANCE" if speed_state == None else "VERIFYING_STOPPED_DISTANCE"
        reason = observation["reason"] if valid or not observation["ok"] else "BRAKED_DISTANCE_NOT_TRUSTED"
        accepted = candidate["distance"] if candidate != None else anchor["distance"]
        emit_update("STOPPING", sample, 0, distance, accepted, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), trend, reason=reason, distance_evidence=observation["evidence"], stop_evidence=stop_evidence)
        if elapsed_ms < max_duration_ms and valid and range_count >= DISTANCE_CONFIRMATIONS:
            # When two live readings have already re-established the range
            # outside the goal, continue under measurement without waiting
            # for a full stop. If current motion can reach the goal during
            # the next lookahead, leave throttle at zero and confirm arrival.
            measured_headroom = distance - closing_speed * PROJECTION_LOOKAHEAD_MS / 1000.0
            resume = distance > target_distance and measured_headroom > target_distance
            arrived = distance <= target_distance and fresh_speed and speed_state == "STOPPED" and stopped_count >= STOPPED_CONFIRMATIONS
            if resume or arrived:
                return {"observation": observation, "sample": sample, "elapsedMs": elapsed_ms, "stopEvidence": stop_evidence, "closingSpeed": closing_speed, "lastRecoveryDistance": last_recovery_distance}
        if elapsed_ms < max_duration_ms and view_lost and fresh_speed and speed_state == "STOPPED" and stopped_count >= STOPPED_CONFIRMATIONS:
            emit_update("STOPPING", sample, 0, None, accepted, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "REACQUIRING_MEASURED_DISTANCE", last_command="ALIGN_STATION_TARGET", reason="NAMED_RANGE_LOST_AND_SHIP_STOPPED", stop_evidence=stop_evidence)
            recover_approach_view(target_name)
            last_recovery_distance = latest_measurement["distance"]
            anchor = latest_measurement
            candidate = None
            range_count = 0
            stopped_count = 0
        task.sleep(milliseconds=POLL_MS)
    fail("Station approach timed out at zero throttle before range reacquisition or stopped arrival could be confirmed")

def remaining_time(max_duration_ms, elapsed_ms):
    remaining = max_duration_ms - elapsed_ms
    return 0 if remaining < 0 else remaining

def stop_and_fail(message, sample, observed_distance, accepted_distance, target_distance, elapsed_ms, max_duration_ms, trend, reason, distance_evidence=None, distance_source=None):
    stop_result = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
    action.clear_on_failure()
    emit_update("STOPPING", sample, 0, observed_distance, accepted_distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), trend, last_command=stop_result["control"], reason=reason, distance_evidence=distance_evidence, distance_source=distance_source)
    fail(message)

def completed_output(final_phase, throttle_percent, target_distance, initial_distance, final_distance, elapsed_ms, sample_count, stop_result, distance_source, projected_count=0, reacquisition_count=0):
    return {
        "schemaVersion": 1,
        "task": "ADVANCE_TOWARD_STATION",
        "completed": True,
        "finalPhase": final_phase,
        "throttlePercent": throttle_percent,
        "stopAtStationDistanceMeters": target_distance,
        "initialStationDistanceMeters": initial_distance,
        "finalStationDistanceMeters": final_distance,
        "elapsedMs": elapsed_ms,
        "sampleCount": sample_count,
        "stopResult": stop_result,
        "distanceSource": distance_source,
        "projectedSampleCount": projected_count,
        "brakedReacquisitionCount": reacquisition_count,
    }

def start_throttle(throttle_percent):
    action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)
    return action.call(id="elite-dangerous/set-throttle", inputs={"percent": throttle_percent})

def advance_named(target_name, throttle_percent, target_distance, max_duration_ms, anchor, sample, allow_compass_recovery):
    require_compatible_flight_mode()
    initial_distance = anchor["distance"]
    distance_source = anchor["evidence"]["source"]
    started_ms = task.elapsed_milliseconds()
    throttle_result = start_throttle(throttle_percent)
    emit_update("ADVANCING", sample, throttle_percent, initial_distance, initial_distance, target_distance, 0, max_duration_ms, "BASELINE", last_command=throttle_result["control"], reason="FORWARD_THROTTLE_APPLIED", distance_evidence=anchor["evidence"])
    closing_speed = 0.0
    rate_limit = PROJECTION_RATE_FLOOR_MPS
    moving_away_count = 0
    projected_count = 0
    reacquisition_count = 0
    last_recovery_distance = None
    while True:
        elapsed_ms = task.elapsed_milliseconds() - started_ms
        if elapsed_ms >= max_duration_ms:
            stop_and_fail("Timed advance reached maxDurationMs before the Station HUD distance target", sample, None, anchor["distance"], target_distance, elapsed_ms, max_duration_ms, "TIMED_OUT", "MAX_DURATION_REACHED", distance_source=distance_source)

        observation = observe_station_distance(target_name)
        sample += 1
        now_ms = task.elapsed_milliseconds()
        elapsed_ms = now_ms - started_ms
        distance = observation["distance"]
        if observation["childFailed"]:
            stop_and_fail("Station distance observation failed while advancing: " + str(observation["evidence"]["errorCode"]), sample, None, anchor["distance"], target_distance, elapsed_ms, max_duration_ms, "UNKNOWN", observation["reason"], distance_evidence=observation["evidence"])
        if elapsed_ms >= max_duration_ms:
            stop_and_fail("Timed advance reached maxDurationMs before the Station HUD distance target", sample, distance, anchor["distance"], target_distance, elapsed_ms, max_duration_ms, "TIMED_OUT", "MAX_DURATION_REACHED", distance_evidence=observation["evidence"])

        rejected_reason = None
        if not observation["ok"]:
            rejected_reason = observation["reason"]
        elif not named_distance_has_current_evidence(observation, anchor["evidence"]["capturedAt"]):
            rejected_reason = "NAMED_DISTANCE_EVIDENCE_NOT_CURRENT"
        elif abs(distance - anchor["distance"]) > named_distance_step(anchor, now_ms, rate_limit):
            rejected_reason = "STATION_DISTANCE_DISCONTINUITY"

        projection = None
        stop_reason = "TARGET_DISTANCE_CANDIDATE_STOPPED"
        if rejected_reason != None:
            projection = project_distance(anchor, closing_speed, rate_limit, target_distance, now_ms)
            if projection["allowed"]:
                flight_mode = require_compatible_flight_mode()
                now_ms = task.elapsed_milliseconds()
                elapsed_ms = now_ms - started_ms
                projection = project_distance(anchor, closing_speed, rate_limit, target_distance, now_ms, flight_mode)
            if projection["allowed"] and elapsed_ms < max_duration_ms:
                projected_count += 1
                emit_update("ADVANCING", sample, throttle_percent, distance, anchor["distance"], target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "PROJECTED", reason=rejected_reason, distance_evidence=observation["evidence"], projection=projection)
                task.sleep(milliseconds=POLL_MS)
                continue
            stop_reason = "DISTANCE_PROJECTION_BRAKE: " + rejected_reason
        elif distance > target_distance:
            delta = distance - anchor["distance"]
            trend = "STABLE"
            if delta < -TREND_EPSILON_METERS:
                trend = "DECREASING"
            elif delta > TREND_EPSILON_METERS:
                trend = "INCREASING"
            moving_away_count = moving_away_count + 1 if trend == "INCREASING" else 0
            if moving_away_count >= MOVING_AWAY_LIMIT:
                stop_and_fail("Station HUD distance increased for two consecutive trusted samples", sample, distance, anchor["distance"], target_distance, elapsed_ms, max_duration_ms, trend, "STATION_DISTANCE_MOVING_AWAY", distance_evidence=observation["evidence"])
            closing_speed = observed_closing_speed(anchor, observation)
            rate_limit = max(rate_limit, 2.0 * closing_speed)
            anchor = observation
            emit_update("ADVANCING", sample, throttle_percent, distance, distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), trend, reason=observation["reason"], distance_evidence=observation["evidence"])
            task.sleep(milliseconds=POLL_MS)
            continue
        else:
            anchor = observation

        stop_result = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
        action.clear_on_failure()
        emit_update("STOPPING", sample, 0, distance, anchor["distance"], target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "TARGET_CANDIDATE" if projection == None else "PROJECTED", last_command=stop_result["control"], reason=stop_reason, distance_evidence=observation["evidence"], projection=projection)
        verified = verify_braked_distance(target_name, anchor, sample, target_distance, started_ms, max_duration_ms, rate_limit, allow_compass_recovery, last_recovery_distance)
        anchor = verified["observation"]
        sample = verified["sample"]
        distance = anchor["distance"]
        elapsed_ms = verified["elapsedMs"]
        last_recovery_distance = verified["lastRecoveryDistance"]
        if distance <= target_distance:
            emit_update("COMPLETED", sample, 0, distance, distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "CONFIRMED", last_command=stop_result["control"], reason="STATION_DISTANCE_REACHED", distance_evidence=anchor["evidence"], stop_evidence=verified["stopEvidence"])
            stream.activity(message="Station HUD distance and stopped speed confirmed", level="info")
            return completed_output("STATION_DISTANCE_REACHED", throttle_percent, target_distance, initial_distance, distance, elapsed_ms, sample, stop_result, distance_source, projected_count, reacquisition_count)

        require_compatible_flight_mode()
        elapsed_ms = task.elapsed_milliseconds() - started_ms
        if elapsed_ms >= max_duration_ms:
            fail("Station approach timed out at zero throttle before resuming")
        throttle_result = start_throttle(throttle_percent)
        reacquisition_count += 1
        closing_speed = verified["closingSpeed"]
        rate_limit = max(rate_limit, 2.0 * closing_speed)
        moving_away_count = 0
        emit_update("ADVANCING", sample, throttle_percent, distance, distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "BASELINE", last_command=throttle_result["control"], reason="FORWARD_THROTTLE_RESUMED_AFTER_MEASURED_DISTANCE", distance_evidence=anchor["evidence"], stop_evidence=verified["stopEvidence"])

def main(ctx):
    throttle_percent = int(ctx.inputs["throttlePercent"])
    target_distance = float(ctx.inputs["stopAtStationDistanceMeters"])
    max_duration_ms = int(ctx.inputs["maxDurationMs"])
    target_name = ctx.inputs.get("targetName")
    distance_source = "TARGET_LOCK_HUD_OCR" if target_name == None else "FORWARD_NAMED_TARGET_HUD_OCR"

    stream.activity(message="Establishing Station HUD distance baseline", level="info")
    baseline_candidate = None
    baseline_started_ms = None
    baseline_capture = None
    initial_distance = None
    sample = 0
    baseline_max_samples = BASELINE_MAX_SAMPLES if target_name == None else NAMED_BASELINE_MAX_SAMPLES
    for _ in range(baseline_max_samples):
        sample += 1
        observation = observe_station_distance(target_name)
        observed_distance = observation["distance"]
        if observation["childFailed"]:
            emit_update("PREFLIGHT", sample, None, None, None, target_distance, 0, max_duration_ms, "UNKNOWN", reason=observation["reason"], distance_evidence=observation["evidence"])
            fail("Station distance observation failed before throttle: " + str(observation["evidence"]["errorCode"]))
        trend = "UNKNOWN" if not observation["ok"] else "SEEKING_BASELINE"
        if observation["ok"] and (target_name == None or named_distance_has_current_evidence(observation, baseline_capture)):
            if target_name != None and baseline_started_ms != None and task.elapsed_milliseconds() - baseline_started_ms > PROJECTION_MAX_AGE_MS:
                baseline_candidate = None
            if baseline_candidate == None:
                baseline_candidate = observed_distance
            elif abs(observed_distance - baseline_candidate) <= MAX_DISTANCE_STEP_METERS:
                initial_distance = observed_distance
                emit_update("PREFLIGHT", sample, None, observed_distance, initial_distance, target_distance, 0, max_duration_ms, "BASELINE", reason=observation["reason"], distance_evidence=observation["evidence"])
                break
            else:
                baseline_candidate = observed_distance
                trend = "OUTLIER"
            baseline_started_ms = observation["startedMs"]
            baseline_capture = observation["evidence"]["capturedAt"]
        emit_update("PREFLIGHT", sample, None, observed_distance, None, target_distance, 0, max_duration_ms, trend, reason=observation["reason"], distance_evidence=observation["evidence"])
        if sample < baseline_max_samples:
            task.sleep(milliseconds=POLL_MS)

    if initial_distance == None:
        if target_name != None:
            fail("Named Station HUD distance did not produce a stable baseline; no throttle was applied")
        fail("Station target-lock HUD distance did not produce a stable baseline; no throttle was applied")

    if initial_distance <= target_distance:
        stop_result = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
        emit_update("COMPLETED", sample, 0, initial_distance, initial_distance, target_distance, 0, max_duration_ms, "STOPPED", last_command=stop_result["control"], reason="TARGET_ALREADY_REACHED", distance_evidence=observation["evidence"])
        stream.activity(message="Station target distance already satisfies the requested stop point", level="info")
        return completed_output("TARGET_ALREADY_REACHED", throttle_percent, target_distance, initial_distance, initial_distance, 0, sample, stop_result, distance_source)

    if target_name != None:
        return advance_named(target_name, throttle_percent, target_distance, max_duration_ms, observation, sample, ctx.inputs.get("allowStoppedCompassRecovery", False))

    throttle_result = start_throttle(throttle_percent)
    started_ms = task.elapsed_milliseconds()
    accepted_distance = initial_distance
    moving_away_count = 0
    emit_update("ADVANCING", sample, throttle_percent, initial_distance, accepted_distance, target_distance, 0, max_duration_ms, "BASELINE", last_command=throttle_result["control"], reason="FORWARD_THROTTLE_APPLIED", distance_evidence=observation["evidence"])
    stream.activity(message="Advancing toward Station HUD distance " + str(target_distance) + " m", level="info")

    while True:
        elapsed_ms = task.elapsed_milliseconds() - started_ms
        if elapsed_ms >= max_duration_ms:
            stop_and_fail("Timed advance reached maxDurationMs before the Station HUD distance target", sample, None, accepted_distance, target_distance, elapsed_ms, max_duration_ms, "TIMED_OUT", "MAX_DURATION_REACHED", distance_source=distance_source)

        observation = observe_station_distance(target_name)
        sample += 1
        elapsed_ms = task.elapsed_milliseconds() - started_ms
        observed_distance = observation["distance"]
        if not observation["ok"]:
            stop_and_fail("Station target-lock HUD distance became unavailable while advancing", sample, observed_distance, accepted_distance, target_distance, elapsed_ms, max_duration_ms, "UNKNOWN", observation["reason"], distance_evidence=observation["evidence"])

        delta = observed_distance - accepted_distance
        if abs(delta) > MAX_DISTANCE_STEP_METERS:
            stop_and_fail("Station HUD distance changed discontinuously while advancing", sample, observed_distance, accepted_distance, target_distance, elapsed_ms, max_duration_ms, "OUTLIER", "STATION_DISTANCE_DISCONTINUITY", distance_evidence=observation["evidence"])

        if observed_distance <= target_distance:
            stop_result = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
            action.clear_on_failure()
            emit_update("STOPPING", sample, 0, observed_distance, accepted_distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "TARGET_CANDIDATE", last_command=stop_result["control"], reason="TARGET_DISTANCE_CANDIDATE_STOPPED", distance_evidence=observation["evidence"])
            stream.activity(message="Station distance candidate reached; throttle stopped before confirmation", level="info")
            task.sleep(milliseconds=POLL_MS)
            confirmation = observe_station_distance(target_name)
            sample += 1
            confirmed_distance = confirmation["distance"]
            elapsed_ms = task.elapsed_milliseconds() - started_ms
            if not confirmation["ok"] or confirmed_distance > target_distance or abs(confirmed_distance - observed_distance) > MAX_DISTANCE_STEP_METERS:
                reason = confirmation["reason"] if not confirmation["ok"] else "TARGET_DISTANCE_CONFIRMATION_INCONSISTENT"
                emit_update("STOPPING", sample, 0, confirmed_distance, observed_distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "UNKNOWN", last_command=stop_result["control"], reason=reason, distance_evidence=confirmation["evidence"])
                fail("Station HUD distance target could not be confirmed after throttle stopped")
            emit_update("COMPLETED", sample, 0, confirmed_distance, confirmed_distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), "CONFIRMED", last_command=stop_result["control"], reason="STATION_DISTANCE_REACHED", distance_evidence=confirmation["evidence"])
            stream.activity(message="Station HUD distance reached and throttle stopped", level="info")
            return completed_output("STATION_DISTANCE_REACHED", throttle_percent, target_distance, initial_distance, confirmed_distance, elapsed_ms, sample, stop_result, distance_source)

        trend = "STABLE"
        if delta < -TREND_EPSILON_METERS:
            trend = "DECREASING"
            moving_away_count = 0
        elif delta > TREND_EPSILON_METERS:
            trend = "INCREASING"
            moving_away_count += 1
        else:
            moving_away_count = 0
        accepted_distance = observed_distance
        emit_update("ADVANCING", sample, throttle_percent, observed_distance, accepted_distance, target_distance, elapsed_ms, remaining_time(max_duration_ms, elapsed_ms), trend, reason=observation["reason"], distance_evidence=observation["evidence"])
        if moving_away_count >= MOVING_AWAY_LIMIT:
            stop_and_fail("Station HUD distance increased for two consecutive trusted samples", sample, observed_distance, accepted_distance, target_distance, elapsed_ms, max_duration_ms, "INCREASING", "STATION_DISTANCE_MOVING_AWAY", distance_evidence=observation["evidence"])
        task.sleep(milliseconds=POLL_MS)
