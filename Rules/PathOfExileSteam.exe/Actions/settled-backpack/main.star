# inventory-grid owns rail and strip ordering within a sweep. Pin each
# subsequent sweep to its predecessor. Never fill a gap with an older cell.
def instant(stamp):
    # Child and input schemas require UTC. Align fractional precision at the
    # boundary as callers can express the same instant with trailing zeroes.
    whole, _, fraction = stamp[:-1].partition(".")
    return whole + (fraction+"000000000")[:9]

def main(ctx):
    a = ctx.inputs
    after, previous = a["after"], []
    for attempt in range(1, 4):
        if previous:
            task.sleep(milliseconds=120)
        obs = action.call(id="poe2/inventory-grid", inputs=dict(
            layout="KEYBOARD_FRAME", expectedProcessId=a["expectedProcessId"], after=after))
        if obs["processId"] != a["expectedProcessId"]:
            fail("BACKPACK_PID_CHANGED")
        times, cells = obs["times"], obs["cells"]
        if obs["source"] != "resident-wgc" or len(times) != 1 or len(cells) != 60:
            fail("BACKPACK_SOURCE")
        if instant(times[0]) <= instant(after):
            fail("BACKPACK_STALE_SWEEP")
        after = times[-1]
        for i, old in enumerate(previous):
            if old != "UNKNOWN" and old != cells[i]:
                fail("BACKPACK_CHANGED")
        unknown = len([c for c in cells if c == "UNKNOWN"])
        if unknown:
            stream.emit(type="action.poe2.settled-backpack", payload=dict(
                attempt=attempt, unknown=unknown, capturedAt=after))
        if not unknown or attempt == 3:
            return dict(processId=obs["processId"], source=obs["source"], capturedAt=after, cells=cells)
        previous = cells
