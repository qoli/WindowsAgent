POLL_MS = 250
DOCKED_FLAG = 1
GALAXY_MAP_FOCUS = 6
DOCKED_MENU_ATTEMPTS = 6
DOCKED_MENU_MIN_DETECTION = 0.45
DOCKED_MENU_MIN_RECOGNITION = 0.60

def same_system_name(actual, expected):
    if actual == None or expected == None:
        return False
    return actual.upper() == expected.upper()

def emit_update(phase, sample, target_name=None, child_action=None, hyperspace_state=None, flight_status=None, cockpit_hud=None, commanded_throttle=None, last_command=None, reason=None):
    stream.emit(
        type="action.inter-system-transit-to-station.update",
        payload={
            "phase": phase,
            "sample": sample,
            "targetName": target_name,
            "childAction": child_action,
            "hyperspaceState": hyperspace_state,
            "flightStatus": flight_status,
            "cockpitHud": cockpit_hud,
            "commandedThrottle": commanded_throttle,
            "lastCommand": last_command,
            "reason": reason,
        },
    )

def latest_journal_position(event_types):
    tail = action.call(id="elite-dangerous/filesystem/journal-navigation-tail", inputs={})
    latest = None
    for event in tail["events"]:
        if event["event"] in event_types and event["timestamp"] != None and (latest == None or event["timestamp"] > latest["timestamp"]):
            latest = event
    return latest

def docked_menu_confirmed(raw):
    labels = []
    for region in raw["regions"]:
        if region["detectionConfidence"] >= DOCKED_MENU_MIN_DETECTION and region["recognitionConfidence"] >= DOCKED_MENU_MIN_RECOGNITION:
            text = region["text"].upper()
            labels.append("".join([text[index] for index in range(len(text)) if text[index] in "ABCDEFGHIJKLMNOPQRSTUVWXYZ"]))
    return all([label in labels for label in ["STARPORTSERVICES", "AUTOLAUNCH", "DISEMBARK"]])

