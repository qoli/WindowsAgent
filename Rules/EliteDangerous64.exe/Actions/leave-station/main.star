POLL_MS = 250
AUTO_LAUNCH_START_LIMIT = 600
AUTO_LAUNCH_HANDOVER_LIMIT = 720
DEPARTURE_LIMIT = 600
DEPARTURE_PROGRESS_LIMIT = 20
UNKNOWN_MASS_LOCK_LIMIT = 20
AUTO_LAUNCH_ABSENCE_STABLE = 5
AUTO_LAUNCH_LOW_SPEED_CONFIRMATIONS = 2
AUTO_LAUNCH_LOW_SPEED_WINDOW = 8
# The observed departure window is five minutes. Reserve a minute for the
# verified menu exit, including the game's cooldown.
AUTO_LAUNCH_QUEUE_EXIT_MS = 4 * 60 * 1000
SOLO_REENTRY_SAMPLES = 12
MASS_LOCK_OFF_STABLE = 2
STOP_VERIFICATION_LIMIT = 60
ZERO_SPEED_CONFIRMATIONS = 3
MAX_WGC_ERRORS = 5
RETRYABLE_WGC_ERROR_CODES = [
	"JOB_DEADLINE_EXCEEDED",
	"SCREEN_CAPTURE_FAILED",
    "capture_device_failed",
    "capture_frame_failed",
    "capture_readback_failed",
    "capture_region_shader_failed",
    "capture_session_failed",
    "capture_timeout",
    "capture_tone_map_failed",
]

def unknown_observation(scope):
    return {
        "observationScope": scope,
        "flightStatus": "UNKNOWN",
        "flightPromptText": None,
        "massLock": "UNKNOWN",
        "observedSpeedState": "UNKNOWN",
        "observedSpeedDisplayValue": None,
        "observedSpeedRawCandidate": None,
        "observedSpeedReason": None,
        "observedSpeedRawText": None,
        "observedSpeedRawConfidence": None,
        "observedSpeedConstrainedText": None,
        "observedSpeedConstrainedConfidence": None,
        "observedSpeedRawConstraintMargin": None,
    }

def parse_speed(speed):
    speed_state = speed["speed"]["state"]
    speed_value = speed["speed"]["displayValue"]
    raw_candidate = speed["speed"]["rawCandidate"]
    speed_evidence = speed["speed"]["evidence"]
    if speed_state == "STOPPED" and (speed_value != 0 or raw_candidate != 0):
        fail("ship-speed returned invalid STOPPED values")
    if speed_state == "LOW_SPEED" and (speed_value != None or raw_candidate == None or raw_candidate < 1 or raw_candidate > 9):
        fail("ship-speed returned invalid LOW_SPEED values")
    if speed_state == "MOVING" and (speed_value == None or speed_value < 10 or raw_candidate != speed_value):
        fail("ship-speed returned invalid MOVING values")
    if speed_state == "UNKNOWN" and (speed_value != None or raw_candidate != None):
        fail("ship-speed returned UNKNOWN with a speed value")
    return {
        "observedSpeedState": speed_state,
        "observedSpeedDisplayValue": speed_value,
        "observedSpeedRawCandidate": raw_candidate,
        "observedSpeedReason": speed_evidence["reason"],
        "observedSpeedRawText": speed_evidence["rawText"],
        "observedSpeedRawConfidence": speed_evidence["rawConfidence"],
        "observedSpeedConstrainedText": speed_evidence["constrainedText"],
        "observedSpeedConstrainedConfidence": speed_evidence["constrainedConfidence"],
        "observedSpeedRawConstraintMargin": speed_evidence["rawConstraintMargin"],
    }

def failed_observation(attempt):
    return {"ok": False, "output": None, "error": attempt["error"], "errorCode": attempt["errorCode"]}

