"""Review one stash page. Only a confirmed subset can be moved to the backpack."""

import hashlib
import json
import re
import sys
import tempfile
from datetime import datetime, timezone
from http.client import HTTPException
from pathlib import Path

import windowsagent_client as agent
import poe2_stream as stream
from poe2_player_state import StateError, age, fields, number, read_input, require, utc

ACTION = "poe2/stash-cleanup"
CONFIRMATION = "WITHDRAW_TO_BACKPACK_ONLY"
POLICY = "lightning-bow-campaign-v2"
LAYOUTS = {"NORMAL": 12, "QUAD": 24}
DIGEST = re.compile(r"[0-9a-f]{64}")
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


def fingerprint(item):
    groups = [[item[k] for k in ("itemClass", "rarity", "name")], *item["sections"]]
    canonical = "\n".join("\0".join(group) for group in groups).encode()
    require(len(canonical) <= 4096, "CLEANUP_FIELD_SIZE")
    return hashlib.sha256(canonical).hexdigest()


def validate_item(item):
    fields(
        item,
        [
            "row",
            "column",
            "width",
            "height",
            "itemClass",
            "rarity",
            "name",
            "fingerprint",
            "sections",
            "restriction",
        ],
    )
    groups = item["sections"]
    require(
        isinstance(groups, list)
        and 2 <= len(groups) <= 16
        and all(isinstance(group, list) for group in groups)
        and sum(map(len, groups)) <= 48
        and all(
            isinstance(item[k], str) and 1 <= len(item[k]) <= 80
            for k in ("itemClass", "rarity", "name")
        )
        and all(
            isinstance(v, str)
            and 1 <= len(v) <= 128
            and not re.search(r"[\x00-\x1f\x7f]", v)
            for v in [
                item["itemClass"],
                item["rarity"],
                item["name"],
                *(v for g in groups for v in g),
            ]
        )
        and item["restriction"] in {"NONE", *RESTRICTED}
        and fingerprint(item) == item["fingerprint"],
        "CLEANUP_CONTENT_MISMATCH",
    )


def claim(used, item, rows, columns, *, bag=False):
    r = item["inventoryRow" if bag else "row"]
    c = item["inventoryColumn" if bag else "column"]
    w, h = item["width"], item["height"]
    require(
        number(w, 1, 2)
        and number(h, 1, 4)
        and number(r, 1, rows - h + 1)
        and number(c, 1, columns - w + 1),
        "CLEANUP_BOUNDS",
    )
    cells = {(i, j) for i in range(r, r + h) for j in range(c, c + w)}
    require(used.isdisjoint(cells), "CLEANUP_OVERLAP")
    used.update(cells)


