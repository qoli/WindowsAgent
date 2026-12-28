"""Shared PoE2 affix selection protocol. No game, model or market I/O."""

import json
import re
from itertools import combinations
from pathlib import Path


_RANGE = re.compile(r"\(\d+(?:\.\d+)?-\d+")
_PROMPTS = {"rare": "equipment", "magic": "equipment", "unique": "unique"}


def _text(value):
    if not isinstance(value, str) or not value.strip() or len(value) > 256:
        raise ValueError("expected one bounded item field")
    if not value.isprintable():
        raise ValueError("unexpected control character")
    return value


def prepare(*, slot, rarity, base, affixes, unique_name=None):
    """Receive parsed, identified, in-scope items only. Return messages and a local row map."""
    if rarity not in _PROMPTS or not 1 <= len(affixes) <= 32:
        raise ValueError("unsupported input")
    payload = {"部位": _text(slot), "稀有度": rarity, "基底": _text(base)}
    if rarity == "unique":
        payload["傳奇"] = _text(unique_name)
    candidates = []
    for index, pair in enumerate(affixes, 1):
        if not isinstance(pair, (tuple, list)) or len(pair) != 2:
            raise ValueError("expected a parsed modifier")
        kind, line = map(_text, pair)
        if rarity == "unique" and ("無法變動" in line or not _RANGE.search(line)):
            continue
        candidates.append((line, kind, index))
    candidates.sort()
    payload["詞綴"] = [
        [i, kind, line] for i, (line, kind, _) in enumerate(candidates, 1)
    ]
    row_map = tuple(index for _, _, index in candidates)
    if len(row_map) <= 3:
        # No need to rank for the three-slot budget. These are not approved filters.
        return [], row_map
    prompt = Path(__file__).with_name(_PROMPTS[rarity] + ".zh-Hant.txt")
    return [
        {"role": "system", "content": prompt.read_text(encoding="utf-8").strip()},
        {
            "role": "user",
            "content": json.dumps(payload, ensure_ascii=False, separators=(",", ":")),
        },
    ], row_map


def _unique_keys(pairs):
    if len(dict(pairs)) != len(pairs):
        raise ValueError("repeated output key")
    return dict(pairs)


def _object(content, keys):
    if not isinstance(content, str) or len(content) > 256:
        raise ValueError("invalid response")
    obj = json.loads(content, object_pairs_hook=_unique_keys)
    if not isinstance(obj, dict) or set(obj) != set(keys):
        raise ValueError("invalid selector shape")
    return obj


def selected_rows(content, row_map):
    """Validate an entire response, returning source rows, never prices, values or stat IDs."""
    if not 3 < len(row_map) <= 32:
        raise ValueError("no model request")
    obj = _object(content, "abc")
    chosen = []
    for position, key in enumerate("abc"):
        n = obj[key]
        if type(n) is not int or not 0 <= n <= len(row_map):
            raise ValueError("invalid candidate number")
        if n == 0:
            continue
        if len(chosen) != position or row_map[n - 1] in chosen:
            raise ValueError("non-trailing zero or duplicate candidate")
        chosen.append(row_map[n - 1])
    return tuple(chosen)


def _valid_rows(rows, size, limit=3):
    return (
        1 <= len(rows) <= limit
        and all(type(i) is int and 1 <= i <= size for i in rows)
        and len(set(rows)) == len(rows)
    )


def proposals(row_map, focus):
    """Generate local candidate sets, subject to independent review."""
    if not focus:
        return ()
    if not _valid_rows(focus, 32) or not set(focus).issubset(row_map):
        raise ValueError("invalid focus")
    options = [tuple(focus)]
    if len(focus) == 3:
        options.extend(combinations(focus, 2))
    if len(focus) >= 2:
        for i in row_map:
            if i not in focus:
                options.append((*focus[:2], i))
            if len(options) == 5:
                break
    return tuple(options)