def observe():
    flight_attempt = action.try_call(id="elite-dangerous/flight-status", inputs={})
    if not flight_attempt["ok"]:
        return failed_observation(flight_attempt)
    ship_attempt = action.try_call(id="elite-dangerous/ship-status", inputs={})
    if not ship_attempt["ok"]:
        return failed_observation(ship_attempt)
    speed_attempt = action.try_call(id="elite-dangerous/ship-speed", inputs={})
    if not speed_attempt["ok"]:
        return failed_observation(speed_attempt)
    flight = flight_attempt["output"]
    ship = ship_attempt["output"]
    speed = parse_speed(speed_attempt["output"])
    return {"ok": True, "error": None, "errorCode": None, "output": {
        "observationScope": "FULL",
        "flightStatus": flight["flightStatus"]["state"],
        "flightPromptText": flight["source"]["text"],
        "flightPromptCapturedAt": flight.get("recognition", {}).get("evidence", {}).get("capturedAt"),
        "massLock": ship["shipStatus"]["massLock"]["state"],
        "observedSpeedState": speed["observedSpeedState"],
        "observedSpeedDisplayValue": speed["observedSpeedDisplayValue"],
        "observedSpeedRawCandidate": speed["observedSpeedRawCandidate"],
        "observedSpeedReason": speed["observedSpeedReason"],
        "observedSpeedRawText": speed["observedSpeedRawText"],
        "observedSpeedRawConfidence": speed["observedSpeedRawConfidence"],
        "observedSpeedConstrainedText": speed["observedSpeedConstrainedText"],
        "observedSpeedConstrainedConfidence": speed["observedSpeedConstrainedConfidence"],
        "observedSpeedRawConstraintMargin": speed["observedSpeedRawConstraintMargin"],
    }}

def observe_stop_speed():
    speed_attempt = action.try_call(id="elite-dangerous/ship-speed", inputs={})
    if not speed_attempt["ok"]:
        return failed_observation(speed_attempt)
    speed = parse_speed(speed_attempt["output"])
    return {"ok": True, "error": None, "errorCode": None, "output": {
        "observationScope": "SPEED_ONLY",
        "flightStatus": "UNKNOWN",
        "flightPromptText": None,
        "massLock": "UNKNOWN",
        "observedSpeedState": speed["observedSpeedState"],
        "observedSpeedDisplayValue": speed["observedSpeedDisplayValue"],
        "observedSpeedRawCandidate": speed["observedSpeedRawCandidate"],
        "observedSpeedReason": speed["observedSpeedReason"],
        "observedSpeedRawText": speed["observedSpeedRawText"],
        "observedSpeedRawConfidence": speed["observedSpeedRawConfidence"],
        "observedSpeedConstrainedText": speed["observedSpeedConstrainedText"],
        "observedSpeedConstrainedConfidence": speed["observedSpeedConstrainedConfidence"],
        "observedSpeedRawConstraintMargin": speed["observedSpeedRawConstraintMargin"],
    }}

def is_retryable_wgc_error(attempt):
    return attempt["errorCode"] in RETRYABLE_WGC_ERROR_CODES

def gate_state(auto_launch_seen=False, samples_since_auto_launch_seen=None, movement_seen=False, maximum_observed_speed=None, low_speed_confirmations=0, handover_evidence="NONE", handover_candidate=False, decision="WAITING_FOR_AUTO_LAUNCH", samples_since_throttle_zero=None, zero_speed_confirmations=0, stop_decision="NOT_STARTED"):
    return {
        "autoLaunchSeen": auto_launch_seen,
        "samplesSinceAutoLaunchSeen": samples_since_auto_launch_seen,
        "movementSeen": movement_seen,
        "maximumObservedSpeed": maximum_observed_speed,
        "lowSpeedConfirmations": low_speed_confirmations,
        "handoverEvidence": handover_evidence,
        "handoverCandidate": handover_candidate,
        "gateDecision": decision,
        "samplesSinceThrottleZero": samples_since_throttle_zero,
        "zeroSpeedConfirmations": zero_speed_confirmations,
        "stopGateDecision": stop_decision,
    }

