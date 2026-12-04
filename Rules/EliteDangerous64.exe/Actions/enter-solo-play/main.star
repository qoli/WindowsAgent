ENTRY_WAIT_MS = 120000
SETTLE_MS = 500
MIN_DETECTION_CONFIDENCE = 0.45
MIN_RECOGNITION_CONFIDENCE = 0.60

def normalize(text):
    result = ""
    upper = text.upper()
    for index in range(len(upper)):
        if upper[index] in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789":
            result += upper[index]
    return result

def exact_regions(raw, expected):
    matches = []
    for region in raw["regions"]:
        if region["detectionConfidence"] >= MIN_DETECTION_CONFIDENCE and region["recognitionConfidence"] >= MIN_RECOGNITION_CONFIDENCE and normalize(region["text"]) == expected:
            matches.append(region)
    return matches

def unique_labels(raw, labels):
    for label in labels:
        if len(exact_regions(raw, label)) != 1:
            return False
    return True

def emit_update(phase, state, commands, confirmations=0, captured_at=None, journal_timestamp=None, status_timestamp=None, game_mode=None, label=None, x=None, y=None, reason=None):
    stream.emit(type="action.enter-solo-play.update", payload={
        "phase": phase,
        "menuState": state,
        "commandCount": commands,
        "soloConfirmations": confirmations,
        "capturedAt": captured_at,
        "journalTimestamp": journal_timestamp,
        "statusTimestamp": status_timestamp,
        "gameMode": game_mode,
        "clickedLabel": label,
        "clickX": x,
        "clickY": y,
        "reason": reason,
    })

def click_label(raw, label, phase, state, commands):
    matches = exact_regions(raw, label)
    if len(matches) != 1:
        fail("enter-solo-play requires one exact current-frame " + label + " control")
    points = matches[0]["referencePoints"]
    x = int((points[0]["x"] + points[1]["x"] + points[2]["x"] + points[3]["x"]) / 4.0)
    y = int((points[0]["y"] + points[1]["y"] + points[2]["y"] + points[3]["y"]) / 4.0)
    action.call(id="elite-dangerous/pointer-click", inputs={"x": x, "y": y, "holdMs": 40})
    emit_update(phase, state, commands + 1, captured_at=raw["evidence"]["capturedAt"], label=label, x=x, y=y, reason="EXACT_CURRENT_FRAME_TEXT_BOX")

def main(ctx):
    started = task.elapsed_milliseconds()
    baseline = action.call(id="elite-dangerous/filesystem/journal-session-tail", inputs={})
    prior_load = baseline["loadGame"]
    prior_timestamp = None if prior_load == None else prior_load["timestamp"]
    commands = 0
    continue_selected = False
    selected_capture = None
    confirmations = 0
    previous_capture = None
    first_capture = None
    confirmed_session = None
    while task.elapsed_milliseconds() - started < ENTRY_WAIT_MS:
        if selected_capture == None:
            left = action.call(id="elite-dangerous/game-menu-left-text-regions", inputs={})
            captured_at = left["evidence"]["capturedAt"]
            if len(exact_regions(left, "RESUME")) > 0:
                fail("enter-solo-play requires the main menu or Continue mode cards, not an existing game")
            main_menu = unique_labels(left, ["CONTINUE", "GAMEEXTRAS", "OPTIONS"]) or unique_labels(left, ["CONTINUE", "SOCIAL", "OPTIONS", "EXIT"])
            if not continue_selected and main_menu:
                click_label(left, "CONTINUE", "SELECTING_CONTINUE", "MAIN_MENU", commands)
                commands += 1
                continue_selected = True
                task.sleep(milliseconds=SETTLE_MS)
                continue
            modes = action.call(id="elite-dangerous/game-mode-text-regions", inputs={})
            if unique_labels(modes, ["SOLOPLAY", "OPENPLAY", "ARENA", "TRAINING"]):
                click_label(modes, "SOLOPLAY", "SELECTING_SOLO", "MODE_MENU", commands)
                commands += 1
                selected_capture = modes["evidence"]["capturedAt"]
            else:
                emit_update("OBSERVING_MENU", "UNKNOWN", commands, captured_at=captured_at, reason="EXACT_MENU_LABELS_REQUIRED")
            task.sleep(milliseconds=SETTLE_MS)
            continue
        session = action.call(id="elite-dangerous/filesystem/journal-session-tail", inputs={})
        loaded = session["loadGame"]
        is_new = loaded != None and (prior_timestamp == None or loaded["timestamp"] > prior_timestamp) and loaded["timestamp"][:19] >= selected_capture[:19]
        active = is_new and (session["shutdownTimestamp"] == None or session["shutdownTimestamp"] < loaded["timestamp"])
        if is_new and loaded["gameMode"] != "Solo":
            fail("new LoadGame did not confirm Solo GameMode")
        if active:
            if confirmed_session != loaded["timestamp"]:
                confirmations = 0
                previous_capture = None
                first_capture = None
                confirmed_session = loaded["timestamp"]
            status = action.call(id="elite-dangerous/filesystem/status", inputs={})
            status_timestamp = status["source"]["sourceTimestamp"]
            if status["state"] == "AVAILABLE" and status["freshness"] == "CURRENT" and status_timestamp != None and status_timestamp >= loaded["timestamp"] and status["data"].get("GuiFocus") == 0:
                cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
                captured_at = cockpit["profile"]["capturedAt"]
                if cockpit["cockpitHud"]["state"] == "PRESENT":
                    if captured_at != previous_capture:
                        confirmations += 1
                        previous_capture = captured_at
                        if first_capture == None:
                            first_capture = captured_at
                    emit_update("VERIFYING_COCKPIT", "SOLO_COCKPIT", commands, confirmations, captured_at=captured_at, journal_timestamp=loaded["timestamp"], status_timestamp=status_timestamp, game_mode=loaded["gameMode"], reason="NEW_SOLO_SESSION_AND_CURRENT_COCKPIT")
                    if confirmations >= 2:
                        emit_update("COMPLETED", "SOLO_COCKPIT", commands, confirmations, captured_at=captured_at, journal_timestamp=loaded["timestamp"], status_timestamp=status_timestamp, game_mode=loaded["gameMode"], reason="TWO_DISTINCT_CURRENT_SOLO_COCKPIT_CAPTURES")
                        return {
                            "schemaVersion": 1,
                            "task": "ENTER_SOLO_PLAY",
                            "completed": True,
                            "finalState": "SOLO_COCKPIT",
                            "gameMode": "Solo",
                            "commandCount": commands,
                            "soloConfirmations": confirmations,
                            "baselineJournalTimestamp": prior_timestamp,
                            "journalTimestamp": loaded["timestamp"],
                            "statusTimestamp": status_timestamp,
                            "firstCapturedAt": first_capture,
                            "lastCapturedAt": captured_at,
                        }
                    task.sleep(milliseconds=SETTLE_MS)
                    continue
        confirmations = 0
        previous_capture = None
        first_capture = None
        emit_update("WAITING_FOR_SOLO", "UNKNOWN", commands, journal_timestamp=None if loaded == None else loaded["timestamp"], game_mode=None if loaded == None else loaded["gameMode"], reason="NEW_SOLO_LOAD_AND_CURRENT_COCKPIT_REQUIRED")
        task.sleep(milliseconds=SETTLE_MS)
    fail("new Solo cockpit was not independently confirmed within the 120-second entry window")
