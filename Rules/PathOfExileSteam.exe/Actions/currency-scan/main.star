# Fixed centres relative to the 840 x 648 crop, ordered by visual row.
ROWS = [
    (70, [
        (62, "Orb of Transmutation", "蛻變石"),
        (143, "Greater Orb of Transmutation", "高階蛻變石"),
        (224, "Perfect Orb of Transmutation", "完美蛻變石"),
        (332, "Orb of Alchemy", "點金石"),
        (422, "Vaal Orb", "瓦爾寶珠"),
        (512, "Orb of Annulment", "無效石"),
        (620, "Lesser Jeweller's Orb", "低階工匠石"),
        (701, "Greater Jeweller's Orb", "高階工匠石"),
        (782, "Perfect Jeweller's Orb", "完美工匠石"),
    ]),
    (160, [
        (62, "Orb of Augmentation", "增幅石"),
        (143, "Greater Orb of Augmentation", "高階增幅石"),
        (224, "Perfect Orb of Augmentation", "完美增幅石"),
        (332, "Orb of Chance", "機會石"),
        (422, "Fracturing Orb", "破裂石"),
        (512, "Divine Orb", "神聖石"),
        (782, "Artificer's Orb", "巧匠石"),
    ]),
    (250, [
        (62, "Regal Orb", "富豪石"),
        (143, "Greater Regal Orb", "高階富豪石"),
        (224, "Perfect Regal Orb", "完美富豪石"),
        (377, "Mirror of Kalandra", "卡蘭德的魔鏡"),
        (467, "Hinekora's Lock", "悉妮蔻拉的髮絲"),
    ]),
    (277, [
        (602, "Arcanist's Etcher", "奧術蝕刻師"),
        (692, "Armourer's Scrap", "護甲片"),
        (782, "Blacksmith's Whetstone", "磨刀石"),
    ]),
    (340, [
        (62, "Exalted Orb", "崇高石"),
        (143, "Greater Exalted Orb", "高階崇高石"),
        (224, "Perfect Exalted Orb", "完美崇高石"),
    ]),
    (367, [(692, "Glassblower's Bauble", "玻璃彈珠"), (782, "Gemcutter's Prism", "寶石匠的稜鏡")]),
    (430, [
        (62, "Chaos Orb", "混沌石"),
        (143, "Greater Chaos Orb", "高階混沌石"),
        (224, "Perfect Chaos Orb", "完美混沌石"),
    ]),
    (484, [(782, "Scroll of Wisdom", "知識卷軸")]),
    (601, [
        (287, "Transmutation Shard", "蛻變石碎片"),
        (377, "Regal Shard", "富豪石碎片"),
        (467, "Chance Shard", "機率碎片"),
        (557, "Artificer's Shard", "工匠碎片"),
    ]),
]

def currency_art(pixels, left, stride, start):
    # Three blue transmutation masks followed by gold, red and bronze art.
    # Inspect only the interiors. No quantity or ownership is inferred.
    for x in [62,143,224,332,422,512,620]:
        hits, low, high = 0, 255, 0
        for dy in range(4):
            i = start+dy*stride+left+x
            for p in pixels[i-12:i+12]:
                green = p//256%256
                low, high = min(low, green), max(high, green)
                colour = p%256-p//65536
                if (colour if x < 300 or x == 512 else -colour) >= 10:
                    hits += 1
        if hits < (28 if x == 512 else 60) or (x < 300 and high-low < 24):
            return False
    return True

def main(ctx):
    s = observer.screen.read_region(x=48, y=174, w=672, h=51, sampling="native")
    f, box, im = s["frame"], s["physicalRegion"], s["image"]
    fg = f["foreground"]
    if not fg["processId"] or fg["executableName"].lower() != "pathofexilesteam.exe" or f["width"] != 2560 or f["height"] != 1440:
        return job.fail(code="CURRENCY_PROFILE", message="Expected 2560x1440 Steam foreground")
    if s["sampling"] != "native" or box["left"] != 64 or box["top"] != 232 or box["width"] != 896 or box["height"] != 68:
        return job.fail(code="CURRENCY_REGION", message="Invalid currency artwork region")
    if im["encoding"] != "rgb24-packed" or im["width"] != 896 or im["height"] != 68 or len(im["pixels"]) != 896*68:
        return job.fail(code="CURRENCY_PIXELS", message="Invalid region pixels")
    matches = []
    for hud, left, top in [("CONTROLLER", 320, 224), ("KEYBOARD", 22, 169)]:
        if currency_art(im["pixels"], left-64, 896, (top+67-232)*896):
            matches.append((hud, left, top))
    if len(matches) != 1:
        return job.fail(code="CURRENCY_LAYOUT", message="Expected one unobscured Currency tab at default scale")
    hud, left, top = matches[0]
    slots = []
    for row, (y, group) in enumerate(ROWS):
        for col, (x, name, zh) in enumerate(group):
            slots.append({"row": row+1, "column": col+1, "x": x, "y": y, "name": name, "nameZh": zh})
    return {"schemaVersion": 1, "processId": fg["processId"], "capturedAt": f["capturedAt"],
            "source": "resident-wgc", "hud": hud, "slots": slots,
            "crop": {"left": left, "top": top, "width": 840, "height": 648}}
