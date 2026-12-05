def main(ctx):
    visible = action.call(id="elite-dangerous/interdiction-reaction-detector", inputs={"x1": 1235, "y1": 151, "x2": 1825, "y2": 283})
    if visible:
        stream.emit(type="action.interdiction.report", payload={"state": "SUBMISSION_BANNER_VISIBLE"})
    return {
        "schemaVersion": 1,
        "state": "REPORTED" if visible else "NO_CURRENT_ALERT",
    }
