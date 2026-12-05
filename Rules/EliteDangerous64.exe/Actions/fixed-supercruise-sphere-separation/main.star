POLL_MS = 500
STATUS_OBSERVER_RETRY_LIMIT = 3
DIRECTION_CONFIRMATIONS = 2
DIRECTION_OBSERVATIONS = 2 * DIRECTION_CONFIRMATIONS
TURN_PULSE_MS = 800
FIXED_TURN_PULSES = 8
FIXED_TURN_DURATION_MS = 6400
SEPARATION_DURATION_MS = 30000
SEPARATION_SAMPLES = 60
FINAL_STATUS_CONFIRMATIONS = 2
STELLAR_TURN_LIMIT = 24
STELLAR_EDGE_COLUMN = 32
STELLAR_VIEW_WIDTH = 256
STELLAR_OUTWARD_PROGRESS_COLUMNS = 8
STELLAR_MARGIN_PULSES = 2
STELLAR_CLEAR_SAMPLES = 2
STELLAR_COOLING_SAMPLES = 30

def has_flag(value, bit_value):
    return (value // bit_value) % 2 == 1

def observe_status():
    last_error = None
    for attempt_index in range(STATUS_OBSERVER_RETRY_LIMIT):
        attempt = action.try_call(id="elite-dangerous/filesystem/status", inputs={})
        if attempt["ok"]:
            status = attempt["output"]
            if status["state"] != "AVAILABLE":
                fail("FIXED_SPHERE_SEPARATION_STATUS_UNAVAILABLE: Status.json evidence is required")
            data = status["data"]
            if "Flags" not in data or "Flags2" not in data:
                fail("FIXED_SPHERE_SEPARATION_STATUS_FLAGS_MISSING: Flags and Flags2 are required")
            flags = data["Flags"]
            flags2 = data["Flags2"]
            return {
                "supercruise": has_flag(flags, 16),
                "fsdCharging": has_flag(flags, 131072),
                "overHeating": has_flag(flags, 1048576),
                "fsdHyperdriveCharging": has_flag(flags2, 524288),
                "sourceTimestamp": status["source"]["sourceTimestamp"],
            }
        last_error = attempt["error"]
        if attempt_index + 1 < STATUS_OBSERVER_RETRY_LIMIT:
            task.sleep(milliseconds=250)
    fail("FIXED_SPHERE_SEPARATION_STATUS_OBSERVER_FAILED: " + last_error)

def require_safe_supercruise(status, phase, turning_at_idle=False):
    if not status["supercruise"]:
        fail("FIXED_SPHERE_SEPARATION_SUPERCRUISE_REQUIRED:" + phase)
    if status["fsdCharging"] or status["fsdHyperdriveCharging"]:
        fail("FIXED_SPHERE_SEPARATION_FSD_CHARGE_ACTIVE:" + phase)
    if status["overHeating"] and not turning_at_idle:
        fail("FIXED_SPHERE_SEPARATION_OVERHEATING:" + phase)

def observe_sphere():
    return action.call(id="elite-dangerous/supercruise-sphere-direction", inputs={})

def observe_stellar_limb():
    return action.call(id="elite-dangerous/supercruise-sphere-direction", inputs={"mode": "STELLAR_LIMB"})["stellarLimb"]

def vector_control(control):
    return "_YAW_" in control

def install_failure_compensation(control=None, lease_id=None):
    action.clear_on_failure()
    action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)
    if control != None and lease_id != None:
        action.on_failure(id="elite-dangerous/ship-attitude-vector-hold", inputs={"operation": "STOP", "control": control, "leaseId": lease_id}, critical=True, timeout_milliseconds=2000)

def pulse(control):
    if not vector_control(control):
        return action.call(id="elite-dangerous/ship-attitude-control", inputs={"control": control, "holdMs": TURN_PULSE_MS})
    started = action.call(id="elite-dangerous/ship-attitude-vector-hold", inputs={"operation": "START", "control": control})
    lease_id = started["leaseId"]
    install_failure_compensation(control, lease_id)
    task.sleep(milliseconds=TURN_PULSE_MS)
    stopped = action.call(id="elite-dangerous/ship-attitude-vector-hold", inputs={"operation": "STOP", "control": control, "leaseId": lease_id})
    install_failure_compensation()
    return stopped

