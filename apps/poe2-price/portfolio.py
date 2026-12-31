"""Inspect the private price history and explicitly identified stash slots."""

import argparse
from contextlib import closing
import datetime as dt
import json
import os
import sys
from history import STATE
from ledger import ID, Ledger, open_readonly, stamp

# One row per observed set of contents, not a count of physical items.
CHECKS = """
SELECT p.*,l.times_checked,NULL AS tab,NULL AS slot
FROM latest_items l JOIN item_prices p ON p.check_id=l.check_id
"""
SLOTS = """
SELECT p.*,NULL AS times_checked,h.tab,h.slot
FROM stash_slots h JOIN item_prices p ON p.check_id=h.check_id AND p.league=h.league
"""
STATUSES = {
    "priced": "已報價",
    "cancelled": "已取消",
    "cached": "沿用快取",
    "no_quote": "無報價",
    "reference": "本次僅供參考",
    "pending": "等待回覆",
    "failed": "查詢失敗",
    "unsupported": "不支援",
    "copy_only": "僅有原文",
}
METHODS = {
    "poe.ninja Exchange": "交易所整疊",
    "official_sample_median": "掛單中位數",
    "Radar 參考價": "Radar 參考",
    "denomination": "依神聖石面額",
}


def inspect(
    db, league, *, stash=False, name="", rarity="", hours=None, source="", limit=30
):
    query = SLOTS if stash else CHECKS
    query += " WHERE p.league=?"
    values = [league]
    if source:
        query += " AND p.source=?"
        values.append(source)
    elif not stash:
        query += " AND p.source IN ('clipboard','memory')"
    if name:
        query += """ AND (instr(lower(p.name),lower(?)) OR instr(lower(p.base),lower(?))
                 OR instr(lower(p.item_class),lower(?)) OR EXISTS (
                 SELECT 1 FROM modifiers m WHERE m.check_id=p.check_id AND instr(lower(m.text),lower(?))))"""
        values.extend([name] * 4)
    if rarity:
        query += " AND p.rarity=?"
        values.append(rarity)
    if hours is not None:
        query += " AND p.observed_us>=?"
        values.append(int((dt.datetime.now().timestamp() - hours * 3600) * 1e6))
    query += " ORDER BY p.estimated_d DESC NULLS LAST,p.observed_us DESC,p.check_id"
    if limit is not None:
        query += " LIMIT ?"
        values.append(limit)
    return [dict(row) for row in db.execute(query, values)]


def totals(db, league):
    return [
        dict(row)
        for row in db.execute(
            "SELECT * FROM stash_totals WHERE league=? ORDER BY tab", (league,)
        )
    ]


def position(db, league, tab, slot, check, *, replace=False):
    """Only the operator can identify an actual position. Accept non-grid slots."""
    if any(
        not isinstance(s, str) or not s.isprintable() or not 1 <= len(s.strip()) <= 80
        for s in (tab, slot)
    ):
        raise ValueError("請指定有效的分頁名與格位")
    key = (league, tab.strip(), slot.strip())
    with db:
        db.execute("BEGIN IMMEDIATE")
        old = db.execute(
            "SELECT check_id FROM stash_slots WHERE league=? AND tab=? AND slot=?", key
        ).fetchone()
        if check is None:
            if not old:
                raise ValueError("該格位尚未登記")
            db.execute(
                "DELETE FROM stash_slots WHERE league=? AND tab=? AND slot=?", key
            )
            return
        if (
            not ID.fullmatch(check)
            or not db.execute(
                """SELECT 1 FROM snapshots WHERE league=? AND check_id=? AND item_key IS NOT NULL
               AND source IN ('clipboard','ocr','memory') AND name IS NOT NULL
               AND rarity IS NOT 'quest'
               AND (location IS NULL OR location='stash')""",
                (league, check),
            ).fetchone()
        ):
            raise ValueError("找不到符合聯盟和來源的物品快照")
        if old and old[0] != check and not replace:
            raise ValueError("格位已有登記，確認已換物品後才加 --replace")
        db.execute(
            """INSERT INTO stash_slots VALUES(?,?,?,?,?)
            ON CONFLICT(league,tab,slot) DO UPDATE SET check_id=excluded.check_id,
              assigned_at=excluded.assigned_at""",
            (*key, check, dt.datetime.now(dt.timezone.utc).isoformat()),
        )


