# Check the entire immutable selection before opening even the first page.
def plan_rounds(args):
    claimed, plans = {}, []
    for items in args["items"]:
        plan = sale_plan(dict(args, items=items))
        pending = []
        # Use exactly the tab grouping and order used by sell_round.
        for tab, sources in plan[0].items():
            for source in sources:
                r, c = source["row"]-1, source["column"]-1
                w, h = source["width"], source["height"]
                if r+h > 24 or c+w > 24:
                    fail("SALE_SOURCE_BOUNDS")
                for cell in rectangle(r*24+c, 24, w, h):
                    key = (tab, cell)
                    if key in claimed:
                        fail("SALE_SOURCE_OVERLAP")
                    claimed[key] = True
                pending.append(source)
        # Predict a fresh bag per trip. Live checks still use the actual bag.
        room(["EMPTY"]*60, pending)
        plans.append(plan)
    return plans

def main(ctx):
    args = ctx.inputs
    plans = plan_rounds(args)
    rounds, after = [], ""
    for i, plan in enumerate(plans):
        receipt = sell_round(args, plan, i+1, after)
        rounds.append(receipt)
        after = receipt["verifiedAt"]
    return dict(processId=args["expectedProcessId"], source="resident-wgc", result="VERIFIED",
                state="HUD", verifiedAt=after, rounds=rounds)