def emit_update(phase, sample, observation=None, status=None, control=None, direction_confirmations=0, turn_pulses=0, separation_samples=0, final_status_confirmations=0, commanded_throttle=None, last_command=None, reason=None, limb=None, total_turn_pulses=None, edge_captured_at=None, clear_confirmations=None, margin_pulses=None):
    sphere = None if observation == None else observation["sphere"]
    direction = None if observation == None else observation["direction"]
    stream.emit(type="action.fixed-supercruise-sphere-separation.update", payload={
        "phase": phase,
        "sample": sample,
        "sphereState": None if sphere == None else sphere["state"],
        "sphereCenterX": None if sphere == None else sphere["centerX"],
        "sphereCenterY": None if sphere == None else sphere["centerY"],
        "sphereRadiusPixels": None if sphere == None else sphere["radiusPixels"],
        "sphereConfidencePermille": None if sphere == None else sphere["confidencePermille"],
        "captureTimestamp": limb["capturedAt"] if limb != None else (None if observation == None else observation["evidence"]["capturedAt"]),
        "directionState": None if direction == None else direction["state"],
        "control": control,
        "directionConfirmations": direction_confirmations,
        "turnPulses": turn_pulses,
        "fixedTurnElapsedMs": turn_pulses * TURN_PULSE_MS,
        "separationSamples": separation_samples,
        "finalStatusConfirmations": final_status_confirmations,
        "supercruise": None if status == None else status["supercruise"],
        "fsdCharging": None if status == None else status["fsdCharging"],
        "fsdHyperdriveCharging": None if status == None else status["fsdHyperdriveCharging"],
        "overHeating": None if status == None else status["overHeating"],
        "statusTimestamp": None if status == None else status["sourceTimestamp"],
        "commandedThrottle": commanded_throttle,
        "lastCommand": last_command,
        "reason": reason,
        "stellarLimb": limb,
        "stellarTurnPulses": total_turn_pulses,
        "stellarEdgeCapturedAt": edge_captured_at,
        "stellarClearConfirmations": clear_confirmations,
        "stellarMarginPulses": margin_pulses,
    })

def execute_fixed_turn(sample):
    control = None
    direction_confirmations = 0
    last_unready_reason = None
    for attempt in range(DIRECTION_OBSERVATIONS):
        sample += 1
        observation = observe_sphere()
        sphere = observation["sphere"]
        direction = observation["direction"]
        if sphere["state"] != "DETECTED" or direction["state"] != "READY" or direction["control"] == None:
            control = None
            direction_confirmations = 0
            last_unready_reason = direction["reason"]
            reason = "SPHERE_DIRECTION_NOT_READY:" + last_unready_reason
        else:
            previous_control = control
            control = direction["control"]
            last_unready_reason = None
            direction_confirmations = direction_confirmations + 1 if control == previous_control else 1
            reason = "COMPATIBLE_DIRECTION_" + str(direction_confirmations) + "_OF_" + str(DIRECTION_CONFIRMATIONS)
            if previous_control != None and control != previous_control:
                reason = "DIRECTION_CONTROL_DISAGREEMENT:" + previous_control + ":" + control
        emit_update("CONFIRMING_OUTWARD_DIRECTION", sample, observation=observation, control=control, direction_confirmations=direction_confirmations, commanded_throttle=0, reason=reason)
        if direction_confirmations == DIRECTION_CONFIRMATIONS:
            break
        if attempt + 1 < DIRECTION_OBSERVATIONS:
            task.sleep(milliseconds=POLL_MS)
    if direction_confirmations < DIRECTION_CONFIRMATIONS:
        if last_unready_reason != None:
            fail("FIXED_SPHERE_SEPARATION_DIRECTION_UNKNOWN:" + last_unready_reason)
        fail("FIXED_SPHERE_SEPARATION_DIRECTION_NOT_STABLE")

    require_safe_supercruise(observe_status(), "BEFORE_OUTWARD_TURN")
    turn_pulses = 0
    for _ in range(FIXED_TURN_PULSES):
        pulse(control)
        turn_pulses += 1
        sample += 1
        emit_update("EXECUTING_FIXED_OUTWARD_TURN", sample, control=control, direction_confirmations=direction_confirmations, turn_pulses=turn_pulses, commanded_throttle=0, last_command=control, reason="FIXED_OUTWARD_PULSE_" + str(turn_pulses) + "_OF_" + str(FIXED_TURN_PULSES))

    return sample, control

def stellar_yaw(limb):
    if limb["state"] != "VISIBLE":
        return None
    # Either horizontal direction is outward while the footprint straddles
    # the center. Bias left there to avoid a sign flip on pixel jitter.
    return "YAW_LEFT" if limb["centerColumn"] >= STELLAR_VIEW_WIDTH // 2 - STELLAR_OUTWARD_PROGRESS_COLUMNS else "YAW_RIGHT"