def identity(report, mode, ref):
    stream.invocation_path(ref, "CLEANUP")
    require(
        report["state"] == "COMPLETED"
        and report["invocationId"] == ref
        and report["ruleId"] == stream.RULE
        and report["actionId"] == ACTION
        and report["runtime"] == stream.RUNTIME
        and all(
            DIGEST.fullmatch(report["ruleVersion"][k])
            for k in ("generation", "packageSha256")
        ),
        "CLEANUP_REPORT",
        ref,
    )
    data = report["output"]
    require(
        data["mode"] == mode
        and data["schemaVersion"] == 1
        and data["source"] == "resident-wgc"
        and number(data["processId"])
        and data["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and data["layout"] in LAYOUTS
        and number(data["tabCount"], 1, 24)
        and number(data["tabIndex"], 1, data["tabCount"])
        and isinstance(data["items"], list),
        "CLEANUP_SOURCE",
        ref,
    )
    utc(data["verifiedAt"])
    return data


def review(report, ref):
    data = identity(report, "REVIEW", ref)
    n, used = LAYOUTS[data["layout"]], set()
    groups = {name: [] for name in ("KEEP", "SELL", "SALVAGE")}
    for item in data["items"]:
        validate_item(item)
        claim(used, item, n, n)
    spares = spare_charms(data["items"]) if data["result"] == "COMPLETE" else set()
    for item in data["items"]:
        advice = classify(item, spares=spares)
        key = f"R{item['row']}C{item['column']}"
        groups[advice["decision"]].append({"id": key, **item, **advice})
    unresolved = data["unresolved"]
    require(
        isinstance(unresolved, list)
        and data["result"] == ("PARTIAL" if unresolved else "COMPLETE"),
        "CLEANUP_COVERAGE",
        ref,
    )
    for gap in unresolved:
        fields(gap, ["row", "column", "reason"])
        require(gap["reason"] in ("FOOTPRINT", "NO_UPDATE"), "CLEANUP_GAP", ref)
        claim(used, dict(gap, width=1, height=1), n, n)
    plan = {
        "policy": POLICY,
        "reviewInvocationId": ref,
        "ruleVersion": report["ruleVersion"],
        **{
            k: data[k]
            for k in (
                "processId",
                "tabIndex",
                "tabCount",
                "layout",
                "modifier",
                "verifiedAt",
                "result",
            )
        },
        "unresolved": unresolved,
        "groups": groups,
        "counts": {k: len(items) for k, items in groups.items()},
    }
    digest = hashlib.sha256(
        json.dumps(
            plan, ensure_ascii=False, sort_keys=True, separators=(",", ":")
        ).encode()
    ).hexdigest()
    return {**plan, "reviewDigest": digest}


def prepare(request, *, fetch=stream.result, now=None):
    fields(
        request, ["mode", "reviewInvocationId", "reviewDigest", "confirmation", "items"]
    )
    require(
        request["mode"] == "WITHDRAW"
        and request["confirmation"] == CONFIRMATION
        and isinstance(request["reviewDigest"], str)
        and DIGEST.fullmatch(request["reviewDigest"])
        and isinstance(request["items"], list)
        and 1 <= len(request["items"]) <= 8,
        "CLEANUP_APPROVAL_REQUIRED",
    )
    seen = set()
    for entry in request["items"]:
        fields(entry, ["id", "decision"])
        key = entry["id"]
        require(
            isinstance(key, str)
            and re.fullmatch(r"R[1-9][0-9]?C[1-9][0-9]?", key)
            and key not in seen
            and entry["decision"] in ("SELL", "SALVAGE"),
            "CLEANUP_SELECTION",
        )
        seen.add(key)
    ref = request["reviewInvocationId"]
    stream.invocation_path(ref, "CLEANUP")
    # Re-fetch the invocation. Never trust local paths, edited plans or supplied item fields.
    plan = review(fetch(ACTION, ref), ref)
    require(
        plan["result"] == "COMPLETE"
        and plan["reviewDigest"] == request["reviewDigest"],
        "CLEANUP_REVIEW_MISMATCH",
        ref,
    )
    when = utc(plan["verifiedAt"])
    require(
        age(when, when, now or datetime.now(timezone.utc)) == "recent",
        "CLEANUP_REVIEW_EXPIRED",
        ref,
    )
    eligible = {v["id"]: v for k in ("SELL", "SALVAGE") for v in plan["groups"][k]}
    items = []
    for entry in request["items"]:
        row = eligible.get(entry["id"])
        require(
            row
            and row["decision"] == entry["decision"]
            and row["restriction"] == "NONE",
            "CLEANUP_NOT_APPROVED",
            ref,
        )
        items.append(
            {
                k: row[k]
                for k in ("row", "column", "width", "height", "fingerprint", "decision")
            }
        )
    return {
        "mode": "WITHDRAW",
        "confirmation": CONFIRMATION,
        "reviewInvocationId": ref,
        "reviewedAt": plan["verifiedAt"],
        "expectedProcessId": plan["processId"],
        "items": items,
        **{k: plan[k] for k in ("layout", "tabIndex", "tabCount", "modifier")},
    }, plan["ruleVersion"]


def confirm_result(report, inputs, version):
    ref = report["invocationId"]
    data = identity(report, "WITHDRAW", ref)
    require(
        report["ruleVersion"] == version
        and ref != inputs["reviewInvocationId"]
        and data["result"] == "VERIFIED"
        and data["processId"] == inputs["expectedProcessId"]
        and all(
            data[k] == inputs[k]
            for k in (
                "layout",
                "tabIndex",
                "tabCount",
                "modifier",
                "reviewInvocationId",
            )
        )
        and utc(data["verifiedAt"]) > utc(inputs["reviewedAt"])
        and number(data["verified"], 1, 8)
        and data["verified"] == len(data["items"]) == len(inputs["items"]),
        "CLEANUP_NOT_VERIFIED",
        ref,
    )
    used = set()
    for moved, approved in zip(data["items"], inputs["items"]):
        require(
            all(moved[k] == v for k, v in approved.items()), "CLEANUP_WRONG_ITEM", ref
        )
        claim(used, moved, 5, 12, bag=True)
    return {**data, "invocationId": ref, "ruleVersion": version}


def cleanup(request, *, run=stream.invoke, fetch=stream.result, now=None):
    require(isinstance(request, dict), "CLEANUP_REQUEST")
    if request.get("mode") == "REVIEW":
        fields(request, ["mode", "layout", "modifier", "expectedProcessId", "tabIndex"])
        require(
            request["layout"] in LAYOUTS
            and request["modifier"] in ("CTRL", "WIN_AS_CTRL")
            and number(request["expectedProcessId"])
            and number(request["tabIndex"], 1, 24),
            "CLEANUP_REQUEST",
        )
        report = run(ACTION, request)
        ref = report["invocationId"]
        plan = review(report, ref)
        require(
            plan["processId"] == request["expectedProcessId"]
            and all(plan[k] == request[k] for k in ("layout", "tabIndex", "modifier")),
            "CLEANUP_WRONG_PAGE",
            ref,
        )
        return plan
    inputs, version = prepare(request, fetch=fetch, now=now)
    return confirm_result(
        run(ACTION, inputs, expected_version=version), inputs, version
    )


def review_html(plan, *, example=False):
    """Render data without evaluating item names, notes or other game text."""
    view = {**plan, "example": example}
    encoded = json.dumps(view, ensure_ascii=False, separators=(",", ":"))
    encoded = (
        encoded.replace("&", "\\u0026").replace("<", "\\u003c").replace(">", "\\u003e")
    )
    template = (
        Path(__file__).with_name("cleanup_report.html").read_text(encoding="utf-8")
    )
    return template.replace("__REVIEW_DATA__", encoded)


def publish(plan):
    if "groups" not in plan:
        return plan
    folder = Path(tempfile.mkdtemp(prefix="poe2-cleanup-"))
    path = folder / "review.json"
    path.write_text(
        json.dumps(plan, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
    )
    page = folder / "review.html"
    page.write_text(review_html(plan), encoding="utf-8")
    return {**plan, "json_path": str(path), "html_path": str(page)}


if __name__ == "__main__":
    try:
        print(
            json.dumps(
                publish(cleanup(read_input(sys.stdin.buffer))), ensure_ascii=False
            )
        )
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (
        agent.ClientError,
        HTTPException,
        OSError,
        ValueError,
        KeyError,
        TypeError,
    ) as error:
        sys.exit(f"Cleanup handoff failed: {error}")
