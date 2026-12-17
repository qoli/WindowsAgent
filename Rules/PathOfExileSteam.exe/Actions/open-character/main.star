def main(ctx):
    p = action.call(id="poe2/ensure-keyboard-ui", inputs=dict(ctx.inputs, openCharacter=True))
    if p["processId"] != ctx.inputs["expectedProcessId"] or p["panel"] != "CHARACTER" or p["inputMode"] != "KEYBOARD":
        fail("CHARACTER_NOT_VERIFIED")
    stream.emit(type="action.poe2.open-character", payload={
        "command": "NONE", "capturedAt": p["capturedAt"], "panel": p["panel"],
    })
    return p