def outward_column(limb, control):
    return limb["centerColumn"] if control == "YAW_LEFT" else STELLAR_VIEW_WIDTH - 1 - limb["centerColumn"]

def at_stellar_edge(limb, control):
    touches_outward_edge = limb["rightEdge"] if control == "YAW_LEFT" else limb["leftEdge"]
    return touches_outward_edge and outward_column(limb, control) >= STELLAR_VIEW_WIDTH - STELLAR_EDGE_COLUMN

def weak_opposite_stellar_signal(limb, control, edge_coverage):
    return (
        limb["state"] == "VISIBLE" and
        not limb["leftEdge"] and not limb["rightEdge"] and
        outward_column(limb, control) < STELLAR_VIEW_WIDTH // 2 and
        limb["coveragePermille"] * 2 <= edge_coverage
    )

def acquire_stellar_direction(sample):
    control = None
    confirmations = 0
    last_capture = None
    for attempt in range(DIRECTION_OBSERVATIONS):
        limb = observe_stellar_limb()
        current_control = stellar_yaw(limb)
        if current_control == None or limb["capturedAt"] == last_capture:
            confirmations = 0
            control = None
        else:
            confirmations = confirmations + 1 if current_control == control else 1
            control = current_control
        last_capture = limb["capturedAt"]
        sample += 1
        emit_update("CONFIRMING_OUTWARD_DIRECTION", sample, limb=limb, control=control, direction_confirmations=confirmations, commanded_throttle=0, reason="STELLAR_DIRECTION_" + str(confirmations) + "_OF_" + str(DIRECTION_CONFIRMATIONS))
        if confirmations == DIRECTION_CONFIRMATIONS:
            return sample, control, limb
        if attempt + 1 < DIRECTION_OBSERVATIONS:
            task.sleep(milliseconds=POLL_MS)
    fail("STELLAR_ARRIVAL_DIRECTION_NOT_CONFIRMED")

def execute_stellar_turn(sample):
    sample, control, limb = acquire_stellar_direction(sample)
    initial_column = outward_column(limb, control)
    initial_coverage = limb["coveragePermille"]
    edge_captured_at = limb["capturedAt"] if at_stellar_edge(limb, control) else None
    edge_coverage = limb["coveragePermille"] if edge_captured_at != None else 0
    clear_confirmations = 0
    margin_pulses = 0

    for turn_index in range(STELLAR_TURN_LIMIT):
        status = observe_status()
        require_safe_supercruise(status, "STELLAR_TURN", turning_at_idle=True)
        pulse(control)
        total_pulses = turn_index + 1
        if clear_confirmations == STELLAR_CLEAR_SAMPLES:
            margin_pulses += 1

        for check in range(STELLAR_CLEAR_SAMPLES):
            previous_capture = limb["capturedAt"]
            limb = observe_stellar_limb()
            sample += 1
            fresh = limb["capturedAt"] != previous_capture
            if fresh and clear_confirmations == STELLAR_CLEAR_SAMPLES and weak_opposite_stellar_signal(limb, control, edge_coverage):
                emit_update("TRACKING_STELLAR_LIMB", sample, limb=limb, status=status, control=control, direction_confirmations=DIRECTION_CONFIRMATIONS, turn_pulses=min(total_pulses, FIXED_TURN_PULSES), commanded_throttle=0, reason="RECHECKING_WEAK_OPPOSITE_STELLAR_SIGNAL", total_turn_pulses=total_pulses, edge_captured_at=edge_captured_at, clear_confirmations=clear_confirmations, margin_pulses=margin_pulses)
                if check + 1 == STELLAR_CLEAR_SAMPLES:
                    fail("STELLAR_ARRIVAL_OPPOSITE_SIGNAL_UNRESOLVED")
                task.sleep(milliseconds=POLL_MS)
                continue
            if fresh and limb["state"] == "VISIBLE":
                moved_outward = outward_column(limb, control) >= initial_column + STELLAR_OUTWARD_PROGRESS_COLUMNS
                shrank_at_edge = limb["coveragePermille"] * 2 <= initial_coverage
                on_edge = at_stellar_edge(limb, control) and (edge_captured_at != None or moved_outward or shrank_at_edge)
                edge_captured_at = limb["capturedAt"] if on_edge else None
                edge_coverage = limb["coveragePermille"] if on_edge else 0
                clear_confirmations = 0
                margin_pulses = 0
                reason = "STELLAR_LIMB_REACHED_OUTWARD_EDGE" if on_edge else "STELLAR_LIMB_REMAINS_VISIBLE"
            elif fresh and edge_captured_at != None:
                clear_confirmations = min(clear_confirmations + 1, STELLAR_CLEAR_SAMPLES)
                reason = "STELLAR_LOW_SIGNAL_AFTER_TRACKED_EDGE"
            else:
                clear_confirmations = 0
                margin_pulses = 0
                reason = "STELLAR_FRAME_REPEATED" if not fresh else "STELLAR_LOW_SIGNAL_WITHOUT_TRACKED_EDGE"
            emit_update("TRACKING_STELLAR_LIMB", sample, limb=limb, status=status, control=control, direction_confirmations=DIRECTION_CONFIRMATIONS, turn_pulses=min(total_pulses, FIXED_TURN_PULSES), commanded_throttle=0, last_command=control, reason=reason, total_turn_pulses=total_pulses, edge_captured_at=edge_captured_at, clear_confirmations=clear_confirmations, margin_pulses=margin_pulses)
            if (fresh and limb["state"] == "VISIBLE") or clear_confirmations == STELLAR_CLEAR_SAMPLES:
                break
            if check + 1 < STELLAR_CLEAR_SAMPLES:
                task.sleep(milliseconds=POLL_MS)

        if not fresh:
            fail("STELLAR_ARRIVAL_CURRENT_FRAME_REQUIRED")
        if limb["state"] != "VISIBLE" and clear_confirmations < STELLAR_CLEAR_SAMPLES:
            fail("STELLAR_ARRIVAL_LIMB_LOST_BEFORE_EDGE_CONFIRMED")
        if total_pulses >= FIXED_TURN_PULSES and margin_pulses >= STELLAR_MARGIN_PULSES:
            return sample, control, {
                "edgeCapturedAt": edge_captured_at,
                "edgeCoveragePermille": edge_coverage,
                "clearCapturedAt": limb["capturedAt"],
                "turnPulses": total_pulses,
                "marginPulses": margin_pulses,
            }

    fail("STELLAR_ARRIVAL_OUTWARD_HEADING_NOT_CONFIRMED")

