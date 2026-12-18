def main(ctx):
    a = ctx.inputs
    w,h = a["window"]["width"],a["window"]["height"]
    choices = []
    for index,r in enumerate(a["candidates"]):
        xs = [p["x"] for p in r["points"]]
        ys = [p["y"] for p in r["points"]]
        l,t = int(min(xs)),int(min(ys))
        right,bottom = int(max(xs))+1,int(max(ys))+1
        width,height = right-l,bottom-t
        if (r["detectionConfidence"] < 0.65 or l < w//2 or t < h*2//3 or
            height < 10 or height > 42 or width < 16 or width > 3*height):
            continue
        left,top = max(0,l-4),max(0,t-2)
        crop = dict(x=left,y=top,w=min(w,right+4)-left,h=min(h,bottom+2)-top)
        choices.append(dict(regionIndex=index,crop=crop,reason="SHORT_LINE"))
    if len(choices)==1:
        return choices[0]
    return dict(crop=None,reason="AMBIGUOUS" if choices else "NO_SHORT_LINE")
