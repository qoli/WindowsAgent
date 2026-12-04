def main(ctx):
    listing = observer.file.list(path={"root": "elite-dangerous-journal", "relative": "."}, maxDepth=1, maxEntries=4096)
    latest = None
    for entry in listing["entries"]:
        relative = entry["relative"]
        if entry["kind"] == "file" and relative.startswith("Journal.") and relative.endswith(".log") and (latest == None or entry["modifiedAt"] > latest["modifiedAt"]):
            latest = entry
    if latest == None:
        return {
            "schemaVersion": 1,
            "state": "ABSENT",
            "source": {"file": None, "observedAt": None, "modifiedAt": None, "sizeBytes": None, "offset": None},
            "loadGame": None,
            "shutdownTimestamp": None,
        }
    tail = observer.file.read_json_lines(path={"root": "elite-dangerous-journal", "relative": latest["relative"]}, maxBytes=262144, maxLines=128)
    load_game = None
    shutdown = None
    for item in tail["items"]:
        event = item.get("event")
        if event not in ["LoadGame", "Shutdown"]:
            continue
        timestamp = item.get("timestamp")
        if type(timestamp) != "string" or len(timestamp) < 20 or not timestamp.endswith("Z"):
            return job.fail(code="ED_SESSION_EVENT_INVALID", message="session event has no UTC timestamp")
        if event == "LoadGame":
            mode = item.get("GameMode")
            if type(mode) != "string" or len(mode) == 0:
                return job.fail(code="ED_SESSION_EVENT_INVALID", message="LoadGame has no GameMode")
            if load_game == None or timestamp > load_game["timestamp"]:
                load_game = {"timestamp": timestamp, "gameMode": mode}
        elif shutdown == None or timestamp > shutdown:
            shutdown = timestamp
    return {
        "schemaVersion": 1,
        "state": "AVAILABLE",
        "source": {"file": latest["relative"], "observedAt": tail["observedAt"], "modifiedAt": tail["modifiedAt"], "sizeBytes": tail["sizeBytes"], "offset": tail["offset"]},
        "loadGame": load_game,
        "shutdownTimestamp": shutdown,
    }
