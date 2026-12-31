"""UTF-8 spreadsheets and the release's machine-readable list of on-screen decisions."""

import csv
import io
from datetime import datetime, timezone

from market import CAT as C
from policy import FLOOR, HIGHLIGHT, PRICED, SPECIAL, signal
from sources import BANDS

NAMES = {
    "native": "依原有規則",
    "hide": "隱藏",
    "base": "顯示",
    "chance": "機會石白底保留",
    "exotic": "NS4 特殊底材保留",
    "exceptional": "NS4 特殊洞數保留",
}


def label(decision, value):
    text = NAMES[decision]
    if value is not None and value >= HIGHLIGHT:
        return text + "（金框）"
    return text


def decision_list(m):
    for name in C["study"]:
        kind, cap, drops, size = C["proof"][name]
        for tag in BANDS + SPECIAL:
            if tag in SPECIAL and not cap:
                continue
            d = m["normal" if tag in BANDS else "exceptional"].get(name, {}).get(tag)
            decisions = tuple(signal(name, tag, d, r) for r in PRICED)
            yield name, kind, tag, decisions, d


def price_csv(m):
    dest = io.StringIO(newline="")
    w = csv.writer(dest)
    w.writerow(
        [
            "底材",
            "BaseType",
            "類別",
            "物等",
            "條件",
            "基底參考掛價 E",
            f"白底 · {FLOOR}E 判斷",
            f"藍底 · {FLOOR}E 判斷（未計詞綴）",
            "樣本掛單數",
            "下四分位 E",
            "上四分位 E",
            "價格期間 天",
            "近七日變化（以 D 計）%",
            "掃描距今 小時",
            "資料來源",
            "來源日期 UTC",
        ]
    )
    for b, cls, k, decisions, q in decision_list(m):
        if not q:
            continue
        lev = k if k in BANDS else "79–81" if k.endswith("79") else "82+"
        cap = C["proof"][b][1]
        s = (
            ("常規 " + str(cap) + " 洞以內" if cap else "一般")
            if k in BANDS
            else "品質 21% 組（特殊規則優先）"
            if k[0] == "q"
            else str(cap + 1) + " 洞以上"
        )
        w.writerow(
            [
                C["translations"][b],
                b,
                cls,
                lev,
                s,
                q["ex"],
                *(label(which, q["ex"]) for which in decisions),
                q["n"],
                q.get("lo"),
                q.get("hi"),
                q.get("age"),
                q.get("week"),
                q.get("hrs"),
                "POE2WAY" if k in BANDS else "MrW",
                q.get("end") or datetime.fromtimestamp(m["ts"], timezone.utc).date().isoformat(),
            ]
        )
    return dest.getvalue().encode("utf-8-sig")
