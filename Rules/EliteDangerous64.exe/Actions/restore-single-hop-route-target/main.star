TARGET_STATUS_SAMPLES = 5
STATUS_SETTLE_MS = 1000

def emit_update(phase, target, route_id, attempt=0, sample=0, status_timestamp=None, status_freshness=None, reason=None):
    stream.emit(type="action.restore-single-hop-route-target.update", payload={
        "phase": phase,
        "targetSystem": target,
        "routeId": route_id,
        "attempt": attempt,
        "sample": sample,
        "statusTimestamp": status_timestamp,
        "statusFreshness": status_freshness,
        "reason": reason,
    })

def read_plan(target_system):
    raw = action.call(id="elite-dangerous/filesystem/nav-route", inputs={})
    return action.call(id="elite-dangerous/nav-route-plan", inputs={"raw": raw, "expectedDestinationSystem": target_system, "maxJumps": 1})

def read_status():
    status = action.call(id="elite-dangerous/filesystem/status", inputs={})
    if status["state"] != "AVAILABLE" or status["data"] == None:
        fail("route target restoration requires AVAILABLE Status.json")
    return status

def target_matches(status, target):
    destination = status["data"].get("Destination")
    if destination == None:
        return False
    if type(destination) != "dict" or destination.get("Name") != target["name"] or destination.get("System") != target["systemAddress"]:
        fail("Status.json Destination is not the exact single-hop route target")
    return True

def require_origin(plan):
    tail = action.call(id="elite-dangerous/filesystem/journal-navigation-tail", inputs={})
    latest = None
    for event in tail["events"]:
        if event["event"] in ["Location", "FSDJump"] and event["timestamp"] != None and (latest == None or event["timestamp"] > latest["timestamp"]):
            latest = event
    origin = plan["origin"]
    if latest == None or latest.get("StarSystem") != origin["name"] or latest.get("SystemAddress") != origin["systemAddress"]:
        fail("latest Journal Location or FSDJump does not match the single-hop route origin")
    return latest["timestamp"]

def completed(plan, target, status, attempts, reason, context_refreshed=False):
    current = read_plan(target["name"])
    if current["origin"] != plan["origin"] or current["destination"] != plan["destination"] or current["hops"] != plan["hops"] or current["jumpCount"] != plan["jumpCount"]:
        fail("single-hop route changed during target restoration")
    timestamp = status["source"]["sourceTimestamp"]
    freshness = status["freshness"]
    emit_update("COMPLETED", target["name"], plan["routeId"], attempt=attempts, status_timestamp=timestamp, status_freshness=freshness, reason=reason)
    return {
        "schemaVersion": 1,
        "task": "RESTORE_SINGLE_HOP_ROUTE_TARGET",
        "completed": True,
        "result": "EXISTING" if attempts == 0 else "RESTORED",
        "routeId": plan["routeId"],
        "currentRouteId": current["routeId"],
        "targetSystem": target["name"],
        "targetSystemAddress": target["systemAddress"],
        "targetLockConfirmed": True,
        "statusTimestamp": timestamp,
        "statusFreshness": freshness,
        "targetCommandCount": attempts,
        "contextRefreshed": context_refreshed,
    }

def main(ctx):
    target_system = ctx.inputs["targetSystem"]
    map_open_method = ctx.inputs.get("mapOpenMethod", "NAVIGATION")
    emit_update("CHECKING_ROUTE", target_system, None, reason="FREEZE_EXACT_SINGLE_HOP")
    plan = read_plan(target_system)
    target = plan["hops"][0]
    baseline = read_status()
    baseline_timestamp = baseline["source"]["sourceTimestamp"]
    matched = target_matches(baseline, target)
    if matched and baseline["freshness"] == "CURRENT":
        return completed(plan, target, baseline, 0, "CURRENT_EXACT_STATUS_DESTINATION_AND_UNCHANGED_ROUTE")

    emit_update("CHECKING_POSITION", target["name"], plan["routeId"], status_timestamp=baseline_timestamp, status_freshness=baseline["freshness"], reason="RECHECK_EXACT_ROUTE_ORIGIN")
    origin_timestamp = require_origin(plan)
    if matched and baseline_timestamp >= origin_timestamp:
        return completed(plan, target, baseline, 0, "EXACT_STATUS_EVENT_AFTER_MATCHING_JOURNAL_ORIGIN")
    for attempt in range(1, 3):
        if attempt == 2:
            emit_update("REFRESHING_CONTEXT", target["name"], plan["routeId"], attempt=attempt, reason="FIRST_TARGET_INPUT_PRODUCED_NO_DESTINATION")
            refreshed = action.call(id="elite-dangerous/plot-route-to-system", inputs={"targetSystem": target_system, "maxJumps": 1, "refreshExistingContext": True, "mapOpenMethod": map_open_method})
            if refreshed["result"] != "REFRESHED" or refreshed["routeId"] != plan["routeId"]:
                fail("Galaxy Map context refresh changed the single-hop route")
            status = read_status()
            if target_matches(status, target) and status["freshness"] == "CURRENT" and status["source"]["sourceTimestamp"] > baseline_timestamp:
                return completed(plan, target, status, 1, "NEW_EXACT_STATUS_DESTINATION_AFTER_MAP_REFRESH", context_refreshed=True)
        emit_update("SELECTING_TARGET", target["name"], plan["routeId"], attempt=attempt, reason="TARGET_NEXT_ROUTE_SYSTEM")
        action.call(id="elite-dangerous/ui-control", inputs={"control": "TARGET_NEXT_ROUTE_SYSTEM"})
        for sample in range(1, TARGET_STATUS_SAMPLES + 1):
            task.sleep(milliseconds=STATUS_SETTLE_MS)
            status = read_status()
            timestamp = status["source"]["sourceTimestamp"]
            matched = target_matches(status, target)
            if matched and status["freshness"] == "CURRENT" and timestamp > baseline_timestamp:
                return completed(plan, target, status, attempt, "NEW_EXACT_STATUS_DESTINATION_AND_UNCHANGED_ROUTE", context_refreshed=attempt == 2)
            emit_update("WAITING_TARGET", target["name"], plan["routeId"], attempt=attempt, sample=sample, status_timestamp=timestamp, status_freshness=status["freshness"], reason="AWAITING_NEW_EXACT_STATUS_DESTINATION")
    fail("single-hop route target was not independently confirmed after two declared activation attempts")