def verify_stellar_view(sample, status, control, stellar_exit, last_capture, phase, throttle):
    limb = observe_stellar_limb()
    fresh = limb["capturedAt"] != last_capture
    if fresh and weak_opposite_stellar_signal(limb, control, stellar_exit["edgeCoveragePermille"]):
        emit_update(phase, sample, limb=limb, status=status, control=control, direction_confirmations=DIRECTION_CONFIRMATIONS, turn_pulses=FIXED_TURN_PULSES, commanded_throttle=throttle, reason="RECHECKING_WEAK_OPPOSITE_STELLAR_SIGNAL", total_turn_pulses=stellar_exit["turnPulses"], edge_captured_at=stellar_exit["edgeCapturedAt"])
        first_capture = limb["capturedAt"]
        task.sleep(milliseconds=POLL_MS)
        limb = observe_stellar_limb()
        fresh = limb["capturedAt"] != last_capture and limb["capturedAt"] != first_capture
    reason = "STELLAR_FRAME_REPEATED" if not fresh else ("STELLAR_VIEW_LOW_SIGNAL_AFTER_EDGE" if limb["state"] == "LOW_SIGNAL" else "STELLAR_LIMB_REAPPEARED")
    emit_update(phase, sample, limb=limb, status=status, control=control, direction_confirmations=DIRECTION_CONFIRMATIONS, turn_pulses=FIXED_TURN_PULSES, commanded_throttle=throttle, reason=reason, total_turn_pulses=stellar_exit["turnPulses"], edge_captured_at=stellar_exit["edgeCapturedAt"])
    if not fresh:
        fail("STELLAR_ARRIVAL_CURRENT_FRAME_REQUIRED:" + phase)
    if limb["state"] != "LOW_SIGNAL":
        fail("STELLAR_ARRIVAL_LIMB_REAPPEARED:" + phase)
    return limb["capturedAt"]

