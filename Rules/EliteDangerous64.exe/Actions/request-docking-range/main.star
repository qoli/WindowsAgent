def main(ctx):
    target_name = ctx.inputs.get("targetName")
    if target_name == None:
        raw = action.call(id="elite-dangerous/request-docking-distance-regions", inputs={})
    else:
        raw = action.call(id="elite-dangerous/request-docking-named-distance-regions", inputs={"targetName": target_name})
        if "lineRefinement" not in raw["evidence"]:
            fail("named target distance requires same-frame line refinement evidence")
        raw["expectedTargetName"] = target_name
    return action.call(id="elite-dangerous/request-docking-range-classifier", inputs=raw)
