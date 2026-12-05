EXIT_X = 98
EXIT_Y = 1005
SETTLE_MS = 1000
OBSERVATION_MS = 250
OBSERVATIONS_PER_PHASE = 6

def has_map_title(raw):
    for region in raw["regions"]:
        if region["detectionConfidence"] < 0.45 or region["recognitionConfidence"] < 0.60:
            continue
        title = "".join([character for character in region["text"].upper().elems() if character in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"])
        if title.startswith("GALAXY") and "MAP" in title and "REALISTIC" in title:
            return True
    return False

def observe_view(accept_open_map, accept_navigation=False):
    previous_cockpit_at = None
    for index in range(OBSERVATIONS_PER_PHASE):
        map_text = action.call(id="elite-dangerous/galaxy-map-search-text-regions", inputs={})
        if has_map_title(map_text):
            if accept_open_map:
                return {"state": "MAP", "observationCount": index + 1}
            previous_cockpit_at = None
        else:
            panel = action.call(id="elite-dangerous/left-panel-tab-state", inputs={})
            tab = panel["activeTab"]["state"]
            if tab == "NAVIGATION" and accept_navigation:
                return {"state": "NAVIGATION", "observationCount": index + 1}
            if tab == "ABSENT":
                cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
                if cockpit["cockpitHud"]["state"] == "PRESENT":
                    captured_at = cockpit["profile"]["capturedAt"]
                    if previous_cockpit_at != None and captured_at != previous_cockpit_at:
                        return {"state": "COCKPIT", "observationCount": index + 1}
                    previous_cockpit_at = captured_at
            else:
                previous_cockpit_at = None
        task.sleep(milliseconds=OBSERVATION_MS)
    fail("Galaxy Map exit did not confirm the current map or two fresh cockpit frames")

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
        count += observe_view(False)["observationCount"]
    return {"schemaVersion": 1, "closed": True, "commandSent": clicked, "navigationReturned": navigation_returned, "observationCount": count}
