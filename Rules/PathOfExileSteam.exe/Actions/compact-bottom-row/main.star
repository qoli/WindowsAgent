# Native centres match the inspection strip. Only the click adapter uses
# reference coordinates. Columns are one-based outside the planner.
X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
CLICK_X = [1298, 1351, 1403, 1456, 1509, 1562, 1614, 1666, 1720, 1772, 1825, 1877]

def plan(cells, anchors):
    occupied = {}
    for i, item in enumerate(cells):
        if item == "EMPTY":
            continue
        if item == "UNKNOWN" or item in occupied:
            fail("Unsupported or ambiguous bottom row")
        occupied[item] = i

    selected = {}
    for anchor in anchors:
        item = anchor["item"]
        if item in selected or item not in occupied:
            fail("Duplicate or absent visual target")
        i = occupied[item]
        if abs(anchor["x"] - X[i]) > 26 or abs(anchor["y"] - 1103) > 26:
            fail("Visual target does not match the current slot")
        selected[item] = i
    if not anchors:
        selected = occupied

    expected = list(cells)
    moves = []
    right = 11
    for i in range(11, -1, -1):
        item = cells[i]
        if item not in selected:
            continue
        for j in range(right, i - 1, -1):
            if j == i or expected[j] == "EMPTY":
                right = j - 1
                if j != i:
                    expected[i] = "EMPTY"
                    expected[j] = item
                    moves.append({"source": i + 1, "destination": j + 1, "item": item})
                break
    return moves, expected

def check_time():
    if task.elapsed_milliseconds() >= 30000:
        fail("Inventory operation exceeded 30 s")

def emit(phase, decision, obs, column=0, command="NONE"):
    stream.emit(type="action.inventory.update", payload={
        "phase": phase, "decision": decision, "observation": obs,
        "column": column, "command": command, "elapsedMs": task.elapsed_milliseconds(),
    })

def observe():
    check_time()
    state = action.call(id="poe2/bottom-row", inputs={})
    check_time()
    return state

def time_key(obs):
    # UTC RFC3339Nano timestamps have a variable-width fractional part.
    value = obs["capturedAt"]
    if not value.endswith("Z"):
        fail("Expected UTC frame timestamp")
    return value[:-1]

def confirm(phase, previous, expected, highlight=0):
    for attempt in range(3):
        task.sleep(milliseconds=120)
        state = observe()
        fresh = state["processId"] == previous["processId"] and time_key(state) > time_key(previous)
        if fresh and state["cells"] == expected and state["highlight"] == highlight:
            emit(phase, "PASS", state, highlight)
            return state
        # Wait only for unchanged visual evidence or for hover to clear.
        pending = state["cells"] == previous["cells"] or state["cells"] == expected
        if not fresh or not pending or attempt == 2:
            emit(phase, "BLOCK", state, highlight)
            fail("Inventory verification failed at " + phase + ". Inspect the cursor before resuming.")
        emit(phase, "WAIT", state, highlight)
        previous = state

def move(phase, obs, column=0):
    emit(phase, "COMMAND", obs, column, "HOVER" if column else "PARK")
    check_time()
    action.call(id="poe2/inventory-move", inputs={
        "expectedProcessId": obs["processId"],
        "x": X[column - 1] if column else 2170, "y": 1103 if column else 1170,
    })

def click(phase, obs, column):
    emit(phase, "COMMAND", obs, column, phase)
    check_time()
    action.call(id="poe2/inventory-click", inputs={"expectedProcessId": obs["processId"], "x": CLICK_X[column - 1], "y": 827})

def main(ctx):
    mode = ctx.inputs["mode"]
    anchors = ctx.inputs.get("anchors", [])
    state = observe()
    emit("INITIAL", "OBSERVED", state)
    moves, expected = plan(state["cells"], anchors)
    if mode == "APPLY":
        if moves:
            move("READY", state, moves[0]["destination"])
            state = confirm("READY", state, state["cells"])
        for step in moves:
            src, dst = step["source"], step["destination"]
            after = list(state["cells"])
            if after[src - 1] != step["item"] or after[dst - 1] != "EMPTY":
                fail("Source or destination conflict")
            after[src - 1] = "EMPTY"
            after[dst - 1] = step["item"]
            click("PICK", state, src)
            move("CARRY", state, dst)
            state = confirm("CARRY", state, after, dst)
            click("DROP", state, dst)
            move("PLACED", state)
            state = confirm("PLACED", state, after)
        state = confirm("FINAL", state, expected, state["highlight"] if not moves else 0)
    return {
        "schemaVersion": 1, "mode": mode, "result": "VERIFIED" if mode == "APPLY" else "PLANNED",
        "selection": "ANCHORS" if anchors else "ALL", "moves": moves,
        "expected": expected, "observed": state, "elapsedMs": task.elapsed_milliseconds(),
    }
