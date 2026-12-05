MENU_WAIT_MS = 45000
MENU_SETTLE_MS = 250
MIN_DETECTION_CONFIDENCE = 0.45
MIN_RECOGNITION_CONFIDENCE = 0.60

def normalize(text):
    result = ""
    upper = text.upper()
    for index in range(len(upper)):
        character = upper[index]
        if character in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789":
            result += character
    return result

def exact_regions(raw, expected):
    matches = []
    for region in raw["regions"]:
        if region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE and normalize(region["text"]) == expected:
            matches.append(region)
    return matches

def has_one(raw, expected):
    return len(exact_regions(raw, expected)) == 1

def exit_card_background(region):
    pixels = region.get("leftContext", {}).get("pixels", [])
    if len(pixels) == 0:
        return "UNKNOWN"
    warm = 0
    neutral = 0
    for pixel in pixels:
        red = pixel // 65536
        green = (pixel // 256) % 256
        blue = pixel % 256
        if red >= 45 and red - green >= 14 and green - blue >= 7:
            warm += 1
        if max(red, green, blue) - min(red, green, blue) <= 14:
            neutral += 1
    if warm * 3 >= len(pixels) * 2:
        return "WARM"
    if neutral * 3 >= len(pixels) * 2:
        return "NEUTRAL"
    return "UNKNOWN"

def exit_menu_readiness(raw):
    main = exact_regions(raw, "EXITTOMAINMENU")
    desktop = exact_regions(raw, "QUITTODESKTOP")
    if len(main) != 1 or len(desktop) != 1:
        return "UNCONFIRMED"
    main_background = exit_card_background(main[0])
    desktop_background = exit_card_background(desktop[0])
    if main_background == "WARM" or desktop_background == "WARM":
        return "READY"
    if main_background == "NEUTRAL" and desktop_background == "NEUTRAL":
        return "COOLDOWN"
    return "UNCONFIRMED"

def has_menu_fragment(left, cards):
    for text in ["RESUME", "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"]:
        if len(exact_regions(left, text)) > 0:
            return True
    return len(exact_regions(cards, "EXITTOMAINMENU")) > 0 or len(exact_regions(cards, "QUITTODESKTOP")) > 0

def left_menu_state(raw):
    has_options = has_one(raw, "OPTIONS")
    shared_labels = has_options and has_one(raw, "SOCIAL") and has_one(raw, "EXIT")
    resume = has_one(raw, "RESUME")
    start = has_one(raw, "CONTINUE")
    if resume and not start and shared_labels:
        return "PAUSE_MENU"
    if start and not resume and (shared_labels or (has_options and has_one(raw, "GAMEEXTRAS"))):
        return "MAIN_MENU"
    return "UNKNOWN"

def emit_update(phase, state, captured_at, commands, confirmations, label=None, x=None, y=None, reason=None):
    stream.emit(type="action.return-to-main-menu.update", payload={
        "phase": phase,
        "menuState": state,
        "capturedAt": captured_at,
        "commandCount": commands,
        "mainMenuConfirmations": confirmations,
        "clickedLabel": label,
        "clickX": x,
        "clickY": y,
        "reason": reason,
    })

def label_center(raw, expected):
    matches = exact_regions(raw, expected)
    if len(matches) != 1:
        fail("return-to-main-menu requires one exact current-frame " + expected + " control")
    points = matches[0]["referencePoints"]
    return (
        int((points[0]["x"] + points[1]["x"] + points[2]["x"] + points[3]["x"]) / 4.0),
        int((points[0]["y"] + points[1]["y"] + points[2]["y"] + points[3]["y"]) / 4.0),
    )

def click_label(raw, expected, phase, state, commands):
    x, y = label_center(raw, expected)
    action.call(id="elite-dangerous/pointer-click", inputs={"x": x, "y": y, "holdMs": 40})
    emit_update(phase, state, raw["evidence"]["capturedAt"], commands + 1, 0, label=expected, x=x, y=y, reason="EXACT_CURRENT_FRAME_TEXT_BOX")

def main(ctx):
    started = task.elapsed_milliseconds()
    commands = 0
    panel_closed = False
    pause_sent = False
    exit_selected = False
    main_attempts = 0
    cooldown_after_click = False
    confirmations = 0
    previous_main_capture = None
    first_main_capture = None
    previous_pause_exit_capture = None
    while task.elapsed_milliseconds() - started < MENU_WAIT_MS:
        left = action.call(id="elite-dangerous/game-menu-left-text-regions", inputs={})
        captured_at = left["evidence"]["capturedAt"]
        state = left_menu_state(left)
        emit_update("OBSERVING", state, captured_at, commands, confirmations, reason="EXACT_MENU_LABELS_REQUIRED")
        if state == "MAIN_MENU":
            if captured_at != previous_main_capture:
                confirmations += 1
                if first_main_capture == None:
                    first_main_capture = captured_at
                previous_main_capture = captured_at
            if confirmations >= 2:
                emit_update("COMPLETED", state, captured_at, commands, confirmations, reason="TWO_DISTINCT_CURRENT_MAIN_MENU_CAPTURES")
                return {
                    "schemaVersion": 1,
                    "task": "RETURN_TO_MAIN_MENU",
                    "completed": True,
                    "finalState": "MAIN_MENU",
                    "commandCount": commands,
                    "mainMenuConfirmations": confirmations,
                    "firstCapturedAt": first_main_capture,
                    "lastCapturedAt": captured_at,
                }
            task.sleep(milliseconds=MENU_SETTLE_MS)
            continue
        confirmations = 0
        previous_main_capture = None
        first_main_capture = None
        if state == "PAUSE_MENU" and not exit_selected and main_attempts == 0:
            x, y = label_center(left, "EXIT")
            if x >= 165 and x <= 250 and y >= 620 and y <= 660:
                if previous_pause_exit_capture != None and captured_at != previous_pause_exit_capture:
                    click_label(left, "EXIT", "SELECTING_EXIT", state, commands)
                    commands += 1
                    exit_selected = True
                else:
                    previous_pause_exit_capture = captured_at
            else:
                previous_pause_exit_capture = None
                emit_update("WAITING_FOR_PAUSE_EXIT", state, captured_at, commands, 0, x=x, y=y, reason="EXIT_LABEL_OUTSIDE_SETTLED_LEFT_MENU")
            task.sleep(milliseconds=MENU_SETTLE_MS)
            continue
        previous_pause_exit_capture = None
        cards = action.call(id="elite-dangerous/game-menu-exit-text-regions", inputs={})
        readiness = exit_menu_readiness(cards)
        if readiness == "COOLDOWN":
            if main_attempts == 1:
                cooldown_after_click = True
            emit_update("WAITING_FOR_EXIT_COOLDOWN", "EXIT_MENU", cards["evidence"]["capturedAt"], commands, 0, reason="GREY_EXIT_CARDS_DISABLED")
            task.sleep(milliseconds=MENU_SETTLE_MS)
            continue
        may_click = main_attempts == 0 or (main_attempts == 1 and cooldown_after_click)
        if readiness == "READY" and may_click:
            click_label(cards, "EXITTOMAINMENU", "SELECTING_MAIN_MENU", "EXIT_MENU", commands)
            commands += 1
            main_attempts += 1
            task.sleep(milliseconds=MENU_SETTLE_MS)
            continue
        if not pause_sent and not exit_selected and main_attempts == 0 and not has_menu_fragment(left, cards):
            panel = action.call(id="elite-dangerous/left-panel-tab-state", inputs={})
            tab = panel["activeTab"]["state"]
            if tab in ["SYSTEM", "NAVIGATION", "TRANSACTIONS", "CONTACTS"]:
                if not panel_closed:
                    closed = action.call(id="elite-dangerous/close-left-panel", inputs={})
                    panel_closed = True
                    if closed["commandSent"]:
                        commands += 1
                    emit_update("CLOSING_LEFT_PANEL", "LEFT_PANEL", panel["profile"]["capturedThrough"], commands, 0, reason="CONFIRMED_" + tab + "_PANEL")
                    continue
            else:
                cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
                if cockpit["cockpitHud"]["state"] == "PRESENT":
                    action.call(id="elite-dangerous/ui-control", inputs={"control": "PAUSE"})
                    commands += 1
                    pause_sent = True
                    emit_update("OPENING_MENU", state, cockpit["profile"]["capturedAt"], commands, 0, reason="CURRENT_COCKPIT_AND_NO_MENU_LABELS")
                    task.sleep(milliseconds=MENU_SETTLE_MS)
                    continue
        emit_update("WAITING_FOR_MAIN_MENU", state, captured_at, commands, confirmations, reason="NO_UNCONFIRMED_CONTROL_INPUT")
        task.sleep(milliseconds=MENU_SETTLE_MS)
    fail("main menu was not visually confirmed within the 45-second return window")