def require_docked():
    status = action.call(id="elite-dangerous/filesystem/status", inputs={})
    data = status["data"]
    flags = data.get("Flags") if data != None else None
    if status["state"] != "AVAILABLE" or type(flags) != "int" or (flags // DOCKED_FLAG) % 2 != 1:
        fail("docked transit requires available Status.json with Docked set before route plotting")
    if status["freshness"] == "CURRENT":
        emit_update("CONFIRMING_DOCKED_ORIGIN", 0, child_action="elite-dangerous/filesystem/status", reason="CURRENT_DOCKED_FLAG")
        return data.get("GuiFocus")
    if status["freshness"] != "STALE":
        fail("docked transit could not establish Status.json freshness before route plotting")
    confirmed_frames = {}
    for attempt in range(DOCKED_MENU_ATTEMPTS):
        raw = action.call(id="elite-dangerous/docked-cockpit-menu-text-regions", inputs={})
        evidence = raw["evidence"]
        complete = docked_menu_confirmed(raw)
        if complete:
            confirmed_frames[evidence["artifactId"]] = True
        emit_update("CONFIRMING_DOCKED_ORIGIN", attempt + 1, child_action="elite-dangerous/docked-cockpit-menu-text-regions", reason=("STALE_DOCKED_FLAG_MENU_CONFIRMED" if complete else "STALE_DOCKED_FLAG_MENU_UNKNOWN") + ":" + evidence["capturedAt"] + ":" + str(len(confirmed_frames)))
        if len(confirmed_frames) == 2:
            return None
        if attempt + 1 < DOCKED_MENU_ATTEMPTS:
            task.sleep(milliseconds=POLL_MS)
    fail("docked transit could not confirm a current docked cockpit menu for the stale Docked flag")

def read_one_hop(destination_system):
    raw = action.call(id="elite-dangerous/filesystem/nav-route", inputs={})
    return action.call(id="elite-dangerous/nav-route-plan", inputs={"raw": raw, "expectedDestinationSystem": destination_system, "maxJumps": 1})

def same_hop_route(first, second):
    return first["origin"] == second["origin"] and first["hops"] == second["hops"]

def leave_with_plotted_route(destination_system, route, docked_gui_focus):
    plan = read_one_hop(destination_system)
    if plan["routeId"] != route["currentRouteId"]:
        fail("single-hop route snapshot changed before Auto Launch")
    if docked_gui_focus == GALAXY_MAP_FOCUS and route["result"] == "EXISTING":
        emit_update("RESTORING_DOCKED_VIEW", 0, target_name=destination_system, child_action="elite-dangerous/close-galaxy-map", reason="EXISTING_DOCKED_ROUTE")
        action.call(id="elite-dangerous/close-galaxy-map", inputs={})
        refreshed = read_one_hop(destination_system)
        if not same_hop_route(plan, refreshed):
            fail("single-hop route changed while closing the Galaxy Map")
        plan = refreshed
    latest = latest_journal_position(["Location", "Docked", "FSDJump"])
    origin = plan["origin"]
    if latest == None:
        fail("Journal tail contains no position to confirm the single-hop route origin before Auto Launch")
    if latest.get("StarSystem") != origin["name"] or latest.get("SystemAddress") != origin["systemAddress"]:
        fail("single-hop route origin does not match the latest Journal position before Auto Launch")
    emit_update("CONFIRMING_DOCKED_ORIGIN", 0, target_name=origin["name"], child_action="elite-dangerous/filesystem/journal-navigation-tail", reason="MATCHING_" + latest["event"] + ":" + latest["timestamp"])
    stream.activity(message="Leaving origin station with a verified route", level="info")
    emit_update("DEPARTURE", 0, child_action="elite-dangerous/leave-station", reason="DOCKED_ROUTE_VERIFIED:" + plan["routeId"])
    departure = action.call(id="elite-dangerous/leave-station", inputs={"stationConfirmed": True})
    action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)
    recovery = departure.get("queueRecovery")
    if recovery != None and recovery["systemAddress"] != origin["systemAddress"]:
        fail("Solo departure recovery did not match the frozen route origin")
    emit_update("DEPARTURE_COMPLETED", 0, child_action="elite-dangerous/leave-station", commanded_throttle=0, reason="NORMAL_SPACE_STOP_CONFIRMED")
    current = read_one_hop(destination_system)
    if not same_hop_route(plan, current):
        fail("single-hop route changed during departure")
    emit_update("ROUTE_REVALIDATED", 0, target_name=destination_system, child_action="elite-dangerous/nav-route-plan", commanded_throttle=0, reason="UNCHANGED_ONE_HOP:" + current["routeId"])
    return {"routeId": current["routeId"], "queueRecovered": recovery != None}

def require_arrived_supercruise_resume(target_name):
    latest = latest_journal_position(["FSDJump"])
    if latest == None or not same_system_name(latest["StarSystem"], target_name):
        fail("latest Journal FSDJump does not match destinationSystem for arrived Supercruise resume")
    confirmations = 0
    for _ in range(8):
        hud = action.call(id="elite-dangerous/supercruise-hud-state", inputs={})["supercruiseHud"]
        if hud["state"] == "ACTIVE":
            confirmations += 1
        else:
            confirmations = 0
        emit_update("CONFIRMING_DESTINATION_SYSTEM", 0, target_name=target_name, child_action="elite-dangerous/supercruise-hud-state", commanded_throttle=0, reason="RESUME_FSDJUMP:" + latest["timestamp"] + ":HUD=" + hud["state"])
        if confirmations >= 2:
            return {"event": latest, "supercruiseHudConfirmations": confirmations}
        task.sleep(milliseconds=POLL_MS)
    fail("arrived Supercruise resume did not confirm persistent Supercruise HUD")

