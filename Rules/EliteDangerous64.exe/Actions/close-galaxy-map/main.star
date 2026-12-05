EXIT_X = 98
EXIT_Y = 1005
SETTLE_MS = 1000
OBSERVATION_MS = 250
OBSERVATIONS_PER_PHASE = 6
FORWARD_FOCUS = 0
LEFT_PANEL_FOCUS = 2
GALAXY_MAP_FOCUS = 6

def observe_view(accept_open_map, accept_navigation=False):
    previous_cockpit_at = None
    for count in range(1, OBSERVATIONS_PER_PHASE + 1):
        snapshot = action.call(id="elite-dangerous/filesystem/status", inputs={})
        data = snapshot["data"]
        focus = data.get("GuiFocus") if snapshot["state"] == "AVAILABLE" and snapshot["freshness"] == "CURRENT" and data != None else None
        timestamp = snapshot["source"]["sourceTimestamp"]
        if focus == GALAXY_MAP_FOCUS and accept_open_map:
            return {"state": "MAP", "observationCount": count, "guiFocus": focus, "statusTimestamp": timestamp}
        if focus in [FORWARD_FOCUS, LEFT_PANEL_FOCUS]:
            panel = action.call(id="elite-dangerous/left-panel-tab-state", inputs={})
            tab = panel["activeTab"]["state"]
            if focus == LEFT_PANEL_FOCUS and tab == "NAVIGATION" and accept_navigation:
                return {"state": "NAVIGATION", "observationCount": count, "guiFocus": focus, "statusTimestamp": timestamp}
            if focus == FORWARD_FOCUS and tab == "ABSENT":
                cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
                if cockpit["cockpitHud"]["state"] == "PRESENT":
                    captured_at = cockpit["profile"]["capturedAt"]
                    if previous_cockpit_at != None and captured_at != previous_cockpit_at:
                        return {"state": "COCKPIT", "observationCount": count, "guiFocus": focus, "statusTimestamp": timestamp}
                    previous_cockpit_at = captured_at
                    task.sleep(milliseconds=OBSERVATION_MS)
                    continue
        previous_cockpit_at = None
        task.sleep(milliseconds=OBSERVATION_MS)
    fail("Galaxy Map exit did not confirm current interface focus and two fresh cockpit frames")

def main(ctx):
    initial = observe_view(True, accept_navigation=True)
    clicked = initial["state"] == "MAP"
    count = initial["observationCount"]
    restored = initial
    if clicked:
        action.call(id="elite-dangerous/pointer-click", inputs={"x": EXIT_X, "y": EXIT_Y, "holdMs": 40})
        task.sleep(milliseconds=SETTLE_MS)
        restored = observe_view(False, accept_navigation=True)
        count += restored["observationCount"]
    navigation_returned = restored["state"] == "NAVIGATION"
    if navigation_returned:
        action.call(id="elite-dangerous/close-left-panel", inputs={})
        restored = observe_view(False)
        count += restored["observationCount"]
    return {
        "schemaVersion": 1, "closed": True, "commandSent": clicked,
        "navigationReturned": navigation_returned, "observationCount": count,
        "initialGuiFocus": initial["guiFocus"], "initialStatusTimestamp": initial["statusTimestamp"],
        "restoredStatusTimestamp": restored["statusTimestamp"],
    }
