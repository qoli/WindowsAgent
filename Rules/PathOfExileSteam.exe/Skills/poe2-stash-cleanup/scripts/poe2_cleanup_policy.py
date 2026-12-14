"""Conservative campaign advice for validated REVIEW entries. No I/O or consent."""

import re

POLICY = "lightning-bow-campaign-v2"
RESTRICTED = {
    "CLASS": "非本次清理的裝備類別",
    "RARITY": "傳奇或其他受保護稀有度",
    "STATUS": "物品有受保護狀態、標價、鑲嵌物或藥劑／護符品質",
    "FORMAT": "缺少可核對的物品等級或基底",
}
# A narrow early-campaign policy. Unexpected lines stay visible for human review.
ARMOUR = {"頭部", "胸甲", "手套", "鞋子", "Helmets", "Body Armours", "Gloves", "Boots"}
OTHER = {
    "輕盾",
    "圓盾",
    "盾牌",
    "法器",
    "十字弓",
    "單手錘",
    "雙手錘",
    "單手劍",
    "雙手劍",
    "單手斧",
    "雙手斧",
    "匕首",
    "長矛",
    "長杖",
    "細杖",
    "權杖",
    "法杖",
    "征戰長杖",
    "Shields",
    "Bucklers",
    "Foci",
    "Crossbows",
    "One Hand Maces",
    "Two Hand Maces",
    "One Hand Swords",
    "Two Hand Swords",
    "One Hand Axes",
    "Two Hand Axes",
    "Daggers",
    "Spears",
    "Staves",
    "Wands",
    "Sceptres",
    "Quarterstaves",
}
BOW = {"弓", "箭袋", "Bows", "Quivers"}
FLASKS = {"生命藥劑": "生命", "魔力藥劑": "魔力"}
NORMAL = {"中", "普通", "一般", "Normal"}
LEVEL = re.compile(r"(?:物品等級|Item Level):\s*([1-9][0-9]?|100)", re.I)
QUALITY = re.compile(r"(?:品質|Quality):\s*\+?([0-9]{1,2})%(?: \(augmented\))?", re.I)
SOCKETS = re.compile(r"(?:插槽|Sockets):\s*(S(?: S){0,5})", re.I)
SPECIAL = re.compile(
    r"未鑑定|污染|汙染|腐化|鏡像|已複製|綁定|分裂|破裂|聖化|不可交易|不可修改|鑲嵌|"
    r"價格|標價|備註|註記|堆疊數量|符文\)|靈魂核心\)|"
    r"unidentified|corrupted|mirrored|sanctified|fractured|split|bound|stack size:|"
    r"note:|~price|~b/o|\((?:rune|soul core|enchant|crafted|augmented rune)\)",
    re.I,
)
VALUABLE = re.compile(
    r"生命|抗性|速度|智慧|敏捷|力量|全能力|技能|魔力|投射物|箭矢|閃電|傷害|暴擊|稀有度|"
    r"life|resistance|speed|intelligence|dexterity|strength|all attributes|skill|mana|"
    r"projectile|arrow|lightning|damage|critical|rarity",
    re.I,
)
# Only fully understood, minor local defence/accuracy rolls are eligible.
MINOR = re.compile(
    r"(?:\+([0-9]+) (?:to (?:Armour|Evasion Rating|Accuracy Rating)|(?:點 )?(?:護甲|閃避值|命中值))|"
    r"([0-9]+)% increased (?:Armour|Evasion Rating)|增加 ([0-9]+)% (?:護甲|閃避值))",
    re.I,
)


def minor_roll(line):
    match = MINOR.fullmatch(line)
    return match is not None and int(next(v for v in match.groups() if v)) <= 15


def details(item):
    """Preserve the full grouped projection even for unsupported or special items."""
    groups = item["sections"]
    info = {
        "base": groups[0][0] if len(groups[0]) == 1 else None,
        "itemLevel": None,
        "quality": None,
        "sockets": None,
        "modifiers": [],
    }
    seen = set()
    ambiguous = False
    special = False
    for group in groups[1:]:
        for raw in group:
            line = raw.strip().replace("：", ":")
            special |= bool(SPECIAL.search(line))
            if m := LEVEL.fullmatch(line):
                key, value = "itemLevel", int(m[1])
            elif m := QUALITY.fullmatch(line):
                key, value = "quality", int(m[1])
            elif m := SOCKETS.fullmatch(line):
                key, value = "sockets", len(m[1].split())
            else:
                if re.match(
                    r"^(?:物品等級|Item Level|品質|Quality|插槽|Sockets)\b", line, re.I
                ):
                    ambiguous = True
                if "itemLevel" in seen:
                    info["modifiers"].append(raw)
                continue
            if key in seen:
                ambiguous = True
            seen.add(key)
            info[key] = value
    return info, ambiguous, special