def main(ctx):
    destination_system = ctx.inputs["destinationSystem"]
    destination_station = ctx.inputs["destinationStation"]
    docking_distance_source = ctx.inputs.get("dockingDistanceSource")
    map_open_method = ctx.inputs.get("mapOpenMethod")
    start_mode = ctx.inputs["startMode"]
    if not ctx.inputs["stationCompatibilityConfirmed"]:
        fail("stationCompatibilityConfirmed must be true before inter-system transit")
    if not ctx.inputs["autoThrottleConfirmed"]:
        fail("autoThrottleConfirmed must be true for Supercruise Assist")
    if start_mode == "NORMAL_SPACE" and not ctx.inputs["normalSpaceConfirmed"]:
        fail("normalSpaceConfirmed must be true for NORMAL_SPACE startMode")
    if start_mode == "SUPERCRUISE" and not ctx.inputs["supercruiseConfirmed"]:
        fail("supercruiseConfirmed must be true for SUPERCRUISE startMode")
    if start_mode == "ARRIVED_SUPERCRUISE" and not ctx.inputs["supercruiseConfirmed"]:
        fail("supercruiseConfirmed must be true for ARRIVED_SUPERCRUISE startMode")

    sample = 0
    docked_gui_focus = None
    if start_mode == "DOCKED":
        docked_gui_focus = require_docked()
    else:
        action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)

    if start_mode == "ARRIVED_SUPERCRUISE":
        resume = require_arrived_supercruise_resume(destination_system)
        destination_system_address = resume["event"].get("SystemAddress")
        route = {"routeId": "RESUME:" + resume["event"]["timestamp"]}
        jump = {
            "hyperspaceChargingConfirmed": True,
            "hyperspaceTransitConfirmed": True,
            "arrivalEvidence": "JOURNAL_FSDJUMP_RESUME",
            "cockpitReturnConfirmations": 0,
            "supercruiseHudConfirmations": resume["supercruiseHudConfirmations"],
            "initialAlignment": {},
            "recoveryAlignment": None,
        }
        emit_update("SYSTEM_LOCKED", sample, target_name=destination_system, child_action="elite-dangerous/filesystem/journal-navigation-tail", commanded_throttle=0, reason="RESUMED_MATCHING_FSDJUMP")
    else:
        plotted_throttle = None if start_mode == "DOCKED" else 0
        plot_inputs = {"targetSystem": destination_system, "maxJumps": 1}
        restore_inputs = {"targetSystem": destination_system}
        if map_open_method != None:
            plot_inputs["mapOpenMethod"] = map_open_method
            restore_inputs["mapOpenMethod"] = map_open_method
        stream.activity(message="Plotting exact one-hop route", level="info")
        emit_update("PLOTTING_ROUTE", sample, target_name=destination_system, child_action="elite-dangerous/plot-route-to-system", commanded_throttle=plotted_throttle)
        route = action.call(id="elite-dangerous/plot-route-to-system", inputs=plot_inputs)
        if not route["completed"] or route["jumpCount"] != 1:
            fail("plot-route-to-system did not establish one exact hop")
        emit_update("ROUTE_READY", sample, target_name=destination_system, child_action="elite-dangerous/plot-route-to-system", commanded_throttle=plotted_throttle, reason=route["result"] + ":" + route["routeId"])

        lock_route_id = route["routeId"]
        jump_start_mode = start_mode
        if start_mode == "DOCKED":
            departure = leave_with_plotted_route(destination_system, route, docked_gui_focus)
            lock_route_id = departure["routeId"]
            if departure["queueRecovered"] and map_open_method == None:
                restore_inputs["mapOpenMethod"] = "BOUND_CONTROL"
            jump_start_mode = "NORMAL_SPACE"

        route_target = action.call(id="elite-dangerous/restore-single-hop-route-target", inputs=restore_inputs)
        if not route_target["targetLockConfirmed"] or route_target["routeId"] != lock_route_id:
            fail("single-hop route target did not match the plotted route identity")
        destination_system_address = route_target["targetSystemAddress"]

        stream.activity(message="Starting one-System hyperspace jump", level="info")
        emit_update("LOCKING_SYSTEM", sample, target_name=destination_system, child_action="elite-dangerous/hyperspace-jump-to-system", commanded_throttle=0, reason="PLOTTED_ROUTE_CONFIRMED")
        action.clear_on_failure()
        jump = action.call(id="elite-dangerous/hyperspace-jump-to-system", inputs={
            "targetSystem": destination_system,
            "targetSystemAddress": route_target["targetSystemAddress"],
            "targetLockConfirmed": True,
            "startMode": jump_start_mode,
            "normalSpaceConfirmed": jump_start_mode == "NORMAL_SPACE",
            "supercruiseConfirmed": jump_start_mode == "SUPERCRUISE",
        })
        action.on_failure(id="elite-dangerous/set-throttle", inputs={"percent": 0}, critical=True, timeout_milliseconds=2000)
        if not jump["completed"] or jump["finalPhase"] != "ARRIVED_IN_SUPERCRUISE" or not jump["arrivalBrakeSent"]:
            fail("hyperspace-jump-to-system did not reach a stopped Supercruise arrival")
        sample = jump["sampleCount"]
        emit_update("SYSTEM_LOCKED", sample, target_name=destination_system, child_action="elite-dangerous/hyperspace-jump-to-system", commanded_throttle=0, reason="TARGET_LOCK_CONFIRMED_BY_CHILD")
        emit_update("FSD_CHARGING", sample, target_name=destination_system, child_action="elite-dangerous/hyperspace-jump-to-system", hyperspace_state="FSD_CHARGING", flight_status="FSD_CHARGING", cockpit_hud="PRESENT", commanded_throttle=0, reason="CHILD_CONFIRMED")
        emit_update("HYPERSPACE_TRANSIT", sample, target_name=destination_system, child_action="elite-dangerous/hyperspace-jump-to-system", hyperspace_state="COCKPIT_ABSENT", cockpit_hud="ABSENT", commanded_throttle=0, reason="CHILD_CONFIRMED")

    stream.activity(message="Destination system arrival confirmed", level="info")
    emit_update("DESTINATION_SYSTEM_CONFIRMED", sample, target_name=destination_system, child_action="elite-dangerous/hyperspace-jump-to-system", commanded_throttle=0, reason=jump["arrivalEvidence"])

    stream.activity(message="Creating fixed separation from the arrival star", level="info")
    emit_update("ARRIVAL_STAR_CLEARANCE", sample, target_name=destination_station, child_action="elite-dangerous/clear-hyperspace-occlusion", commanded_throttle=0, reason="MECHANICAL_SPHERE_DIRECTION_AND_SEPARATION_REQUIRED")
    arrival_clearance = action.call(id="elite-dangerous/clear-hyperspace-occlusion", inputs={"targetName": destination_station, "startMode": "SUPERCRUISE"})
    if (
        not arrival_clearance["completed"] or
        arrival_clearance["entryAlignmentEvidence"] != "EXISTING_SUPERCRUISE_FIXED_SPHERE_SEPARATION" or
        not arrival_clearance["fixedOutwardTurnCompleted"] or
        arrival_clearance["fixedTurnDurationMs"] != 6400 or
        arrival_clearance["supercruiseEscapeDurationMs"] != 30000 or
        not arrival_clearance["finalSupercruiseConfirmed"] or
        arrival_clearance["finalCommandedThrottle"] != 0
    ):
        fail("arrival-star clearance child did not confirm fixed turn, separation, Supercruise, and final 0% throttle")
    emit_update("ARRIVAL_STAR_CLEARANCE_COMPLETED", sample, target_name=destination_station, child_action="elite-dangerous/clear-hyperspace-occlusion", commanded_throttle=0, reason=arrival_clearance["entryAlignmentEvidence"] + ":" + str(arrival_clearance["fixedTurnDurationMs"]) + "+" + str(arrival_clearance["supercruiseEscapeDurationMs"]) + "MS")

    stream.activity(message="Locking destination station", level="info")
    emit_update("LOCKING_STATION", sample, target_name=destination_station, child_action="elite-dangerous/select-and-lock-destination", commanded_throttle=0)
    station_lock = action.call(id="elite-dangerous/select-and-lock-destination", inputs={"targetName": destination_station})
    if not station_lock["targetLocked"]:
        fail("destination station lock Action did not confirm targetLocked")
    emit_update("STATION_LOCKED", sample, target_name=destination_station, child_action="elite-dangerous/select-and-lock-destination", commanded_throttle=0, reason=station_lock["result"])

    stream.activity(message="Starting Supercruise Assist to station", level="info")
    emit_update("SUPERCRUISE_TO_STATION", sample, target_name=destination_station, child_action="elite-dangerous/supercruise-assist-to-destination", commanded_throttle=0)
    supercruise = action.call(id="elite-dangerous/supercruise-assist-to-destination", inputs={
        "targetName": destination_station,
        "targetLocked": True,
        "normalSpaceConfirmed": False,
        "supercruiseConfirmed": True,
        "assistRequestedConfirmed": False,
        "autoThrottleConfirmed": True,
        "destinationMode": "DROP",
    })
    if not supercruise["completed"]:
        fail("Supercruise Assist child did not complete")

    stream.activity(message="Starting station docking", level="info")
    docking_inputs = {"targetName": destination_station}
    if docking_distance_source != None:
        if type(destination_system_address) != "int" or destination_system_address <= 0:
            fail("Verified target-lock docking requires the resolved destination System address")
        docking_inputs["distanceSource"] = docking_distance_source
        docking_inputs["targetSystemAddress"] = destination_system_address
    emit_update("DOCKING", sample, target_name=destination_station, child_action="elite-dangerous/dock-at-station", commanded_throttle=0, reason=docking_distance_source)
    docking = action.call(id="elite-dangerous/dock-at-station", inputs=docking_inputs)
    if not docking["completed"] or docking["finalPhase"] != "VISUAL_CONFIRMATION_REQUIRED":
        fail("dock-at-station did not reach visual confirmation handoff")
    if docking_distance_source != None and docking.get("distanceSource") != docking_distance_source:
        fail("dock-at-station did not confirm the selected distance source")
    action.clear_on_failure()
    stream.activity(message="Inter-system transit visual confirmation required", level="warning")
    emit_update("VISUAL_CONFIRMATION_REQUIRED", sample, target_name=destination_station, child_action="elite-dangerous/dock-at-station", commanded_throttle=0, reason="DOCK_AT_STATION_COMPLETED")
    return {
        "schemaVersion": 2,
        "task": "INTER_SYSTEM_TRANSIT_TO_STATION",
        "completed": True,
        "finalPhase": "VISUAL_CONFIRMATION_REQUIRED",
        "destinationSystem": destination_system,
        "destinationStation": destination_station,
        "routeId": route["routeId"],
        "systemTargetLocked": True,
        "stationTargetLocked": True,
        "hyperspaceChargingConfirmed": jump["hyperspaceChargingConfirmed"],
        "hyperspaceTransitConfirmed": jump["hyperspaceTransitConfirmed"],
        "cockpitReturnConfirmations": jump["cockpitReturnConfirmations"],
        "supercruiseHudConfirmations": jump["supercruiseHudConfirmations"],
        "destinationSystemArrivalEvidence": jump["arrivalEvidence"],
        "arrivalStarClearanceCompleted": True,
        "arrivalStarClearanceEvidence": arrival_clearance["entryAlignmentEvidence"],
        "arrivalStarFixedTurnDurationMs": arrival_clearance["fixedTurnDurationMs"],
        "arrivalStarSeparationDurationMs": arrival_clearance["supercruiseEscapeDurationMs"],
        "initialAlignment": jump["initialAlignment"],
        "recoveryAlignment": jump["recoveryAlignment"],
        "supercruiseCompleted": True,
        "dockingCompleted": True,
        "visualConfirmed": False,
        "sampleCount": sample,
    }
