def main(ctx):
    # Small enclosing native regions align to the 1920 reference lattice.
    centres=[(68,204),(160,208),(156,1250),(492,1304),(825,1408)]
    boxes=[((x-3)//4*4,(y-3)//4*4) for x,y in centres]
    s=observer.screen.read_regions(regions=[dict(x=x*3//4,y=y*3//4,w=9,h=9) for x,y in boxes],sampling="native")
    f=s["frame"]
    fg=f["foreground"]
    if (fg["processId"]!=ctx.inputs["expectedProcessId"] or fg["executableName"].lower()!="pathofexilesteam.exe"
        or (f["width"],f["height"])!=(2560,1440) or s["sampling"]!="native" or len(s["regions"])!=len(boxes)):
        job.fail(code="SIDE_FRAME",message="Invalid stash entry frame")
    votes=[]
    for i,part in enumerate(s["regions"]):
        b,im=part["physicalRegion"],part["image"]
        left,top=boxes[i]
        if ((b["left"],b["top"],b["width"],b["height"])!=(left,top,12,12) or
            im["encoding"]!="rgb24-packed" or im["width"]!=12 or im["height"]!=12 or len(im["pixels"])!=144):
            job.fail(code="SIDE_REGION",message="Invalid controller patch")
        x,y=centres[i]
        hits=0
        for j in range(y-top-3,y-top+3):
            for k in range(x-left-3,x-left+3):
                v=im["pixels"][j*12+k]
                r,g,blue=v//65536,v//256%256,v%256
                if (g>r+34 and g>blue+55) if i==4 else (r>blue+20 and r>98):
                    hits+=1
        votes.append(hits)
    return dict(processId=fg["processId"],capturedAt=f["capturedAt"],votes=votes)