def plain_belt_item(item, info, ambiguous, special):
    return (
        item["restriction"] == "NONE"
        and item["rarity"] in NORMAL
        and not (ambiguous or special or item["sections"][0])
        and info["itemLevel"] is not None
        and info["itemLevel"] <= 30
        and info["quality"] is None
        and info["sockets"] is None
        and item["width"] == 1
        and item["height"] == (1 if item["itemClass"] == "護符" else 2)
    )


def spare_charms(items):
    """Keep the highest-level copy of each identical charm on this page."""
    reserves = {}
    spares = set()
    for item in items:
        if item["itemClass"] != "護符":
            continue
        info, ambiguous, special = details(item)
        if not plain_belt_item(item, info, ambiguous, special):
            continue
        groups = item["sections"]
        if (
            len(groups) not in (5, 6)
            or len(groups[1]) != 4
            or len(groups[-3]) != 1
            or not LEVEL.fullmatch(groups[-3][0].replace("：", ":"))
            or len(groups[-2]) != 2
            or not groups[-2][0].startswith("{ 固定詞綴")
        ):
            continue
        # Ignore only the item level. Different charges, effects, requirements
        # or triggers are never substitutes, even with the same name.
        key = item["name"], tuple(map(tuple, groups[:-3] + groups[-2:]))
        position = item["row"], item["column"]
        current = info["itemLevel"], position
        if key in reserves:
            old = reserves[key]
            if old[0] >= current[0]:
                spares.add(position)
                continue
            spares.add(old[1])
        reserves[key] = current
    return spares


def classify(item, *, spares=()):
    """Advisory decisions only. No pricing, disposal, or direct inputs."""
    info, ambiguous, special = details(item)
    kind, rarity = item["itemClass"], item["rarity"]
    mods = info["modifiers"]

    def advise(decision, *reasons):
        return {**info, "decision": decision, "reasons": list(reasons)}

    if item["restriction"] != "NONE":
        return advise("KEEP", RESTRICTED[item["restriction"]])
    if kind in FLASKS or kind == "護符":
        if not plain_belt_item(item, info, ambiguous, special):
            return advise("KEEP", "只評估等級 30 以下、無品質的普通藥劑與護符")
        if kind == "護符":
            if (item["row"], item["column"]) in spares:
                return advise("SELL", "同頁另有相同效果、物品等級不低於這枚的普通護符")
            return advise("KEEP", "保留備用護符，同名仍需比對效果與觸發條件")
        props = item["sections"][1]
        if (
            len(props) == 3
            and re.fullmatch(r"(?:低階|中型|良質|優質)" + kind, item["name"])
            and re.fullmatch(r"\d+(?:\.\d+)? 秒內恢復 \d+ " + FLASKS[kind], props[0])
            and len(mods) == 1
            and mods[0].startswith("右鍵點擊以喝下藥劑")
        ):
            return advise("SELL", props[0], "無品質的前期普通藥劑，先比較現用藥劑")
        return advise("KEEP", "非可辨認的前期普通藥劑")
    if kind in BOW:
        return advise("KEEP", "弓或箭袋，先與閃電弓目前裝備比較")
    if kind not in ARMOUR | OTHER or rarity not in NORMAL | {
        "魔法",
        "Magic",
        "稀有",
        "Rare",
    }:
        return advise("KEEP", "非劇情清倉範圍")
    if special:
        return advise("KEEP", "特殊狀態、已鑲入升級物或標價")
    if ambiguous or info["itemLevel"] is None or (rarity not in NORMAL and not mods):
        return advise("KEEP", "物品屬性或詞綴不完整，需人工確認")
    if info["itemLevel"] > 30 or (info["quality"] or 0) >= 20:
        return advise("KEEP", "物品等級超過 30 或品質達 20%，先檢查基底價值")
    useful = [line for line in mods if VALUABLE.search(line)]
    if useful:
        return advise("KEEP", "有值得比較的詞綴", *useful)
    if any(not minor_roll(line.strip()) for line in mods):
        return advise("KEEP", "有未能可靠估值的詞綴")
    why = "只有低數值本地防禦或命中" if mods else "低等級普通裝備，未見額外詞綴"
    recyclable = []
    if info["quality"]:
        recyclable.append(f"品質 {info['quality']}%")
    if info["sockets"]:
        recyclable.append(f"插槽 {info['sockets']} 個，分解前再確認未鑲嵌")
    if recyclable:
        return advise("SALVAGE", why, *recyclable)
    return advise("SELL", why, "未見品質或插槽")