def emit_update(phase, sample, observation, gate, commanded_throttle=None, instruction=None, throttle_command=None, observation_error_count=0, observation_error=None, auto_launch_elapsed_ms=None, queue_recovery=None):
    stream.emit(
        type="action.leave-station.update",
        payload={
            "phase": phase,
            "sample": sample,
            "observationScope": observation["observationScope"],
            "flightStatus": observation["flightStatus"],
            "flightPromptText": observation["flightPromptText"],
            "flightPromptCapturedAt": observation.get("flightPromptCapturedAt"),
            "massLock": observation["massLock"],
            "observedSpeedState": observation["observedSpeedState"],
            "observedSpeedDisplayValue": observation["observedSpeedDisplayValue"],
            "observedSpeedRawCandidate": observation["observedSpeedRawCandidate"],
            "observedSpeedReason": observation["observedSpeedReason"],
            "observedSpeedRawText": observation["observedSpeedRawText"],
            "observedSpeedRawConfidence": observation["observedSpeedRawConfidence"],
            "observedSpeedConstrainedText": observation["observedSpeedConstrainedText"],
            "observedSpeedConstrainedConfidence": observation["observedSpeedConstrainedConfidence"],
            "observedSpeedRawConstraintMargin": observation["observedSpeedRawConstraintMargin"],
            "autoLaunchSeen": gate["autoLaunchSeen"],
            "samplesSinceAutoLaunchSeen": gate["samplesSinceAutoLaunchSeen"],
            "movementSeen": gate["movementSeen"],
            "maximumObservedSpeed": gate["maximumObservedSpeed"],
            "lowSpeedConfirmations": gate["lowSpeedConfirmations"],
            "handoverEvidence": gate["handoverEvidence"],
            "handoverCandidate": gate["handoverCandidate"],
            "gateDecision": gate["gateDecision"],
            "samplesSinceThrottleZero": gate["samplesSinceThrottleZero"],
            "zeroSpeedConfirmations": gate["zeroSpeedConfirmations"],
            "stopGateDecision": gate["stopGateDecision"],
            "commandedThrottle": commanded_throttle,
            "instruction": instruction,
            "throttleCommand": throttle_command,
            "observationErrorCount": observation_error_count,
            "observationError": observation_error,
            "autoLaunchElapsedMs": auto_launch_elapsed_ms,
            "queueRecovery": queue_recovery,
        },
    )

def latest_position():
    journal = action.call(id="elite-dangerous/filesystem/journal-navigation-tail", inputs={})
    latest = None
    for event in journal["events"]:
        if event["event"] in ["Location", "Docked", "FSDJump"] and event["timestamp"] != None:
            if latest == None or event["timestamp"] >= latest["timestamp"]:
                latest = event
    return latest