def review(
    *, slot, rarity, base, affixes, focus, options, unique_name=None, buyer=False
):
    """Make one blind local comparison. The letter-to-row mapping stays with the caller."""
    if rarity not in _PROMPTS or not 1 <= len(affixes) <= 32:
        raise ValueError("unsupported item")
    limit = 4 if buyer else 3
    if not _valid_rows(focus, len(affixes), limit) or not 1 <= len(options) <= 5:
        raise ValueError("missing focus or candidates")
    descriptions = [
        re.sub(r"\([0-9.]+-[0-9.]+\)", "", _text(line)) for _, line in affixes
    ]
    by_text = {}
    for option in options:
        if not _valid_rows(option, len(affixes), limit):
            raise ValueError("invalid candidate")
        key = tuple(sorted(descriptions[i - 1] for i in option))
        if key in by_text or len(set(key)) != len(key):
            raise ValueError("ambiguous or duplicate combination")
        by_text[key] = tuple(sorted(option))
    groups = dict(zip("ABCDE", sorted(by_text)))
    mapping = {letter: by_text[group] for letter, group in groups.items()}
    data = {
        "部位": _text(slot),
        "稀有度": rarity,
        "基底": _text(base),
        "目標": sorted(descriptions),
        "候選重點": [descriptions[i - 1] for i in focus],
        "組合": groups,
    }
    prompt = Path(__file__).with_name("combinations.zh-Hant.txt")
    system = prompt.read_text(encoding="utf-8").strip()
    if buyer:
        system += (
            "\n候選重點由程式依部位整理。只審核組合的買家用途，不推測價格。"
            "攻擊武器的總DPS已合併點傷、物理傷和攻速。物理或元素DPS表示傷害流派，"
            "武器暴擊率和每秒攻擊次數是面板實值。DPS配相同流派輸出或面板暴擊率可獨立比較，"
            "不要為了湊數加入命中、屬性或偷取。防具可用防禦總值搭配生命、精魂、元素總抗或跑速。"
            "生命配護甲、閃避或能量護盾適合防具買家。兩種攻擊點傷適合箭袋或戒指買家。"
            "買家可能需要魔法裝備的詞綴作製作基礎。缺少互補作用的拼湊仍要拒絕。"
        )
        if any(len(option) == 1 for option in options):
            system += "有辨識度的單一核心條件也可比較，例如技能等級、跑速或精魂。"
            if slot == "珠寶" and rarity == "magic" and len(affixes) == 1:
                system += "這件魔法珠寶僅有一條已辨識詞綴。若對特定流派有用，可查同詞製作材料參考。"
    if rarity == "unique" and unique_name:
        data["傳奇"] = _text(unique_name)
        system += (
            "\n傳奇已限定為同名同底同污染，固定機制已相同。組合只列可變詞。"
            "有購買意義的單項擲值也可比較，尤其是唯一可變的核心詞。"
            "若有多條同類百分比能力值，必須全數保留。"
        )
    messages = [
        {"role": "system", "content": system},
        {
            "role": "user",
            "content": json.dumps(data, ensure_ascii=False, separators=(",", ":")),
        },
    ]
    schema = {
        "type": "object",
        "properties": {k: {"type": "integer", "enum": [0, 1]} for k in mapping},
        "required": list(mapping),
        "additionalProperties": False,
    }
    return messages, schema, mapping


def reviewed_rows(content, mapping):
    """Keep proposed subsets only. A veto, including an all-zero response, is binding."""
    obj = _object(content, mapping)
    if not all(type(v) is int and v in (0, 1) for v in obj.values()):
        raise ValueError("invalid review flag")
    return tuple(rows for letter, rows in mapping.items() if obj[letter])


def relaxation_chain(approved, *, anchors, steps):
    """Keep nested positive integer minima within one buyer use case.

    Caller provides validated source rows, lowest permissible anchor thresholds and
    candidate steps in desired order. Use separate calls for non-nested alternatives.
    """

    def checked(step):
        if not isinstance(step, dict) or not _valid_rows(step, 32):
            raise ValueError("missing or invalid rows")
        if not all(type(v) is int and v > 0 for v in step.values()):
            raise ValueError("expected positive integer minima")
        return tuple(sorted(step))

    checked(anchors)
    allowed = set()
    for rows in approved:
        if not _valid_rows(rows, 32):
            raise ValueError("invalid approval")
        allowed.add(tuple(sorted(rows)))
    chain = []
    for step in steps:
        if checked(step) not in allowed:
            continue
        if any(step.get(k, 0) < minimum for k, minimum in anchors.items()):
            continue
        if chain:
            prev = chain[-1]
            if step == prev or any(v > prev.get(k, 0) for k, v in step.items()):
                continue
        chain.append(step.copy())
    return chain
