def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    result = action.call(id="poe2/vendor-trade", inputs=dict(expectedProcessId=pid, mode="CLOSE"))
    if result["processId"] != pid or result["mode"] != "CLOSE" or result["state"] != "HUD":
        fail("VENDOR_CLOSE_MISMATCH")
    stream.emit(type="action.poe2.close-vendor", payload=dict(phase="VERIFIED", capturedAt=result["verifiedAt"]))
    return result
