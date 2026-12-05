UI_SETTLE_MS = 750
OCR_SETTLE_MS = 250
CARGO_POLL_MS = 500
CARGO_SETTLEMENT_MS = 20000
CONTROL_SETTLE_MS = 500
QUANTITY_STEP_MS = 60
BUY_QUANTITY_PLUS_X = 974
BUY_QUANTITY_PLUS_Y = 395
BUY_QUANTITY_HOLD_MS = 2000
BUY_QUANTITY_UNITS_PER_HOLD = 100
LIST_SEARCH_BATCH_SIZE = 10
LIST_SEARCH_BATCH_LIMIT = 18
LIST_SEARCH_STEP_MS = 60
MIN_DETECTION_CONFIDENCE = 0.45
MIN_RECOGNITION_CONFIDENCE = 0.60
LIST_MIN_X = 360.0
LIST_MAX_X = 900.0
LIST_MIN_Y = 250.0
LIST_MAX_Y = 900.0

def emit_update(phase, operation, commodity_name, quantity, command=None, observation=None, reason=None):
    stream.emit(
        type="action.trade-visible-commodity.update",
        payload={
            "phase": phase,
            "operation": operation,
            "commodityName": commodity_name,
            "quantity": quantity,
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

def inspect_market(raw, operation, commodity_name, station_name):
    expected_commodity = normalize_text(commodity_name)
    expected_station = normalize_text(station_name)
    expected_mode = "BUYFROMMARKET" if operation == "BUY" else "SELLTOMARKET"
    market_title = False
    station_confirmed = False
    mode_confirmed = False
    exact = []
    trusted_text = []
    for region in raw["regions"]:
        if not trusted(region):
            continue
        normalized = normalize_text(region["text"])
        box = bounds(region)
        trusted_text.append(region["text"])
        if normalized == "COMMODITIESMARKET":
            market_title = True
        if normalized == expected_station:
            station_confirmed = True
        if normalized == expected_mode:
            mode_confirmed = True
        if normalized == expected_commodity and box["centerX"] >= LIST_MIN_X and box["centerX"] <= LIST_MAX_X and box["centerY"] >= LIST_MIN_Y and box["centerY"] <= LIST_MAX_Y:
            exact.append({
                "text": region["text"],
                "bounds": box,
                "detectionConfidence": region["detectionConfidence"],
                "recognitionConfidence": region["recognitionConfidence"],
            })
    return {
        "marketTitle": market_title,
        "stationConfirmed": station_confirmed,
        "modeConfirmed": mode_confirmed,
        "exactCommodityCount": len(exact),
        "commodity": exact[0] if len(exact) == 1 else None,
        "trustedText": trusted_text,
    }

def quantity_number(text):
    text = text.replace(" ", "").replace(",", "")
    if not text:
        return None
    for i in range(len(text)):
        if text[i] not in "0123456789":
            return None
    return int(text)

def quote_credits(text, suffix, allow_zero_glyph=False):
    compact = text.upper().replace(" ", "")
    if not compact.endswith(suffix):
        return None
    digits = compact[:-len(suffix)]
    if allow_zero_glyph and digits == "O":
        return 0
    return quantity_number(digits)

def inspect_dialog(raw, operation, commodity_name):
    expected_commodity = normalize_text(commodity_name)
    expected_title = "BUYCOMMODITY" if operation == "BUY" else "SELLCOMMODITY"
    commodity_confirmed = False
    title_confirmed = False
    buttons = []
    quote_label = "TOTALSPENDING" if operation == "BUY" else "TOTALINCOME"
    quote_found = False
    totals = []
    unit_prices = []
    for region in raw["regions"]:
        if not trusted(region):
            continue
        normalized = normalize_text(region["text"])
        box = bounds(region)
        if normalized == expected_commodity:
            commodity_confirmed = True
        if normalized == expected_title:
            title_confirmed = True
        y = box["centerY"]
        if normalized == quote_label:
            quote_found = True
        if y >= 450.0 and y <= 508.0:
            total = quote_credits(region["text"], "CR", allow_zero_glyph=operation == "BUY")
            if total != None:
                totals.append(total)
        if y >= 505.0 and y <= 548.0:
            unit_price = quote_credits(region["text"], "CRPERUNIT")
            if unit_price != None and unit_price > 0:
                unit_prices.append(unit_price)
        if normalized == operation and y >= 525.0:
            buttons.append({"x": int(box["centerX"]), "y": int(y)})
    quote = None
    if quote_found and len(totals) == 1 and len(unit_prices) == 1 and totals[0] % unit_prices[0] == 0:
        quote = {"totalCredits": totals[0], "unitCredits": unit_prices[0], "selected": totals[0] // unit_prices[0]}
    return {
        "commodityConfirmed": commodity_confirmed,
        "titleConfirmed": title_confirmed,
        "button": buttons[0] if len(buttons) == 1 else None,
        "quote": quote,
        "capturedAt": raw["evidence"]["capturedAt"],
    }

def quantity_parts(text, quote):
    parts = text.split("/")
    if len(parts) == 2:
        selected = quantity_number(parts[0])
        available = quantity_number(parts[1])
        if selected != None and available != None and selected <= available and (quote == None or selected == quote["selected"]):
            return {"selected": selected, "available": available, "source": "SLASH_SEPARATED"}
    elif len(parts) == 1 and quote != None:
        # Some captures drop the slash. The price arithmetic identifies the
        # complete selected prefix before separating the two digit strings.
        compact = text.replace(" ", "").replace(",", "")
        prefix = str(quote["selected"])
        if compact.startswith(prefix):
            suffix = compact[len(prefix):]
            available = quantity_number(suffix)
            if available != None and str(available) == suffix and quote["selected"] <= available:
                return {"selected": quote["selected"], "available": available, "source": "QUOTE_AND_QUANTITY_DIGITS"}
    return None

def inspect_quantity(raw, quote):
    candidates = []
    texts = []
    for region in raw["regions"]:
        if not trusted(region):
            continue
        texts.append(region["text"])
        candidate = quantity_parts(region["text"], quote)
        if candidate != None:
            candidates.append(candidate)
    return {"amount": candidates[0] if len(candidates) == 1 else None, "text": texts, "capturedAt": raw["evidence"]["capturedAt"]}

def observe_market_once(operation, commodity_name, station_name):
    header = action.call(id="elite-dangerous/commodity-market-header-text-regions", inputs={})
    upper = action.call(id="elite-dangerous/commodity-market-text-regions", inputs={})
    lower = action.call(id="elite-dangerous/commodity-market-list-text-regions", inputs={})
    observation = inspect_market({"regions": header["regions"] + upper["regions"] + lower["regions"]}, operation, commodity_name, station_name)
    observation["capturedAt"] = header["evidence"]["capturedAt"]
    return observation

def market_context_confirmed(observation):
    return observation["marketTitle"] and observation["stationConfirmed"] and observation["modeConfirmed"]

def observe_list(operation, commodity_name, quantity, station_name, phase, navigation_steps):
    previous_context = None
    previous_match = None
    confirmed_context = False
    for count in range(1, 7):
        current = observe_market_once(operation, commodity_name, station_name)
        if current["exactCommodityCount"] > 1:
            fail("Commodity Market showed ambiguous duplicate exact commodity rows")
        emit_update(phase, operation, commodity_name, quantity, observation={"navigationSteps": navigation_steps, "market": current}, reason="CURRENT_MARKET_CONTEXT_AND_EXACT_COMMODITY_ROW")
        if market_context_confirmed(current):
            frame = current["capturedAt"]
            if previous_context != None and frame != previous_context:
                confirmed_context = True
            previous_context = frame
            if current["commodity"] != None:
                if previous_match != None and frame != previous_match:
                    return {"observation": current, "count": count, "navigationSteps": navigation_steps}
                previous_match = frame
            elif confirmed_context and previous_match == None:
                return {"observation": current, "count": count, "navigationSteps": navigation_steps}
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("Commodity Market did not confirm a stable list context or exact commodity row")

def locate_commodity(operation, commodity_name, quantity, station_name):
    initial = observe_list(operation, commodity_name, quantity, station_name, "CONFIRMING_MARKET", 0)
    if initial["observation"]["commodity"] != None:
        return initial
    observation_count = initial["count"]

    mode_y = 252 if operation == "BUY" else 401
    emit_update("FOCUSING_LIST", operation, commodity_name, quantity, command="POINTER_FOCUS_MODE_TILE", observation={"x": 174, "y": mode_y}, reason="RESET_MARKET_FOCUS_BEFORE_BOUNDED_LIST_SEARCH")
    action.call(id="elite-dangerous/pointer-click", inputs={"x": 174, "y": mode_y, "holdMs": 40})
    task.sleep(milliseconds=UI_SETTLE_MS)
    emit_update("FOCUSING_LIST", operation, commodity_name, quantity, command="RIGHT", observation=None, reason="ENTER_FIRST_COMMODITY_ROW_FROM_MODE_TILE")
    action.call(id="elite-dangerous/ui-control", inputs={"control": "RIGHT"})
    task.sleep(milliseconds=CONTROL_SETTLE_MS)

    navigation_steps = 0
    for batch in range(LIST_SEARCH_BATCH_LIMIT + 1):
        current = observe_list(operation, commodity_name, quantity, station_name, "SEARCHING_LIST", navigation_steps)
        observation_count += current["count"]
        if current["observation"]["commodity"] != None:
            return {"observation": current["observation"], "count": observation_count, "navigationSteps": navigation_steps}
        if batch == LIST_SEARCH_BATCH_LIMIT:
            break
        for _ in range(LIST_SEARCH_BATCH_SIZE):
            action.call(id="elite-dangerous/ui-control", inputs={"control": "DOWN"})
            navigation_steps += 1
            task.sleep(milliseconds=LIST_SEARCH_STEP_MS)
        emit_update("SCROLLING_LIST", operation, commodity_name, quantity, command="DOWN_X_10", observation={"batch": batch + 1, "navigationSteps": navigation_steps}, reason="BOUNDED_KEYBOARD_LIST_NAVIGATION")
        task.sleep(milliseconds=CONTROL_SETTLE_MS)
    fail("exact commodity was not found within the bounded Commodity Market list search")

def observe_dialog_stable(operation, commodity_name, quantity, ready_to_submit=False):
    previous = None
    for count in range(1, 9):
        raw = action.call(id="elite-dangerous/commodity-market-trade-dialog-text-regions", inputs={})
        current = inspect_dialog(raw, operation, commodity_name)
        read = inspect_quantity(action.call(id="elite-dangerous/commodity-market-trade-quantity-text-regions", inputs={}), current["quote"])
        amount = read["amount"]
        current["quantity"] = amount
        current["quantityText"] = read["text"]
        current["quantityCapturedAt"] = read["capturedAt"]
        submit_candidate = amount != None and amount["selected"] == quantity and current["button"] != None
        known = current["commodityConfirmed"] and current["titleConfirmed"] and amount != None
        if ready_to_submit:
            known = known and submit_candidate
        emit_update("CONFIRMING_DIALOG", operation, commodity_name, quantity, observation=current, reason="EXACT_DIALOG_QUANTITY_AND_SUBMIT_CONTROL")
        if known:
            current_amount = (amount["selected"], amount["available"])
            if previous != None and current_amount == previous["amount"] and current["capturedAt"] != previous["dialogFrame"] and read["capturedAt"] != previous["quantityFrame"]:
                return {"observation": current, "count": count, "submitConfirmed": submit_candidate and previous["submitCandidate"]}
            previous = {"amount": current_amount, "dialogFrame": current["capturedAt"], "quantityFrame": read["capturedAt"], "submitCandidate": submit_candidate}
        elif amount != None:
            previous = None
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("trade dialog did not confirm the exact commodity, operation and quantity")

def commodity_count(cargo, commodity_name):
    if cargo["state"] != "AVAILABLE" or cargo["data"] == None:
        fail("Cargo.json must be AVAILABLE")
    expected = normalize_text(commodity_name)
    count = 0
    matches = 0
    for item in cargo["data"]["Inventory"]:
        localized = item["Name_Localised"] if "Name_Localised" in item else item["Name"]
        if normalize_text(localized) == expected:
            matches += 1
            count += item["Count"]
    if matches > 1:
        fail("Cargo.json contains duplicate exact commodity entries")
    return {
        "count": count,
        "timestamp": cargo["data"]["timestamp"],
        "fileModifiedAt": cargo["source"].get("fileModifiedAt"),
        "freshness": cargo["freshness"],
    }

def single_sell_cargo(cargo, commodity_name, quantity):
    if cargo["state"] != "AVAILABLE" or cargo["data"] == None:
        fail("Cargo.json must be AVAILABLE")
    expected = normalize_text(commodity_name)
    positive = []
    for item in cargo["data"]["Inventory"]:
        if item["Count"] <= 0:
            continue
        localized = item["Name_Localised"] if "Name_Localised" in item else item["Name"]
        positive.append({
            "name": localized,
            "normalizedName": normalize_text(localized),
            "count": item["Count"],
            "stolen": item["Stolen"] if "Stolen" in item else 0,
        })
    if len(positive) != 1:
        fail("SELL requires exactly one positive Cargo.json commodity")
    item = positive[0]
    if item["normalizedName"] != expected:
        fail("SELL Cargo.json commodity does not match the requested exact name")
    if item["count"] != quantity:
        fail("SELL requires selling the complete single-commodity Cargo.json count")
    if item["stolen"] != 0:
        fail("SELL does not accept stolen cargo")
    return {
        "count": item["count"],
        "timestamp": cargo["data"]["timestamp"],
        "fileModifiedAt": cargo["source"].get("fileModifiedAt"),
        "freshness": cargo["freshness"],
        "inventoryEntryCount": 1,
    }

def observe_market_absent(operation, commodity_name, quantity):
    previous = False
    count = 0
    for _ in range(6):
        raw = action.call(id="elite-dangerous/commodity-market-header-text-regions", inputs={})
        present = False
        for region in raw["regions"]:
            if trusted(region) and normalize_text(region["text"]) == "COMMODITIESMARKET":
                present = True
        count += 1
        emit_update("RESTORING_COCKPIT", operation, commodity_name, quantity, observation={"marketPresent": present}, reason="COMMODITY_MARKET_MUST_BE_ABSENT")
        if not present and previous:
            return count
        previous = not present
        task.sleep(milliseconds=OCR_SETTLE_MS)
    fail("Commodity Market remained visible after cleanup")

def main(ctx):
    operation = ctx.inputs["operation"]
    commodity_name = ctx.inputs["commodityName"]
    quantity = int(ctx.inputs["quantity"])
    station_name = ctx.inputs["stationName"]

    before_raw = action.call(id="elite-dangerous/filesystem/cargo", inputs={})
    if operation == "SELL":
        before = single_sell_cargo(before_raw, commodity_name, quantity)
    else:
        before = commodity_count(before_raw, commodity_name)
    emit_update("PREFLIGHT", operation, commodity_name, quantity, observation=before, reason="CURRENT_CARGO_BASELINE")

    observation_count = 1
    filter_profile = "SELL_SINGLE_CARGO" if operation == "SELL" else "BUY_ALL_GOODS"
    action.on_failure(id="elite-dangerous/exit-commodity-market", inputs={"dialogMayBeOpen": True})

    visible = locate_commodity(operation, commodity_name, quantity, station_name)
    observation_count += visible["count"]
    commodity = visible["observation"]["commodity"]
    click_x = int(commodity["bounds"]["centerX"])
    click_y = int(commodity["bounds"]["centerY"])
    emit_update("OPENING_DIALOG", operation, commodity_name, quantity, command="POINTER_CLICK", observation={"x": click_x, "y": click_y, "commodity": commodity}, reason="EXACT_VISIBLE_COMMODITY_ROW")
    action.call(id="elite-dangerous/pointer-click", inputs={"x": click_x, "y": click_y, "holdMs": 40})
    task.sleep(milliseconds=UI_SETTLE_MS)

    dialog = observe_dialog_stable(operation, commodity_name, quantity)
    observation_count += dialog["count"]
    amount = dialog["observation"]["quantity"]
    if amount["available"] < quantity:
        fail("trade dialog does not offer the requested quantity")
    delta = quantity - amount["selected"]
    quantity_holds = 0
    if operation == "BUY" and amount["available"] == quantity and delta >= BUY_QUANTITY_UNITS_PER_HOLD:
        # The game clamps held increases at the displayed maximum. Measure the
        # quantity again after this batch because input timing can vary.
        quantity_holds = (delta + BUY_QUANTITY_UNITS_PER_HOLD - 1) // BUY_QUANTITY_UNITS_PER_HOLD
        for index in range(quantity_holds):
            emit_update("SETTING_QUANTITY", operation, commodity_name, quantity, command="POINTER_HOLD_PLUS", observation={"hold": index + 1, "totalHolds": quantity_holds, "holdMs": BUY_QUANTITY_HOLD_MS}, reason="MAXIMUM_BUY_QUANTITY_CONFIRMED")
            action.call(id="elite-dangerous/pointer-click", inputs={"x": BUY_QUANTITY_PLUS_X, "y": BUY_QUANTITY_PLUS_Y, "holdMs": BUY_QUANTITY_HOLD_MS})
        task.sleep(milliseconds=CONTROL_SETTLE_MS)
        dialog = observe_dialog_stable(operation, commodity_name, quantity)
        observation_count += dialog["count"]
        amount = dialog["observation"]["quantity"]
        if amount["available"] < quantity:
            fail("trade dialog no longer offers the requested quantity")
        delta = quantity - amount["selected"]
    control = "RIGHT" if delta >= 0 else "LEFT"
    for index in range(abs(delta)):
        step = index + 1
        if step == 1 or step == abs(delta) or step % 25 == 0:
            emit_update("SETTING_QUANTITY", operation, commodity_name, quantity, command=control, observation={"step": step, "total": abs(delta)}, reason="SET_QUANTITY_FROM_OBSERVED_START")
        action.call(id="elite-dangerous/ui-control", inputs={"control": control})
        task.sleep(milliseconds=QUANTITY_STEP_MS)
    if delta != 0:
        task.sleep(milliseconds=CONTROL_SETTLE_MS)

    ready = dialog
    direct_submit = delta == 0 and dialog["submitConfirmed"]
    if not direct_submit:
        ready = observe_dialog_stable(operation, commodity_name, quantity, ready_to_submit=True)
        observation_count += ready["count"]
    button = ready["observation"]["button"]
    submit_reason = "SETTLED_DIALOG_ALREADY_CONFIRMED_QUANTITY_AND_BUTTON" if direct_submit else "EXACT_QUANTITY_AND_CURRENT_TRADE_BUTTON_CONFIRMED"
    emit_update("SUBMITTING", operation, commodity_name, quantity, command="POINTER_CLICK", observation=ready["observation"], reason=submit_reason)
    action.call(id="elite-dangerous/pointer-click", inputs={"x": button["x"], "y": button["y"], "holdMs": 40})

    expected_after = before["count"] + quantity if operation == "BUY" else before["count"] - quantity
    settlement_started_ms = task.elapsed_milliseconds()
    while True:
        remaining_ms = CARGO_SETTLEMENT_MS - (task.elapsed_milliseconds() - settlement_started_ms)
        if remaining_ms <= 0:
            fail("Trade submitted once. The exact new Cargo count remains unconfirmed after the settlement deadline.")
        task.sleep(milliseconds=min(CARGO_POLL_MS, remaining_ms))
        attempt = action.call(id="elite-dangerous/filesystem/cargo", inputs={})
        current = commodity_count(attempt, commodity_name)
        observation_count += 1
        emit_update("VERIFYING_CARGO", operation, commodity_name, quantity, observation={
            "before": before, "current": current, "expectedCount": expected_after,
            "elapsedMs": task.elapsed_milliseconds() - settlement_started_ms,
        }, reason="NEW_CARGO_SNAPSHOT_REQUIRED")
        if current["timestamp"] != before["timestamp"] and current["count"] == expected_after:
            after = current
            break

    emit_update("RESTORING_COCKPIT", operation, commodity_name, quantity, command="EXIT_COMMODITY_MARKET", observation=after, reason="LEAVE_MARKET_AND_STARPORT_SERVICES")
    action.call(id="elite-dangerous/exit-commodity-market", inputs={"dialogMayBeOpen": False})
    observation_count += observe_market_absent(operation, commodity_name, quantity)
    action.clear_on_failure()

    emit_update("COMPLETED", operation, commodity_name, quantity, observation={"before": before, "after": after}, reason="EXACT_CARGO_DELTA_AND_COMMODITY_MARKET_ABSENT")
    stream.activity(message=operation + " confirmed: " + str(quantity) + "t " + commodity_name, level="info")
    return {
        "schemaVersion": 1,
        "task": "TRADE_VISIBLE_COMMODITY",
        "completed": True,
        "operation": operation,
        "commodityName": commodity_name,
        "quantity": quantity,
        "stationName": station_name,
        "beforeCount": before["count"],
        "afterCount": after["count"],
        "beforeTimestamp": before["timestamp"],
        "afterTimestamp": after["timestamp"],
        "filterProfile": filter_profile,
        "selectionEvidence": "EXACT_CURRENT_FRAME_OCR",
        "singleCargoConfirmed": operation == "SELL",
        "marketModeConfirmed": True,
        "dialogConfirmed": True,
        "cleanupCommandCompleted": True,
        "commodityMarketAbsent": True,
        "quantityHoldCount": quantity_holds,
        "observationCount": observation_count,
    }
