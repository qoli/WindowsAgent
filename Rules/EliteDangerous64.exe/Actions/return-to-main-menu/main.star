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

def click_label(raw, expected, phase, state, commands):
    matches = exact_regions(raw, expected)
    if len(matches) != 1:
        fail("return-to-main-menu requires one exact current-frame " + expected + " control")
    points = matches[0]["referencePoints"]
    x = int((points[0]["x"] + points[1]["x"] + points[2]["x"] + points[3]["x"]) / 4.0)
    y = int((points[0]["y"] + points[1]["y"] + points[2]["y"] + points[3]["y"]) / 4.0)
    action.call(id="elite-dangerous/pointer-click", inputs={"x": x, "y": y, "holdMs": 40})
    emit_update(phase, state, raw["evidence"]["capturedAt"], commands + 1, 0, label=expected, x=x, y=y, reason="EXACT_CURRENT_FRAME_TEXT_BOX")

def main(ctx):
    started = task.elapsed_milliseconds()
    commands = 0
    pause_sent = False
    exit_selected = False
    main_selected = False
    confirmations = 0
    previous_main_capture = None
    first_main_capture = None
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
        if state == "PAUSE_MENU" and not exit_selected and not main_selected:
            click_label(left, "EXIT", "SELECTING_EXIT", state, commands)
            commands += 1
            exit_selected = True
            task.sleep(milliseconds=MENU_SETTLE_MS)
            continue
        cards = action.call(id="elite-dangerous/game-menu-exit-text-regions", inputs={})
        if has_one(cards, "EXITTOMAINMENU") and has_one(cards, "QUITTODESKTOP"):
            if not main_selected:
                click_label(cards, "EXITTOMAINMENU", "SELECTING_MAIN_MENU", "EXIT_MENU", commands)
                commands += 1
                main_selected = True
                task.sleep(milliseconds=MENU_SETTLE_MS)
                continue
        elif not pause_sent and not exit_selected and not main_selected and not has_menu_fragment(left, cards):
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
