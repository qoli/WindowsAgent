def read(region):
    if region=="SHOP":
        return action.call(id="poe2/merchant-shop",inputs={}), (208,56,464,128,1,1)
    if region=="MENU":
        return action.call(id="poe2/merchant-menu",inputs={}), (1056,560,320,480,4,3)
    if region=="EDITOR_TALL":
        return action.call(id="poe2/merchant-editor-tall",inputs={}), (968,512,468,372,4,3)
    if region=="EDITOR":
        return action.call(id="poe2/merchant-editor",inputs={}), (968,448,468,372,4,3)
    if region=="TIP00":
        return action.call(id="poe2/merchant-tip00",inputs={}), (320,184,580,448,1,1)
    if region=="TIP01":
        return action.call(id="poe2/merchant-tip01",inputs={}), (320,540,580,448,1,1)
    if region=="TIP02":
        return action.call(id="poe2/merchant-tip02",inputs={}), (320,896,580,448,1,1)
    if region=="TIP10":
        return action.call(id="poe2/merchant-tip10",inputs={}), (796,184,580,448,1,1)
    if region=="TIP11":
        return action.call(id="poe2/merchant-tip11",inputs={}), (796,540,580,448,1,1)
    if region=="TIP12":
        return action.call(id="poe2/merchant-tip12",inputs={}), (796,896,580,448,1,1)
    if region=="TIP20":
        return action.call(id="poe2/merchant-tip20",inputs={}), (128,184,580,448,1,1)
    if region=="TIP21":
        return action.call(id="poe2/merchant-tip21",inputs={}), (128,540,580,448,1,1)
    fail("MERCHANT_OCR_REGION")

def main(ctx):
    a = ctx.inputs
    r,(x,y,w,h,num,den) = read(a["region"])
    e,m = r["evidence"],r["models"]
    f = e["frame"]
    if (f["foreground"]["executableName"].lower()!="pathofexilesteam.exe" or
        f["foreground"]["processId"]!=a["expectedProcessId"] or
        (f["width"],f["height"])!=(2560,1440) or (e["image"]["width"],e["image"]["height"])!=(w,h) or
        m["provider"]!="DirectML" or m["adapterIndex"]!=0 or
        m["detectionArtifactId"]!="ppocrv6-small-det-onnx-official" or
        m["recognitionArtifactId"]!="ppocrv6-small-rec-onnx-official-w480"):
        fail("MERCHANT_OCR_SOURCE")
    return dict(processId=a["expectedProcessId"],region=a["region"],source="PP-OCRv6/DirectML",
                capturedAt=e["capturedAt"],nativeX=x,nativeY=y,width=w,height=h,
                scaleNumerator=num,scaleDenominator=den,regions=r["regions"],models=m)
