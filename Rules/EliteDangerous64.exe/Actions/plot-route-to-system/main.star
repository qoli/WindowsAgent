UI_SETTLE_MS = 1000
OCR_SETTLE_MS = 250
ROUTE_POLL_LIMIT = 20
SEARCH_CLEAR_LIMIT = 96
MIN_DETECTION_CONFIDENCE = 0.45
MIN_RECOGNITION_CONFIDENCE = 0.60
SUGGESTION_MIN_Y = 150.0
SUGGESTION_MAX_Y = 235.0
NAVIGATION_DIRECTIONS = {"LIST": "LEFT", "SET_FILTERS": "DOWN", "CLEAR_FILTERS": "DOWN", "SYSTEM_MAP": "UP"}

def emit_update(phase, target_system, command=None, observation=None, reason=None):
    stream.emit(
        type="action.plot-route-to-system.update",
        payload={
            "phase": phase,
            "targetSystem": target_system,
            "command": command,
            "observation": observation,
            "reason": reason,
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

def bounds(region):
    minimum_x = region["referencePoints"][0]["x"]
    maximum_x = minimum_x
    minimum_y = region["referencePoints"][0]["y"]
    maximum_y = minimum_y
    for point in region["referencePoints"]:
        if point["x"] < minimum_x:
            minimum_x = point["x"]
        if point["x"] > maximum_x:
            maximum_x = point["x"]
        if point["y"] < minimum_y:
            minimum_y = point["y"]
        if point["y"] > maximum_y:
            maximum_y = point["y"]
    return {
        "left": minimum_x,
        "right": maximum_x,
        "top": minimum_y,
        "bottom": maximum_y,
        "centerX": (minimum_x + maximum_x) / 2.0,
        "centerY": (minimum_y + maximum_y) / 2.0,
    }

def trusted(region):
    return region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE

def inspect_search(raw, target_system):
    expected = normalize_text(target_system)
    full_title = False
    fixed_title = False
    shortened_title = False
    region_line = False
    search_placeholder = False
    exact = []
    for region in raw["regions"]:
        if not trusted(region):
            continue
        normalized = normalize_text(region["text"])
        box = bounds(region)
        title_text = normalize_text(region["text"].upper().replace("Ý", "Y"))
        full_title = full_title or (title_text.startswith("GALAXY") and "MAP" in title_text and "REALISTIC" in title_text)
        # The title can absorb a star label where the mode word is drawn.
        # Require a second control in its own position when the mode is lost.
        left = box["left"]
        center_y = box["centerY"]
        in_title_position = left >= 780 and left <= 900 and center_y >= 30 and center_y <= 55
        fixed_title = fixed_title or (in_title_position and title_text.startswith("GALAXYMAP"))
        shortened_title = shortened_title or (in_title_position and title_text.startswith("GALAXMAP"))
        region_line = region_line or (normalized.startswith("REGION") and left >= 820 and left <= 900 and center_y >= 55 and center_y <= 85)
        search_placeholder = search_placeholder or (normalized == "SEARCHTHEGALAXY" and left >= 680 and left <= 735 and center_y >= 115 and center_y <= 145)
        if normalized == expected and box["centerY"] >= SUGGESTION_MIN_Y and box["centerY"] <= SUGGESTION_MAX_Y:
            exact.append({"text": region["text"], "bounds": box, "recognitionConfidence": region["recognitionConfidence"]})
    suggestion = exact[0] if len(exact) == 1 else None
    evidence = None
    if full_title:
        evidence = "TITLE_WITH_MODE"
    elif fixed_title and region_line:
        evidence = "TITLE_WITH_REGION_LINE"
    elif fixed_title and search_placeholder:
        evidence = "TITLE_WITH_SEARCH_PLACEHOLDER"
    elif shortened_title and region_line and search_placeholder:
        evidence = "SHORTENED_TITLE_WITH_BOTH_MAP_ANCHORS"
    return {
        "mapPresent": evidence != None,
        "mapPresenceEvidence": evidence,
        "searchPlaceholderVisible": search_placeholder,
        "exactSuggestionCount": len(exact),
        "suggestion": suggestion,
    }

def inspect_selected_system(raw, target_system):
    expected = normalize_text(target_system)
    exact = []
    for region in raw["regions"]:
        if trusted(region) and normalize_text(region["text"]) == expected:
            exact.append({"text": region["text"], "recognitionConfidence": region["recognitionConfidence"], "bounds": bounds(region)})
    return {"confirmed": len(exact) == 1, "exactMatchCount": len(exact), "match": exact[0] if len(exact) == 1 else None}

def observe_open_map(target_system):
    confirmations = 0
    for index in range(6):
        raw = action.call(id="elite-dangerous/galaxy-map-search-text-regions", inputs={})
        observation = inspect_search(raw, target_system)
        emit_update("OPENING_MAP", target_system, observation=observation, reason="GALAXY_MAP_TITLE")
        if observation["mapPresent"]:
            confirmations += 1
            if confirmations == 2:
                return {"count": index + 1, "observation": observation}
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("Galaxy Map presence did not reach two confirmed observations")

def observe_initial_map_state(target_system):
    previous = None
    last = None
    count = 0
    for _ in range(4):
        raw = action.call(id="elite-dangerous/galaxy-map-search-text-regions", inputs={})
        last = inspect_search(raw, target_system)
        count += 1
        state = "PRESENT" if last["mapPresent"] else "ABSENT"
        emit_update("OPENING_MAP", target_system, observation=last, reason="GALAXY_MAP_INITIAL_" + state)
        if state == previous:
            return {"present": last["mapPresent"], "observation": last, "count": count}
        previous = state
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("initial Galaxy Map presence did not reach two stable observations")

def wait_for_panel(previous_tab=None):
    for _ in range(4):
        panel = action.call(id="elite-dangerous/left-panel-tab-state", inputs={})
        tab = panel["activeTab"]["state"]
        if tab != "UNKNOWN" and tab != previous_tab:
            return tab
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("left panel did not confirm a current tab transition")

def wait_for_navigation_focus(previous_focus=None):
    for _ in range(4):
        focus = action.call(id="elite-dangerous/navigation-galaxy-map-focus", inputs={})
        state = focus["state"]
        if state != "UNKNOWN" and state != previous_focus:
            return focus
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("Navigation panel did not confirm a current focus transition")

def open_map_via_navigation(target_system):
    tab = wait_for_panel()
    if tab == "ABSENT":
        cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
        if cockpit["cockpitHud"]["state"] != "PRESENT":
            fail("Galaxy Map requires a confirmed forward cockpit or visible left panel")
        emit_update("OPENING_MAP", target_system, command="FOCUS_LEFT_PANEL", reason="CURRENT_FORWARD_COCKPIT")
        action.call(id="elite-dangerous/ui-control", inputs={"control": "FOCUS_LEFT_PANEL"})
        task.sleep(milliseconds=UI_SETTLE_MS)
        tab = wait_for_panel(previous_tab="ABSENT")
        action.on_failure(id="elite-dangerous/close-left-panel", inputs={}, timeout_milliseconds=10000)

    # The left panel contains four tabs, so its cycle has at most three steps.
    for _ in range(3):
        if tab == "NAVIGATION" or tab == "ABSENT":
            break
        emit_update("OPENING_MAP", target_system, command="NEXT_PANEL", observation={"activeTab": tab}, reason="NAVIGATION_TAB_REQUIRED")
        action.call(id="elite-dangerous/ui-control", inputs={"control": "NEXT_PANEL"})
        task.sleep(milliseconds=UI_SETTLE_MS)
        tab = wait_for_panel(previous_tab=tab)
    if tab != "NAVIGATION":
        fail("left panel did not reach the NAVIGATION tab")

    focus = wait_for_navigation_focus()
    # List, filter, clear, then Galaxy Map. A skipped row can land on System Map.
    for _ in range(4):
        state = focus["state"]
        if state == "GALAXY_MAP":
            break
        command = NAVIGATION_DIRECTIONS[state]
        emit_update("OPENING_MAP", target_system, command=command, observation=focus, reason="CURRENT_NAVIGATION_FOCUS")
        action.call(id="elite-dangerous/ui-control", inputs={"control": command})
        task.sleep(milliseconds=UI_SETTLE_MS)
        focus = wait_for_navigation_focus(previous_focus=state)
    if focus["state"] != "GALAXY_MAP":
        fail("Navigation focus did not reach the Galaxy Map control")
    emit_update("OPENING_MAP", target_system, command="SELECT", observation=focus, reason="GALAXY_MAP_CONTROL_FOCUSED")
    action.call(id="elite-dangerous/ui-control", inputs={"control": "SELECT"})
    task.sleep(milliseconds=UI_SETTLE_MS)

def open_map_via_bound_control(target_system):
    if wait_for_panel() != "ABSENT":
        action.call(id="elite-dangerous/close-left-panel", inputs={})
    cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
    if cockpit["cockpitHud"]["state"] != "PRESENT":
        fail("The bound Galaxy Map control requires a confirmed forward cockpit")
    emit_update("OPENING_MAP", target_system, command="OPEN_GALAXY_MAP", reason="BOUND_MAP_CONTROL_FROM_FORWARD_COCKPIT")
    action.call(id="elite-dangerous/ui-control", inputs={"control": "OPEN_GALAXY_MAP"})
    task.sleep(milliseconds=UI_SETTLE_MS)

def take_map_ownership(target_system, initial, map_open_method):
    count = 0
    observation = initial["observation"]
    opened_here = not initial["present"]
    if opened_here:
        if map_open_method == "BOUND_CONTROL":
            open_map_via_bound_control(target_system)
        else:
            open_map_via_navigation(target_system)
        opened = observe_open_map(target_system)
        count = opened["count"]
        observation = opened["observation"]
        action.clear_on_failure()
    action.on_failure(id="elite-dangerous/close-galaxy-map", inputs={}, timeout_milliseconds=15000)
    return {"openedHere": opened_here, "observationCount": count, "emptySearch": observation["searchPlaceholderVisible"]}

def observe_exact_suggestion(target_system):
    previous = None
    last = None
    count = 0
    for _ in range(6):
        raw = action.call(id="elite-dangerous/galaxy-map-search-text-regions", inputs={})
        last = inspect_search(raw, target_system)
        count += 1
        suggestion = last["suggestion"]
        # OCR geometry may sub-pixel jitter between otherwise identical
        # frames. Stability belongs to the unique complete name; the latest
        # box remains the click authority after that name is stable.
        key = None if suggestion == None else normalize_text(suggestion["text"])
        emit_update("CONFIRMING_SUGGESTION", target_system, observation=last, reason="EXACT_COMPLETE_NAME_REQUIRED")
        if suggestion != None and key == previous:
            return {"observation": last, "count": count}
        previous = key
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("complete exact System suggestion did not produce two stable observations")

def observe_selected_system(target_system):
    previous = False
    last = None
    count = 0
    for _ in range(6):
        raw = action.call(id="elite-dangerous/galaxy-map-system-info-text-regions", inputs={})
        last = inspect_selected_system(raw, target_system)
        count += 1
        emit_update("CONFIRMING_SYSTEM", target_system, observation=last, reason="SYSTEM_INFORMATION_EXACT_NAME")
        if last["confirmed"] and previous:
            return {"observation": last, "count": count}
        previous = last["confirmed"]
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("selected Galaxy Map System did not produce two exact-name observations")

def route_attempt(target_system, max_jumps):
    raw_attempt = action.try_call(id="elite-dangerous/filesystem/nav-route", inputs={})
    if not raw_attempt["ok"]:
        return {"ok": False, "reason": raw_attempt["error"]}
    plan_attempt = action.try_call(id="elite-dangerous/nav-route-plan", inputs={
        "raw": raw_attempt["output"],
        "expectedDestinationSystem": target_system,
        "maxJumps": max_jumps,
    })
    if not plan_attempt["ok"]:
        return {"ok": False, "reason": plan_attempt["error"]}
    return {"ok": True, "plan": plan_attempt["output"]}

def text_key(character):
    if character == " ":
        return "SPACE"
    if character == "-":
        return "HYPHEN"
    upper = character.upper()
    if upper in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789":
        return upper
    fail("targetSystem contains a character unsupported by exact Galaxy Map text entry")

def same_route_contents(first, second):
    return first["origin"] == second["origin"] and first["destination"] == second["destination"] and first["jumpCount"] == second["jumpCount"] and first["hops"] == second["hops"]

def completed(target_system, result, plan, exact_suggestion, selected_system, opened_map, observation_count, frozen_route_id=None):
    return {
        "schemaVersion": 1,
        "task": "PLOT_ROUTE_TO_SYSTEM",
        "completed": True,
        "result": result,
        "targetSystem": target_system,
        "exactSuggestionConfirmed": exact_suggestion,
        "selectedSystemConfirmed": selected_system,
        "routeId": plan["routeId"] if frozen_route_id == None else frozen_route_id,
        "currentRouteId": plan["routeId"],
        "jumpCount": plan["jumpCount"],
        "routeFreshness": plan["freshness"],
        "openedMap": opened_map,
        "restoredView": True,
        "observationCount": observation_count,
    }

def main(ctx):
    target_system = ctx.inputs["targetSystem"]
    max_jumps = ctx.inputs["maxJumps"]
    refresh_existing_context = ctx.inputs.get("refreshExistingContext", False)
    map_open_method = ctx.inputs.get("mapOpenMethod", "NAVIGATION")
    if len(normalize_text(target_system)) < 2:
        fail("targetSystem must contain at least two letters or digits")
    for index in range(len(target_system)):
        text_key(target_system[index])

    emit_update("CHECKING_ROUTE", target_system, reason="NAV_ROUTE_EXACT_DESTINATION")
    existing = route_attempt(target_system, max_jumps)
    if existing["ok"] and not refresh_existing_context:
        stream.activity(message="Exact Galaxy Map route already plotted: " + target_system, level="info")
        emit_update("COMPLETED", target_system, observation=existing["plan"], reason="EXISTING_EXACT_ROUTE")
        return completed(target_system, "EXISTING", existing["plan"], False, False, False, 1)

    if existing["ok"]:
        initial = observe_initial_map_state(target_system)
        map_ownership = take_map_ownership(target_system, initial, map_open_method)
        observation_count = initial["count"] + map_ownership["observationCount"]

        refreshed = route_attempt(target_system, max_jumps)
        observation_count += 1
        if not refreshed["ok"] or not same_route_contents(refreshed["plan"], existing["plan"]):
            fail("existing NavRoute contents changed while refreshing Galaxy Map context")
        emit_update("RESTORING_VIEW", target_system, command="CLOSE_GALAXY_MAP", observation=refreshed["plan"], reason="EXISTING_ROUTE_CONTEXT_REFRESHED")
        action.clear_on_failure()
        closed = action.call(id="elite-dangerous/close-galaxy-map", inputs={})
        observation_count += closed["observationCount"]
        stream.activity(message="Existing Galaxy Map route context refreshed: " + target_system, level="info")
        emit_update("COMPLETED", target_system, observation=refreshed["plan"], reason="REFRESHED_EXACT_ROUTE+FORWARD_VIEW_RESTORED")
        return completed(target_system, "REFRESHED", refreshed["plan"], False, False, map_ownership["openedHere"], observation_count, frozen_route_id=existing["plan"]["routeId"])

    initial = observe_initial_map_state(target_system)
    map_ownership = take_map_ownership(target_system, initial, map_open_method)
    observation_count = initial["count"] + map_ownership["observationCount"]

    empty_search = map_ownership["emptySearch"]
    emit_update("FOCUSING_SEARCH", target_system, command="POINTER_CLICK", observation={"x": 900, "y": 135, "emptySearchConfirmed": empty_search}, reason="FIXED_REFERENCE_SEARCH_FIELD")
    action.call(id="elite-dangerous/pointer-click", inputs={"x": 900, "y": 135, "holdMs": 40})
    task.sleep(milliseconds=OCR_SETTLE_MS)
    if not empty_search:
        for _ in range(SEARCH_CLEAR_LIMIT):
            action.call(id="elite-dangerous/text-entry-key", inputs={"key": "BACKSPACE"})
    for index in range(len(target_system)):
        key = text_key(target_system[index])
        emit_update("ENTERING_NAME", target_system, command=key, reason="COMPLETE_EXACT_NAME")
        action.call(id="elite-dangerous/text-entry-key", inputs={"key": key})

    suggestion = observe_exact_suggestion(target_system)
    observation_count += suggestion["count"]
    box = suggestion["observation"]["suggestion"]["bounds"]
    click_x = int(box["centerX"])
    click_y = int(box["centerY"])
    emit_update("SELECTING_SUGGESTION", target_system, command="POINTER_CLICK", observation={"x": click_x, "y": click_y, "suggestion": suggestion["observation"]["suggestion"]}, reason="EXACT_SUGGESTION")
    action.call(id="elite-dangerous/pointer-click", inputs={"x": click_x, "y": click_y, "holdMs": 40})
    task.sleep(milliseconds=UI_SETTLE_MS)

    selected = observe_selected_system(target_system)
    observation_count += selected["count"]
    emit_update("PLOTTING_ROUTE", target_system, command="HOLD_SELECT", observation=selected["observation"], reason="SELECTED_SYSTEM_EXACT_NAME_CONFIRMED")
    action.call(id="elite-dangerous/ui-select-hold", inputs={"holdMs": 1000})

    plan = None
    for _ in range(ROUTE_POLL_LIMIT):
        route = route_attempt(target_system, max_jumps)
        observation_count += 1
        emit_update("VERIFYING_ROUTE", target_system, observation=route["plan"] if route["ok"] else None, reason="EXACT_NAV_ROUTE" if route["ok"] else route["reason"])
        if route["ok"]:
            plan = route["plan"]
            break
        task.sleep(milliseconds=OCR_SETTLE_MS)
    if plan == None:
        fail("held PLOT ROUTE was not followed by an exact matching NavRoute")

    emit_update("RESTORING_VIEW", target_system, command="CLOSE_GALAXY_MAP", observation=plan, reason="ROUTE_VERIFIED")
    action.clear_on_failure()
    closed = action.call(id="elite-dangerous/close-galaxy-map", inputs={})
    observation_count += closed["observationCount"]
    stream.activity(message="Exact Galaxy Map route plotted: " + target_system, level="info")
    emit_update("COMPLETED", target_system, observation=plan, reason="PLOTTED_EXACT_ROUTE+FORWARD_VIEW_RESTORED")
    return completed(target_system, "PLOTTED", plan, True, True, map_ownership["openedHere"], observation_count)