def amount(n):
    if n is None:
        return "待估"
    if 0 < n < 0.000001:
        return "<0.000001 D"
    return f"{n:,.6f}".rstrip("0").rstrip(".") + " D"


def explain(row):
    method = METHODS.get(row["value_method"], "")
    status = STATUSES.get(row["outcome"], row["outcome"])
    fields = [method] if method else []
    if row["price_check"] and row["price_check"] != row["check_id"]:
        fields.append("採用最近有效報價")
    if row["outcome"] != "priced":
        fields.append(status)
    if row["provider"] and "放寬" in row["provider"]:
        fields.append("已放寬")
    if row["source"] == "ocr":
        fields.append("OCR")
    elif row["source"] == "memory":
        fields.append("手柄讀取")
    return " · ".join(fields)


def print_rows(rows, tabs, league, stash=False, show_ids=False):
    print(f"\n{league}     D 為神聖石")
    if tabs:
        print("\n已登記的倉庫分頁合計（不受搜尋條件影響）")
        for t in tabs:
            print(
                f"  {t['tab']}    {amount(t['estimated_d'])}    已估 {t['priced']} / {t['positions']} 格"
            )
    else:
        print("\n尚未登記倉庫位置，總值未知。")
    if not stash:
        print("查價紀錄按相同內容合併，可能含商店、背包和裝備。請勿加總當作庫存。")
    print("裝備比價最多取十筆掛單。僅供參考的樣本不納入估值。\n")
    if not rows:
        print("沒有符合條件的紀錄。")
    for r in rows:
        qty = f" × {r['quantity']}" if r["quantity"] and r["quantity"] > 1 else ""
        ident = r["name"] + (
            " · " + r["base"] if r["base"] and r["base"] != r["name"] else ""
        )
        where = f"{r['tab']} / {r['slot']}  " if stash else ""
        when = (
            stamp(r["display_at"] or r["observed_at"])
            .astimezone()
            .strftime("%m/%d %H:%M:%S")
        )
        print(f"{amount(r['estimated_d']):>14}   {where}{ident}{qty}")
        print(f"                 {when}    {explain(r)}")
        if r["conditions"]:
            print("                 " + r["conditions"])
        if show_ids:
            print("                 " + r["check_id"])


def main():
    os.umask(0o077)
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--name", default="", help="name, base, class or modifier")
    p.add_argument("--league")
    p.add_argument("--kind", default="", help="rarity, e.g. currency, rare, unique")
    sources = p.add_mutually_exclusive_group()
    for name in ("ocr", "memory", "clipboard"):
        sources.add_argument(
            "--" + name, action="store_const", const=name, dest="source"
        )
    p.add_argument(
        "--stash", action="store_true", help="only explicitly assigned slots"
    )
    p.add_argument("--limit", type=int, default=30)
    p.add_argument("--hours", type=int)
    p.add_argument("--ids", action="store_true")
    p.add_argument("--json", action="store_true")
    edit = p.add_mutually_exclusive_group()
    edit.add_argument("--assign", nargs=3, metavar=("TAB", "SLOT", "CHECK_ID"))
    edit.add_argument("--unassign", nargs=2, metavar=("TAB", "SLOT"))
    p.add_argument(
        "--replace",
        action="store_true",
        help="allow replacing an existing slot assignment",
    )
    args = p.parse_args()
    if (
        not 1 <= args.limit <= 10000
        or args.hours is not None
        and not 1 <= args.hours <= 100000
        or args.replace
        and not args.assign
    ):
        p.error("invalid limit, hours or replace flag")
    league = (
        args.league or json.loads((STATE / "connection.json").read_text())["league"]
    )
    if args.assign or args.unassign:
        with closing(Ledger(STATE)) as store:
            position(
                store.db,
                league,
                *(args.assign or [*args.unassign, None]),
                replace=args.replace,
            )
        args.stash = True
    with closing(open_readonly(STATE)) as db:
        db.execute("BEGIN")
        rows = inspect(
            db,
            league,
            stash=args.stash,
            name=args.name,
            rarity=args.kind,
            hours=args.hours,
            source=args.source or "",
            limit=args.limit,
        )
        tabs = totals(db, league)
    if args.json:
        print(
            json.dumps(
                {"league": league, "stashTotals": tabs, "rows": rows},
                ensure_ascii=False,
                indent=2,
            )
        )
    else:
        print_rows(rows, tabs, league, args.stash, args.ids)


if __name__ == "__main__":
    try:
        main()
    except ValueError as exc:
        sys.exit(str(exc))