def normal_space_outside_station(flags, flags2):
    # Docked, Landed, Supercruise, MassLocked, FsdCharging, OverHeating.
    for bit in [1, 2, 16, 65536, 131072, 1048576]:
        if (flags // bit) % 2 != 0:
            return False
    return (flags2 // 524288) % 2 == 0  # FsdHyperdriveCharging.

def verify_solo_reentry(sample, gate, origin, loaded_at):
    for _ in range(SOLO_REENTRY_SAMPLES):
        sample += 1
        status = action.call(id="elite-dangerous/filesystem/status", inputs={})
        data = status["data"]
        status_at = status["source"]["sourceTimestamp"]
        if status["state"] == "AVAILABLE" and status["freshness"] == "CURRENT" and data != None and status_at != None and status_at >= loaded_at:
            flags = data.get("Flags")
            flags2 = data.get("Flags2")
            if data.get("GuiFocus") == 0 and type(flags) == "int" and type(flags2) == "int" and normal_space_outside_station(flags, flags2):
                position = latest_position()
                if position != None and position["timestamp"] >= loaded_at and position["timestamp"] > origin["timestamp"]:
                    if position.get("SystemAddress") != origin["SystemAddress"] or position.get("StarSystem") != origin["StarSystem"]:
                        fail("AUTO_LAUNCH_QUEUE_REENTRY_UNVERIFIED: Solo position did not match the origin System")
                    if position["event"] == "Location" and status_at >= position["timestamp"]:
                        recovery = {"gameMode": "Solo", "systemAddress": position["SystemAddress"], "locationTimestamp": position["timestamp"], "statusTimestamp": status_at}
                        outside = unknown_observation("SOLO_REENTRY")
                        outside["massLock"] = "OFF"
                        emit_update("SOLO_REENTRY_CONFIRMED", sample, outside, gate, queue_recovery=recovery)
                        return sample, outside, recovery
        emit_update("VERIFYING_SOLO_REENTRY", sample, unknown_observation("SOLO_REENTRY"), gate)
        task.sleep(milliseconds=500)
    fail("AUTO_LAUNCH_QUEUE_REENTRY_UNVERIFIED: Solo reentry did not confirm normal space outside the origin station")

def recover_from_station_queue(sample, observation, gate, elapsed_ms, wgc_error_count):
    emit_update("RETURNING_TO_MAIN_MENU", sample, observation, gate, instruction="Station departure queue remained stopped; returning to the main menu.", auto_launch_elapsed_ms=elapsed_ms)
    result = action.call(id="elite-dangerous/return-to-main-menu", inputs={})
    if not result["completed"] or result["finalState"] != "MAIN_MENU" or result["mainMenuConfirmations"] != 2:
        fail("Station queue exit did not confirm the main menu")
    emit_update("MAIN_MENU_CONFIRMED", sample, unknown_observation("NONE"), gate, instruction="Main menu confirmed after interrupted departure.", auto_launch_elapsed_ms=elapsed_ms)
    session = action.call(id="elite-dangerous/filesystem/journal-session-tail", inputs={})
    previous_load = session["loadGame"]
    if previous_load == None or previous_load["gameMode"] != "Solo":
        fail("AUTO_LAUNCH_QUEUE_REENTRY_UNVERIFIED: previous Solo session was not confirmed at the main menu")
    origin = latest_position()
    if origin == None or type(origin.get("SystemAddress")) != "int" or origin["SystemAddress"] <= 0 or type(origin.get("StarSystem")) != "string" or not origin["StarSystem"]:
        fail("AUTO_LAUNCH_QUEUE_REENTRY_UNVERIFIED: origin System was unavailable at the main menu")
    emit_update("ENTERING_SOLO", sample, unknown_observation("NONE"), gate)
    solo = action.call(id="elite-dangerous/enter-solo-play", inputs={})
    if not solo["completed"] or solo["finalState"] != "SOLO_COCKPIT" or solo["gameMode"] != "Solo":
        fail("Station queue recovery did not confirm a newly loaded Solo cockpit")
    sample, outside, recovery = verify_solo_reentry(sample, gate, origin, solo["journalTimestamp"])
    return complete_stopped_departure(sample, outside, gate, wgc_error_count, gate["samplesSinceAutoLaunchSeen"], gate["movementSeen"], gate["maximumObservedSpeed"], [], "AUTO_LAUNCH_QUEUE_SOLO_REENTRY", queue_recovery=recovery)

def complete_stopped_departure(sample, observation, gate, wgc_error_count, samples_since_auto_launch_seen, movement_seen, maximum_observed_speed, low_speed_samples, handover_evidence, stop_compensation_registered=False, queue_recovery=None):
    if not stop_compensation_registered:
        action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)
    throttle_0 = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
    stream.activity(message="Throttle set to 0%", level="info")
    action.clear_on_failure()
    gate = gate_state(
        auto_launch_seen=True,
        samples_since_auto_launch_seen=samples_since_auto_launch_seen,
        movement_seen=movement_seen,
        maximum_observed_speed=maximum_observed_speed,
        low_speed_confirmations=len(low_speed_samples),
        handover_evidence=handover_evidence,
        handover_candidate=True,
        decision="MASS_LOCK_RELEASE_CONFIRMED",
        samples_since_throttle_zero=0,
        zero_speed_confirmations=0,
        stop_decision="WAITING_FOR_ZERO_SPEED",
    )
    emit_update("VERIFYING_STOP", sample, observation, gate, commanded_throttle=0, throttle_command=throttle_0)

    zero_speed_confirmations = 0
    for samples_since_throttle_zero in range(1, STOP_VERIFICATION_LIMIT + 1):
        attempt = observe_stop_speed()
        sample += 1
        if not attempt["ok"]:
            if not is_retryable_wgc_error(attempt):
                fail(attempt["error"])
            wgc_error_count += 1
            if wgc_error_count > MAX_WGC_ERRORS:
                fail("WGC observation error limit exceeded after five skipped errors: " + attempt["error"])
            emit_update("OBSERVATION_ERROR", sample, unknown_observation("SPEED_ONLY"), gate, commanded_throttle=0, observation_error_count=wgc_error_count, observation_error=attempt["error"])
            task.sleep(milliseconds=POLL_MS)
            continue
        observation = attempt["output"]

        pixel_confirmed_zero = (
            observation["observedSpeedState"] == "STOPPED" and
            observation["observedSpeedDisplayValue"] == 0 and
            observation["observedSpeedRawCandidate"] == 0 and
            observation["observedSpeedReason"] == "SLASHED_ZERO_GLYPH_CONFIRMED"
        )
        if pixel_confirmed_zero:
            zero_speed_confirmations += 1
            stream.activity(message="Zero speed confirmed " + str(zero_speed_confirmations) + "/3", level="info")
        else:
            zero_speed_confirmations = 0

        stop_decision = "ZERO_SPEED_CONFIRMED" if zero_speed_confirmations >= ZERO_SPEED_CONFIRMATIONS else "WAITING_FOR_ZERO_SPEED"
        gate = gate_state(
            auto_launch_seen=True,
            samples_since_auto_launch_seen=samples_since_auto_launch_seen,
            movement_seen=movement_seen,
            maximum_observed_speed=maximum_observed_speed,
            low_speed_confirmations=len(low_speed_samples),
            handover_evidence=handover_evidence,
            handover_candidate=True,
            decision="MASS_LOCK_RELEASE_CONFIRMED",
            samples_since_throttle_zero=samples_since_throttle_zero,
            zero_speed_confirmations=zero_speed_confirmations,
            stop_decision=stop_decision,
        )
        phase = "COMPLETED" if stop_decision == "ZERO_SPEED_CONFIRMED" else "VERIFYING_STOP"
        emit_update(phase, sample, observation, gate, commanded_throttle=0)
        if stop_decision == "ZERO_SPEED_CONFIRMED":
            stream.activity(message="Departure completed", level="info")
            result = {
                "schemaVersion": 3,
                "task": "LEAVE_STATION",
                "completed": True,
                "finalPhase": "COMPLETED",
                "finalMassLock": "OFF",
                "finalCommandedThrottle": 0,
                "finalStopState": "CONFIRMED",
                "zeroSpeedConfirmations": zero_speed_confirmations,
                "lastObservedSpeedState": observation["observedSpeedState"],
                "lastObservedSpeedDisplayValue": observation["observedSpeedDisplayValue"],
                "lastObservedSpeedRawCandidate": observation["observedSpeedRawCandidate"],
                "lastObservedSpeedRawText": observation["observedSpeedRawText"],
                "lastObservedSpeedConstrainedText": observation["observedSpeedConstrainedText"],
                "lastObservedSpeedConstrainedConfidence": observation["observedSpeedConstrainedConfidence"],
                "lastObservedSpeedRawConstraintMargin": observation["observedSpeedRawConstraintMargin"],
                "sampleCount": sample,
            }
            if queue_recovery != None:
                result["queueRecovery"] = queue_recovery
            return result
        task.sleep(milliseconds=POLL_MS)
    fail("Zero speed was not visually confirmed after throttle 0")

def main(ctx):
    if ctx.inputs["stationConfirmed"] != True:
        fail("stationConfirmed must be true")

    stream.activity(message="Preparing station services and Auto Launch", level="info")
    sample = 0
    unknown = unknown_observation("NONE")
    gate = gate_state()
    wgc_error_count = 0
    emit_update(
        "AWAITING_AUTO_LAUNCH",
        sample,
        unknown,
        gate,
        instruction="Running the deterministic dock-menu service and Auto Launch sequence.",
    )
    action.call(id="elite-dangerous/prepare-auto-launch", inputs={"activateAutoLaunch": True})
    auto_launch_started_ms = task.elapsed_milliseconds()
    stream.activity(message="Auto Launch selection submitted; waiting for visual confirmation", level="info")

    auto_launch_seen = False
    unknown_mass_lock_count = 0
    for _ in range(AUTO_LAUNCH_START_LIMIT):
        attempt = observe()
        sample += 1
        if not attempt["ok"]:
            if not is_retryable_wgc_error(attempt):
                fail(attempt["error"])
            wgc_error_count += 1
            if wgc_error_count > MAX_WGC_ERRORS:
                fail("WGC observation error limit exceeded after five skipped errors: " + attempt["error"])
            emit_update("OBSERVATION_ERROR", sample, unknown_observation("FULL"), gate, observation_error_count=wgc_error_count, observation_error=attempt["error"])
            task.sleep(milliseconds=POLL_MS)
            continue
        observation = attempt["output"]
        if observation["massLock"] == "OFF":
            fail("Mass Lock became OFF before Auto Launch was observed")
        if observation["massLock"] == "UNKNOWN":
            unknown_mass_lock_count += 1
            if unknown_mass_lock_count >= UNKNOWN_MASS_LOCK_LIMIT:
                fail("Mass Lock remained UNKNOWN while awaiting Auto Launch")
        else:
            unknown_mass_lock_count = 0
        if observation["flightStatus"] == "AUTO_LAUNCH" or observation["flightStatus"] == "WAITING_IN_QUEUE":
            auto_launch_seen = True
            stream.activity(message="Auto Launch detected", level="info")
            gate = gate_state(auto_launch_seen=True, samples_since_auto_launch_seen=0, decision="AUTO_LAUNCH_VISIBLE")
            emit_update("AWAITING_AUTO_LAUNCH", sample, observation, gate)
            break
        if observation["flightStatus"] != "UNKNOWN":
            fail("unexpected known flight status while awaiting Auto Launch: " + observation["flightStatus"])
        emit_update("AWAITING_AUTO_LAUNCH", sample, observation, gate)
        task.sleep(milliseconds=POLL_MS)
    if not auto_launch_seen:
        fail("Auto Launch was not observed before the sample limit")

    samples_since_auto_launch_seen = 0
    movement_seen = observation["observedSpeedState"] == "MOVING"
    queue_movement_required = observation["flightStatus"] == "WAITING_IN_QUEUE"
    stationary_queue_seen = queue_movement_required and observation["observedSpeedState"] == "STOPPED"
    maximum_observed_speed = observation["observedSpeedDisplayValue"] if observation["observedSpeedState"] == "MOVING" else None
    low_speed_samples = []
    handover_evidence = "NONE"
    handover_confirmed = False
    unknown_mass_lock_count = 0
    conflicting_prompt_at = None
    for _ in range(AUTO_LAUNCH_HANDOVER_LIMIT):
        attempt = observe()
        sample += 1
        if not attempt["ok"]:
            if not is_retryable_wgc_error(attempt):
                fail(attempt["error"])
            wgc_error_count += 1
            if wgc_error_count > MAX_WGC_ERRORS:
                fail("WGC observation error limit exceeded after five skipped errors: " + attempt["error"])
            emit_update("OBSERVATION_ERROR", sample, unknown_observation("FULL"), gate, observation_error_count=wgc_error_count, observation_error=attempt["error"])
            task.sleep(milliseconds=POLL_MS)
            continue
        observation = attempt["output"]
        mass_lock = observation["massLock"]
        if mass_lock == "UNKNOWN":
            unknown_mass_lock_count += 1
            if unknown_mass_lock_count >= UNKNOWN_MASS_LOCK_LIMIT:
                fail("Mass Lock remained UNKNOWN during Auto Launch")
        else:
            unknown_mass_lock_count = 0
        if mass_lock == "OFF":
            if not movement_seen:
                fail("Mass Lock became OFF before Auto Launch movement was observed")
            handover_evidence = "AUTO_LAUNCH_MASS_LOCK_RELEASE"
            gate = gate_state(
                auto_launch_seen=True,
                samples_since_auto_launch_seen=samples_since_auto_launch_seen,
                movement_seen=True,
                maximum_observed_speed=maximum_observed_speed,
                low_speed_confirmations=len(low_speed_samples),
                handover_evidence=handover_evidence,
                handover_candidate=True,
                decision="MASS_LOCK_RELEASE_CONFIRMED",
            )
            stream.activity(message="Auto Launch released Mass Lock before the throttle handover", level="info")
            emit_update("HANDOVER_CANDIDATE", sample, observation, gate)
            return complete_stopped_departure(sample, observation, gate, wgc_error_count, samples_since_auto_launch_seen, movement_seen, maximum_observed_speed, low_speed_samples, handover_evidence)
        flight_status = observation["flightStatus"]
        if flight_status in ["AUTO_DOCK", "SLOW_DOWN_FOR_AUTO_DOCK"]:
            captured_at = observation.get("flightPromptCapturedAt")
            gate = gate_state(
                auto_launch_seen=True,
                samples_since_auto_launch_seen=0,
                movement_seen=movement_seen,
                maximum_observed_speed=maximum_observed_speed,
                decision="WAITING_FOR_CONSISTENT_FLIGHT_PROMPT",
            )
            emit_update("AUTO_LAUNCH_ACTIVE", sample, observation, gate)
            if captured_at == None:
                fail("Auto Launch conflicting prompt has no capture timestamp")
            if conflicting_prompt_at != None and captured_at != conflicting_prompt_at:
                fail("Two current frames showed a conflicting docking prompt during Auto Launch: " + flight_status)
            conflicting_prompt_at = captured_at
            stationary_queue_seen = False
            samples_since_auto_launch_seen = 0
            low_speed_samples = []
            task.sleep(milliseconds=POLL_MS)
            continue
        conflicting_prompt_at = None

        if flight_status == "WAITING_IN_QUEUE":
            queue_movement_required = True
            if observation["observedSpeedState"] == "STOPPED":
                stationary_queue_seen = True
        if observation["observedSpeedState"] == "MOVING" or flight_status == "AUTO_LAUNCH":
            stationary_queue_seen = False
            if flight_status == "AUTO_LAUNCH" and observation["observedSpeedState"] == "MOVING":
                queue_movement_required = False

        if flight_status == "AUTO_LAUNCH" or flight_status == "WAITING_IN_QUEUE":
            samples_since_auto_launch_seen = 0
            low_speed_samples = []
        elif flight_status == "UNKNOWN":
            samples_since_auto_launch_seen += 1
        else:
            fail("unexpected known flight status during Auto Launch: " + flight_status)

        if observation["observedSpeedState"] == "MOVING":
            speed_value = observation["observedSpeedDisplayValue"]
            if maximum_observed_speed == None or speed_value > maximum_observed_speed:
                maximum_observed_speed = speed_value
            movement_seen = True

        handover_candidate = not queue_movement_required and movement_seen and samples_since_auto_launch_seen >= AUTO_LAUNCH_ABSENCE_STABLE and mass_lock == "ON"
        if handover_candidate:
            if observation["observedSpeedState"] == "STOPPED" or observation["observedSpeedState"] == "LOW_SPEED":
                low_speed_samples.append(sample)
            elif observation["observedSpeedState"] == "MOVING":
                low_speed_samples = []

        recent_low_speed_samples = []
        for low_speed_sample in low_speed_samples:
            if sample - low_speed_sample < AUTO_LAUNCH_LOW_SPEED_WINDOW:
                recent_low_speed_samples.append(low_speed_sample)
        low_speed_samples = recent_low_speed_samples

        if stationary_queue_seen and mass_lock == "ON" and observation["observedSpeedState"] == "STOPPED":
            elapsed_ms = task.elapsed_milliseconds() - auto_launch_started_ms
            if elapsed_ms >= AUTO_LAUNCH_QUEUE_EXIT_MS:
                gate = gate_state(auto_launch_seen=True, samples_since_auto_launch_seen=samples_since_auto_launch_seen, movement_seen=movement_seen, maximum_observed_speed=maximum_observed_speed, decision="STATION_QUEUE_EXIT_BUDGET_REACHED")
                return recover_from_station_queue(sample, observation, gate, elapsed_ms, wgc_error_count)

        decision = "WAITING_FOR_MOVEMENT"
        if flight_status == "AUTO_LAUNCH" or flight_status == "WAITING_IN_QUEUE":
            decision = "AUTO_LAUNCH_VISIBLE"
        elif queue_movement_required:
            decision = "WAITING_FOR_QUEUE_DEPARTURE"
        elif not movement_seen:
            decision = "WAITING_FOR_MOVEMENT"
        elif samples_since_auto_launch_seen < AUTO_LAUNCH_ABSENCE_STABLE:
            decision = "WAITING_FOR_AUTO_LAUNCH_ABSENCE"
        elif mass_lock != "ON":
            decision = "WAITING_FOR_MASS_LOCK"
        elif len(low_speed_samples) >= AUTO_LAUNCH_LOW_SPEED_CONFIRMATIONS:
            decision = "HANDOVER_CONFIRMED"
            handover_evidence = "CLASSIFIED_LOW_SPEED"
            handover_confirmed = True
        else:
            decision = "WAITING_FOR_LOW_SPEED_CONFIRMATION"

        gate = gate_state(
            auto_launch_seen=True,
            samples_since_auto_launch_seen=samples_since_auto_launch_seen,
            movement_seen=movement_seen,
            maximum_observed_speed=maximum_observed_speed,
            low_speed_confirmations=len(low_speed_samples),
            handover_evidence=handover_evidence,
            handover_candidate=handover_candidate,
            decision=decision,
        )
        phase = "HANDOVER_CANDIDATE" if handover_candidate else "AUTO_LAUNCH_ACTIVE"
        emit_update(phase, sample, observation, gate)
        if handover_confirmed:
            break
        task.sleep(milliseconds=POLL_MS)
    if not handover_confirmed:
        fail("Auto Launch visual handover was not confirmed before the sample limit")

    stream.activity(message="Auto Launch handover confirmed", level="info")
    action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)
    throttle_100 = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 100})
    stream.activity(message="Throttle set to 100%", level="info")
    emit_update("DEPARTING", sample, observation, gate, commanded_throttle=100, throttle_command=throttle_100)

    mass_lock_off_count = 0
    unknown_mass_lock_count = 0
    departure_progress_seen = False
    departure_samples = 0
    low_speed_after_full_throttle = 0
    full_throttle_reapplied = False
    for _ in range(DEPARTURE_LIMIT):
        attempt = observe()
        sample += 1
        if not attempt["ok"]:
            if not is_retryable_wgc_error(attempt):
                fail(attempt["error"])
            wgc_error_count += 1
            if wgc_error_count > MAX_WGC_ERRORS:
                fail("WGC observation error limit exceeded after five skipped errors: " + attempt["error"])
            emit_update("OBSERVATION_ERROR", sample, unknown_observation("FULL"), gate, commanded_throttle=100, observation_error_count=wgc_error_count, observation_error=attempt["error"])
            task.sleep(milliseconds=POLL_MS)
            continue
        observation = attempt["output"]
        departure_samples += 1
        if observation["observedSpeedState"] == "MOVING":
            departure_progress_seen = True
        if not departure_progress_seen and departure_samples >= DEPARTURE_PROGRESS_LIMIT:
            fail("Throttle 100 produced no confirmed departure speed progress")
        mass_lock = observation["massLock"]
        if mass_lock == "UNKNOWN":
            unknown_mass_lock_count += 1
            mass_lock_off_count = 0
            if unknown_mass_lock_count >= UNKNOWN_MASS_LOCK_LIMIT:
                fail("Mass Lock remained UNKNOWN during departure")
        elif mass_lock == "OFF":
            unknown_mass_lock_count = 0
            mass_lock_off_count += 1
        else:
            unknown_mass_lock_count = 0
            mass_lock_off_count = 0
        settled_low_speed = mass_lock == "ON" and observation["flightStatus"] == "UNKNOWN" and observation["observedSpeedState"] in ["STOPPED", "LOW_SPEED"]
        low_speed_after_full_throttle = low_speed_after_full_throttle + 1 if settled_low_speed else 0
        reapply_full_throttle = (
            not departure_progress_seen and
            not full_throttle_reapplied and
            departure_samples >= DEPARTURE_PROGRESS_LIMIT // 2 and
            low_speed_after_full_throttle >= AUTO_LAUNCH_LOW_SPEED_CONFIRMATIONS
        )
        departure_decision = "MASS_LOCK_RELEASE_CONFIRMED" if mass_lock_off_count >= MASS_LOCK_OFF_STABLE else "WAITING_FOR_MASS_LOCK_RELEASE"
        throttle_command = None
        if reapply_full_throttle:
            throttle_command = action.call(id="elite-dangerous/set-throttle", inputs={"percent": 100})
            full_throttle_reapplied = True
            departure_decision = "THROTTLE_REAPPLIED_AFTER_CONFIRMED_LOW_SPEED"
            stream.activity(message="Reapplied 100% throttle after confirming low speed in the departure lane", level="info")
        gate = gate_state(
            auto_launch_seen=True,
            samples_since_auto_launch_seen=samples_since_auto_launch_seen,
            movement_seen=movement_seen,
            maximum_observed_speed=maximum_observed_speed,
            low_speed_confirmations=len(low_speed_samples),
            handover_evidence=handover_evidence,
            handover_candidate=True,
            decision=departure_decision,
        )
        emit_update("DEPARTING", sample, observation, gate, commanded_throttle=100, throttle_command=throttle_command)
        if mass_lock_off_count >= MASS_LOCK_OFF_STABLE:
            stream.activity(message="Mass Lock released", level="info")
            return complete_stopped_departure(sample, observation, gate, wgc_error_count, samples_since_auto_launch_seen, movement_seen, maximum_observed_speed, low_speed_samples, handover_evidence, stop_compensation_registered=True)
        task.sleep(milliseconds=POLL_MS)
    fail("Mass Lock did not become OFF before the departure sample limit")
