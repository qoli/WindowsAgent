def normalize(text):
    word = "".join(text.split())
    for a,b in [("　",""), ("亚","亞"), ("购","購"), ("买","買"), ("贩","販"), ("卖","賣"), ("会","會"), ("仓","倉"), ("库","庫")]:
        word = word.replace(a,b)
    return word

def read(region):
    if region == "DIALOGUE":
        return action.call(id="poe2/vendor-dialogue", inputs={}), (1080,480,480,384)
    if region == "LOWER_NAMEPLATES":
        return action.call(id="poe2/lower-nameplate-text", inputs={}), (1920,912,640,240)
    if region == "NAMEPLATES":
        return action.call(id="poe2/nameplate-text", inputs={}), (768,32,832,304)
    if region == "STASH_LABELS":
        return action.call(id="poe2/stash-label", inputs={}), (960,280,640,408)
    fail("TEXT_REGION")

def main(ctx):
    a = ctx.inputs
    keys = [normalize(t) for t in a["targets"]]
    if "" in keys or len({k: True for k in keys}) != len(keys):
        fail("TEXT_TARGETS")
    data, (x,y,w,h) = read(a["region"])
    e,m = data["evidence"],data["models"]
    f = e["frame"]
    if (f["foreground"]["executableName"].lower() != "pathofexilesteam.exe" or
        f["foreground"]["processId"] != a["expectedProcessId"] or not e["capturedAt"].endswith("Z") or
        (f["width"],f["height"]) != (2560,1440) or (e["image"]["width"],e["image"]["height"]) != (w,h)):
        fail("TEXT_FRAME")
    if (m["provider"] != "DirectML" or m["adapterIndex"] != 0 or
        m["detectionArtifactId"] != "ppocrv6-small-det-onnx-official" or
        m["recognitionArtifactId"] != "ppocrv6-small-rec-onnx-official-w480"):
        fail("TEXT_MODEL")
    lines, by_text, clipped = [], {}, {}
    dialog = a["region"] == "DIALOGUE"
    scale = 4.0/3.0 if dialog else 1.0
    refinement = e.get("lineRefinement",{})
    idx = refinement.get("regionIndex",-1)
    if dialog and (refinement.get("decisionActionId") != "poe2/short-line-crop" or idx >= len(data["regions"])):
        fail("TEXT_REFINEMENT")
    for i,r in enumerate(data["regions"]):
        refined = dialog and i == idx
        if refined:
            obs = refinement["observation"]
            model = obs["model"]
            if (obs["evidence"]["capturedAt"] != e["capturedAt"] or model["provider"] != "DirectML" or
                model["adapterIndex"] != 0 or model["artifactId"] != "ppocrv6-small-rec-onnx-official-w480"):
                fail("TEXT_REFINEMENT_SOURCE")
            r = dict(r, text=obs["text"],recognitionConfidence=obs["confidence"])
        xs = [p["x"] for p in r["points"]]
        ys = [p["y"] for p in r["points"]]
        if min(xs)<0 or min(ys)<0 or max(xs)>w or max(ys)>h:
            fail("TEXT_BOUNDS")
        line = dict(refined=refined,text=r["text"], left=x+int(scale*min(xs)), right=x+int(scale*max(xs)),
                    top=y+int(scale*min(ys)), bottom=y+int(scale*max(ys)),
                    x=x+int(scale*(min(xs)+max(xs))/2), y=y+int(scale*(min(ys)+max(ys))/2),
                    recognitionConfidence=r["recognitionConfidence"], detectionConfidence=r["detectionConfidence"])
        lines.append(line)
        key = normalize(r["text"])
        # A cropped 公會倉庫 suffix may be a confident exact 倉庫 match.
        if min(xs)<=0 or min(ys)<=0 or max(xs)>=w-1 or max(ys)>=h-1:
            clipped[key] = True
        by_text.setdefault(key, []).append(line)
    matches = []
    for key, target in zip(keys,a["targets"]):
        group = by_text.get(key,[])
        hit = dict(target=target,state="AMBIGUOUS" if group else "MISSING")
        if len(group)==1:
            b = group[0]
            if key in clipped or b["recognitionConfidence"] < 0.85 or b["detectionConfidence"] < 0.65 or b["right"] <= b["left"] or b["bottom"] <= b["top"]:
                hit["state"] = "UNCERTAIN"
            else:
                hit.update(state="FOUND",box=b)
        matches.append(hit)
    return dict(processId=a["expectedProcessId"],region=a["region"],source="PP-OCRv6/DirectML",
                capturedAt=e["capturedAt"],matches=matches,lines=lines)