def main(ctx):
    stellar_arrival = ctx.inputs.get("mode") == "STELLAR_ARRIVAL"
    install_failure_compensation()
    action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
    sample = 1
    status = observe_status()
    require_safe_supercruise(status, "INITIAL", turning_at_idle=stellar_arrival)
    emit_update("VERIFYING_SUPERCRUISE", sample, status=status, commanded_throttle=0, last_command="SET_THROTTLE_0", reason="IDLE_SUPERCRUISE_CONFIRMED" if stellar_arrival else "SAFE_IDLE_SUPERCRUISE_CONFIRMED")

    stellar_exit = None
    if stellar_arrival:
        sample, control, stellar_exit = execute_stellar_turn(sample)
        last_limb_capture = stellar_exit["clearCapturedAt"]
        for _ in range(STELLAR_COOLING_SAMPLES):
            sample += 1
            status = observe_status()
            require_safe_supercruise(status, "STELLAR_COOLING", turning_at_idle=True)
            last_limb_capture = verify_stellar_view(sample, status, control, stellar_exit, last_limb_capture, "VERIFYING_STELLAR_HEADING", 0)
            # A slow frame read cannot authorize a later command from old Status.
            status = observe_status()
            require_safe_supercruise(status, "STELLAR_COOLING", turning_at_idle=True)
            if not status["overHeating"]:
                break
            task.sleep(milliseconds=1000)
        require_safe_supercruise(status, "BEFORE_STELLAR_ACCELERATION")
    else:
        sample, control = execute_fixed_turn(sample)

    direction_confirmations = DIRECTION_CONFIRMATIONS
    turn_pulses = FIXED_TURN_PULSES
    action.call(id="elite-dangerous/set-throttle", inputs={"percent": 100})
    separation_started_ms = task.elapsed_milliseconds()
    separation_samples = 0
    for _ in range(SEPARATION_SAMPLES):
        separation_samples += 1
        wait_ms = POLL_MS
        if stellar_exit != None:
            deadline_ms = separation_started_ms + separation_samples * POLL_MS
            wait_ms = max(0, min(POLL_MS, deadline_ms - task.elapsed_milliseconds()))
        if wait_ms > 0:
            task.sleep(milliseconds=wait_ms)
        sample += 1
        status = observe_status()
        require_safe_supercruise(status, "SEPARATION_FLIGHT")
        if stellar_exit != None and (separation_samples == 1 or separation_samples % 10 == 0):
            last_limb_capture = verify_stellar_view(sample, status, control, stellar_exit, last_limb_capture, "VERIFYING_STELLAR_SEPARATION", 100)
        emit_update("SEPARATION_FLIGHT", sample, status=status, control=control, direction_confirmations=direction_confirmations, turn_pulses=turn_pulses, separation_samples=separation_samples, commanded_throttle=100, last_command="SET_THROTTLE_100", reason="FIXED_SEPARATION_" + str(separation_samples) + "_OF_" + str(SEPARATION_SAMPLES))

    action.call(id="elite-dangerous/set-throttle", inputs={"percent": 0})
    final_status_confirmations = 0
    for _ in range(FINAL_STATUS_CONFIRMATIONS):
        task.sleep(milliseconds=250)
        sample += 1
        status = observe_status()
        require_safe_supercruise(status, "FINAL_STATUS")
        final_status_confirmations += 1
        emit_update("VERIFYING_FINAL_STATUS", sample, status=status, control=control, direction_confirmations=direction_confirmations, turn_pulses=turn_pulses, separation_samples=separation_samples, final_status_confirmations=final_status_confirmations, commanded_throttle=0, last_command="SET_THROTTLE_0", reason="FINAL_SAFE_SUPERCRUISE_" + str(final_status_confirmations) + "_OF_" + str(FINAL_STATUS_CONFIRMATIONS))

    action.clear_on_failure()
    emit_update("COMPLETED", sample, status=status, control=control, direction_confirmations=direction_confirmations, turn_pulses=turn_pulses, separation_samples=separation_samples, final_status_confirmations=final_status_confirmations, commanded_throttle=0, last_command="SET_THROTTLE_0", reason="FIXED_TURN_AND_30_SECOND_MECHANICAL_SEPARATION_COMPLETED")
    stream.activity(message="Fixed Supercruise sphere-separation manoeuvre completed at 0% throttle", level="info")
    result = {
        "schemaVersion": 1,
        "task": "FIXED_SUPERCRUISE_SPHERE_SEPARATION",
        "completed": True,
        "control": control,
        "directionConfirmations": direction_confirmations,
        "turnPulses": turn_pulses,
        "fixedTurnDurationMs": FIXED_TURN_DURATION_MS,
        "separationDurationMs": SEPARATION_DURATION_MS,
        "separationSamples": separation_samples,
        "finalStatusConfirmations": final_status_confirmations,
        "finalSupercruiseConfirmed": True,
        "finalCommandedThrottle": 0,
        "sampleCount": sample,
    }
    if stellar_exit != None:
        result["stellarExit"] = stellar_exit
    return result
