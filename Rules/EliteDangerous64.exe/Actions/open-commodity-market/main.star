UI_SETTLE_MS = 250
SERVICE_TRANSITION_MS = 1000
MARKET_TRANSITION_MS = 1000
OCR_SETTLE_MS = 250
MIN_DETECTION_CONFIDENCE = 0.45
MIN_RECOGNITION_CONFIDENCE = 0.60
SERVICE_TILE_OBSERVATIONS = 10
FOCUSED_TILE_BRIGHT_RATIO = 0.55

def emit_update(phase, operation, station_name, command=None, observation=None, reason=None):
    stream.emit(
        type="action.open-commodity-market.update",
        payload={
            "phase": phase,
            "operation": operation,
            "stationName": station_name,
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

def trusted(region):
    return region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE

def trusted_text(raw):
    values = []
    for region in raw["regions"]:
        if trusted(region):
            values.append(normalize_text(region["text"]))
    return values

def inspect_docked_menu(raw):
    values = trusted_text(raw)
    return {
        "starportServices": "STARPORTSERVICES" in values,
        "autoLaunch": "AUTOLAUNCH" in values,
        "disembark": "DISEMBARK" in values,
    }

def inspect_market(raw, station_name):
    values = trusted_text(raw)
    expected_station = normalize_text(station_name)
    mode = None
    if "BUYFROMMARKET" in values:
        mode = "BUY"
    if "SELLTOMARKET" in values:
        if mode != None:
            mode = "AMBIGUOUS"
        else:
            mode = "SELL"
    return {
        "marketTitle": "COMMODITIESMARKET" in values,
        "stationConfirmed": expected_station in values,
        "mode": mode,
    }

def observe_docked_menu_stable(operation, station_name):
    previous = False
    count = 0
    last = None
    for _ in range(6):
        last = inspect_docked_menu(action.call(id="elite-dangerous/docked-cockpit-menu-text-regions", inputs={}))
        count += 1
        known = last["starportServices"] and last["autoLaunch"] and last["disembark"]
        emit_update("PREFLIGHT", operation, station_name, observation=last, reason="EXACT_DOCKED_MENU_LABELS_REQUIRED")
        if known and previous:
            return count
        previous = known
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("current screen did not show the complete docked cockpit menu")

def observe_market_stable(operation, station_name, phase, required_mode=None):
    previous = False
    count = 0
    last = None
    for _ in range(8):
        last = inspect_market(action.call(id="elite-dangerous/commodity-market-header-text-regions", inputs={}), station_name)
        count += 1
        known = last["marketTitle"] and last["stationConfirmed"] and last["mode"] != None and last["mode"] != "AMBIGUOUS"
        if required_mode != None:
            known = known and last["mode"] == required_mode
        emit_update(phase, operation, station_name, observation=last, reason="EXACT_MARKET_STATION_AND_MODE_REQUIRED")
        if known and previous:
            return {"count": count, "observation": last}
        previous = known
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("Commodity Market header did not confirm the exact Station and mode")

def send(control, operation, station_name):
    emit_update("NAVIGATING", operation, station_name, command=control, reason="DOCKED_MENU_CLAMPED_NAVIGATION")
    action.call(id="elite-dangerous/ui-control", inputs={"control": control})
    task.sleep(milliseconds=UI_SETTLE_MS)

def observe_services_tile(station_name):
    raw = action.call(id="elite-dangerous/starport-services-market-tile-text-regions", inputs={})
    expected_station = normalize_text(station_name)
    connected_to = False
    station_found = False
    tile_matches = []
    for region in raw["regions"]:
        if not trusted(region):
            continue
        label = normalize_text(region["text"])
        connected_to = connected_to or label == "CONNECTEDTO"
        station_found = station_found or label == expected_station
        if label == "COMMODITIESMARKET":
            tile_matches.append(region)
    observation = {"connectedTo": connected_to, "stationConfirmed": station_found, "marketTileCount": len(tile_matches), "capturedAt": raw["evidence"]["capturedAt"], "marketTile": None}
    if connected_to and station_found and len(tile_matches) == 1:
        tile = tile_matches[0]
        points = tile["referencePoints"]
        pixels = tile["leftContext"]["pixels"]
        bright = 0
        for rgb in pixels:
            red = (rgb // 65536) % 256
            green = (rgb // 256) % 256
            blue = rgb % 256
            if red >= 190 and green >= 90 and blue <= 90:
                bright += 1
        ratio = float(bright) / len(pixels) if pixels else 0.0
        observation["marketTile"] = {
            "x": int((points[0]["x"] + points[1]["x"] + points[2]["x"] + points[3]["x"]) / 4.0),
            "y": int((points[0]["y"] + points[1]["y"] + points[2]["y"] + points[3]["y"]) / 4.0),
            "brightRatio": ratio,
            "focused": ratio >= FOCUSED_TILE_BRIGHT_RATIO,
        }
    return observation

def open_observed_market_tile(operation, station_name):
    previous_capture = None
    observation_count = 0
    tile = None
    ready = False
    for _ in range(SERVICE_TILE_OBSERVATIONS):
        observation = observe_services_tile(station_name)
        observation_count += 1
        emit_update("WAITING_FOR_SERVICES", operation, station_name, observation=observation, reason="EXACT_CONNECTED_STATION_AND_MARKET_TILE_REQUIRED")
        tile = observation["marketTile"]
        if tile != None:
            if previous_capture != None and observation["capturedAt"] != previous_capture:
                ready = True
                break
            previous_capture = observation["capturedAt"]
        else:
            previous_capture = None
        task.sleep(milliseconds=OCR_SETTLE_MS)
    if not ready:
        fail("Starport Services did not show the exact connected Station and market tile")

    emit_update("OPENING_MARKET", operation, station_name, command="POINTER_CLICK", observation=tile, reason="CURRENT_FRAME_COMMODITIES_MARKET_TILE")
    action.call(id="elite-dangerous/pointer-click", inputs={"x": tile["x"], "y": tile["y"], "holdMs": 40})
    task.sleep(milliseconds=MARKET_TRANSITION_MS)

    previous_focus_capture = None
    for _ in range(SERVICE_TILE_OBSERVATIONS):
        current_market = inspect_market(action.call(id="elite-dangerous/commodity-market-header-text-regions", inputs={}), station_name)
        observation_count += 1
        if current_market["marketTitle"] and current_market["stationConfirmed"] and current_market["mode"] in ["BUY", "SELL"]:
            emit_update("OPENING_MARKET", operation, station_name, observation=current_market, reason="MARKET_OPEN_AFTER_POINTER_CLICK")
            return observation_count

        observation = observe_services_tile(station_name)
        observation_count += 1
        emit_update("CONFIRMING_TILE_FOCUS", operation, station_name, observation=observation, reason="CURRENT_MARKET_TILE_FOCUS_REQUIRED_BEFORE_SELECT")
        focused_tile = observation["marketTile"]
        if focused_tile != None and focused_tile["focused"]:
            if previous_focus_capture != None and observation["capturedAt"] != previous_focus_capture:
                emit_update("OPENING_MARKET", operation, station_name, command="SELECT", observation=focused_tile, reason="MARKET_TILE_FOCUS_CONFIRMED")
                action.call(id="elite-dangerous/ui-control", inputs={"control": "SELECT"})
                task.sleep(milliseconds=MARKET_TRANSITION_MS)
                return observation_count
            previous_focus_capture = observation["capturedAt"]
        else:
            previous_focus_capture = None
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("Commodity Market header did not confirm the exact Station and mode after opening, and Services did not confirm tile focus")

def main(ctx):
    operation = ctx.inputs["operation"]
    station_name = ctx.inputs["stationName"]
    observation_count = observe_docked_menu_stable(operation, station_name)

    # From this point onward the Action may have entered Starport Services or
    # the market even when a later OCR postcondition fails. The shared cleanup
    # safely restores the cockpit from either surface.
    action.on_failure(id="elite-dangerous/exit-commodity-market", inputs={"dialogMayBeOpen": True})

    for _ in range(4):
        send("DOWN", operation, station_name)
    for _ in range(2):
        send("UP", operation, station_name)
    send("SELECT", operation, station_name)
    task.sleep(milliseconds=SERVICE_TRANSITION_MS)

    observation_count += open_observed_market_tile(operation, station_name)
    initial = observe_market_stable(operation, station_name, "CONFIRMING_MARKET")
    observation_count += initial["count"]
    initial_mode = initial["observation"]["mode"]

    profile = "BUY_ALL_GOODS" if operation == "BUY" else "SELL_SINGLE_CARGO"
    emit_update("NORMALIZING_VIEW", operation, station_name, observation={"profile": profile, "initialMode": initial_mode}, reason="OBSERVED_COMMODITY_MARKET_VIEW_REQUIRED")
    view = action.call(id="elite-dangerous/set-commodity-market-view", inputs={"profile": profile, "stationName": station_name})
    if not view["completed"] or not view["filtersConfirmed"] or not view["modeConfirmed"] or view["profile"] != profile:
        fail("Commodity Market view child returned an invalid view confirmation")

    confirmed = observe_market_stable(operation, station_name, "CONFIRMING_MODE", required_mode=operation)
    observation_count += confirmed["count"]

    action.clear_on_failure()
    emit_update("COMPLETED", operation, station_name, observation={"initialMode": initial_mode, "finalMode": operation, "profile": profile, "clickCount": view["clickCount"]}, reason="MARKET_VIEW_AND_MODE_CONFIRMED")
    stream.activity(message="Commodity Market prepared in " + operation + " mode", level="info")
    return {
        "schemaVersion": 1,
        "task": "OPEN_COMMODITY_MARKET",
        "completed": True,
        "operation": operation,
        "stationName": station_name,
        "dockedMenuConfirmed": True,
        "marketTitleConfirmed": True,
        "stationConfirmed": True,
        "modeConfirmed": True,
        "initialMode": initial_mode,
        "marketViewProfile": profile,
        "filtersConfirmed": True,
        "viewClickCount": view["clickCount"],
        "observationCount": observation_count,
    }
