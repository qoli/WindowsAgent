"""Mac price store. One append-only evidence stream and one snapshot per check."""

from __future__ import annotations
import datetime as dt
import hashlib
import json
import math
import re
import sqlite3
import unicodedata
from pathlib import Path

FILE = "prices.sqlite3"
SCHEMA = Path(__file__).with_name("schema.sql")
KEY = re.compile("[0-9a-f]{64}")
ID = re.compile("[0-9a-f]{32}")
CACHE_SECONDS = 48 * 3600


def stamp(s):
    if not isinstance(s, str) or not re.fullmatch(
        r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)", s
    ):
        raise ValueError("missing history timestamp")
    return dt.datetime.fromisoformat(
        re.sub(r"\.(\d+)", lambda m: "." + (m[1] + "000000")[:6], s).replace(
            "Z", "+00:00"
        )
    )


def micros(s):
    return round(stamp(s).timestamp() * 1_000_000)


def packed(value):
    return json.dumps(
        value,
        ensure_ascii=False,
        sort_keys=True,
        separators=(",", ":"),
        allow_nan=False,
    )


def clipboard_key(text):
    canonical = text.replace("\r\n", "\n").rstrip("\n")
    return hashlib.sha256(("clipboard\0" + canonical).encode("utf8")).hexdigest()


def positive(n):
    return type(n) in (float, int) and 0 < n < 1e15 and math.isfinite(n)


def describe(raw):
    # Backfill the few early copies without a corresponding received event.
    # Preserve the exact original in copies, even for unsupported categories.
    lines = [
        unicodedata.normalize("NFKC", s).strip()
        for s in raw.lstrip("\ufeff").splitlines()
    ]
    if len(lines) < 4 or "--------" not in lines:
        raise ValueError("missing item header")
    names = lines[2 : lines.index("--------")]
    if not names:
        raise ValueError("empty item name")
    r = lines[1].partition(":")[2].strip().lower()
    rarity = {
        "稀有": "rare",
        "魔法": "magic",
        "一般": "normal",
        "普通": "normal",
        "中": "normal",
        "任務": "quest",
        "傳奇": "unique",
        "通貨": "currency",
        "寶石": "gem",
    }.get(r, r)
    fields = dict(
        name=names[0],
        base=names[-1],
        item_class=lines[0].partition(":")[2].strip(),
        quantity=1,
        rarity=rarity,
        advanced=any(line.startswith("{") for line in lines),
        corrupted=any(line in ("已汙染", "已污染", "Corrupted") for line in lines),
        unidentified=any(line in ("未鑑定", "Unidentified") for line in lines),
    )
    mods = []
    kind = None
    for n, line in enumerate(lines[2:], start=2):
        if line == "--------":
            kind = None
            continue
        if line.startswith("{"):
            kind = line.strip("{} ").split(" ", 1)[0]
            continue
        if kind and line:
            mods.append((n, kind, line))
        for k, rx in (
            ("item_level", r"^(?:物品等級|Item Level):\s*(\d{1,3})"),
            ("quality", r"^(?:品質|Quality):\s*\+?(\d{1,3})%"),
            ("quantity", r"^(?:堆疊數量|Stack Size):\s*([0-9,]{1,10})\s*/"),
        ):
            if m := re.match(rx, line):
                value = int(m[1].replace(",", ""))
                if value > 0:
                    fields[k] = value
    return fields, mods


def open_readonly(root):
    db = sqlite3.connect(
        (root / FILE).resolve().as_uri() + "?mode=ro", uri=True, timeout=3
    )
    db.row_factory = sqlite3.Row
    db.execute("PRAGMA query_only=ON")
    return db


class Ledger:
    def __init__(self, root):
        path = root / FILE
        if path.is_symlink():
            raise ValueError("unexpected database symlink")
        path.touch(mode=0o600, exist_ok=True)
        path.chmod(0o600)
        db = self.db = sqlite3.connect(path, timeout=4)
        db.row_factory = sqlite3.Row
        db.execute("PRAGMA foreign_keys=ON")
        db.execute("PRAGMA busy_timeout=4000")
        db.execute("PRAGMA journal_mode=WAL")
        db.execute("PRAGMA synchronous=FULL")
        db.execute("PRAGMA trusted_schema=OFF")
        version = db.execute("PRAGMA user_version").fetchone()[0]
        if version == 6:
            return
        try:
            if version == 0:
                db.executescript(
                    "BEGIN IMMEDIATE;\n" + SCHEMA.read_text() + "\nCOMMIT;"
                )
            elif 1 <= version <= 5:
                self._upgrade(version)
            else:
                raise ValueError("unsupported price database version")
        except Exception:
            db.close()
            raise

    def _upgrade(self, version):
        # SQLite cannot widen a CHECK in place. Rebuild only its owning
        # table. Never rename the original parent while children reference
        # it. Keep every row and validate all foreign keys before commit.
        db = self.db
        schema = SCHEMA.read_text()
        definition, _, _ = schema.partition(";")
        target = definition.replace(
            "CREATE TABLE IF NOT EXISTS snapshots (", "CREATE TABLE snapshots_v6 ("
        )
        if target == definition:
            raise ValueError("missing snapshots definition")
        views = re.findall(r"^CREATE VIEW IF NOT EXISTS (\w+) AS", schema, re.M)
        drops = "".join(f"DROP VIEW IF EXISTS {name};\n" for name in reversed(views))
        before, after = "", ""
        if version == 1:
            # A cancelled check may have logged a late failed response.
            before = """
                UPDATE snapshots SET outcome='cancelled',reason=(
                   SELECT json_extract(payload,'$.details.reason') FROM records r
                   WHERE r.check_id=snapshots.check_id AND r.kind='cancelled'
                   ORDER BY r.at_us DESC LIMIT 1
                ) WHERE outcome='failed' AND display_at IS NULL AND EXISTS (
                   SELECT 1 FROM records r WHERE r.check_id=snapshots.check_id AND r.kind='cancelled'
                );
            """
        if version == 4:
            before = "ALTER TABLE reviewed_rounds RENAME TO reviewed_v4;"
            after = """
                INSERT INTO reviewed_rounds SELECT * FROM reviewed_v4;
                DROP TABLE reviewed_v4;
            """
        columns = [row[1] for row in db.execute("PRAGMA table_info(snapshots)")]
        if not columns or any(not re.fullmatch("[a-z_]+", c) for c in columns):
            raise ValueError("unexpected snapshots columns")
        names = ",".join(["rowid", *columns])
        db.execute("PRAGMA foreign_keys=OFF")
        try:
            with db:
                db.executescript(
                    "BEGIN IMMEDIATE;\n"
                    + drops
                    + before
                    + target
                    + ";\n"
                    + f"INSERT INTO snapshots_v6 ({names}) SELECT {names} FROM snapshots;\n"
                    + "DROP TABLE snapshots; ALTER TABLE snapshots_v6 RENAME TO snapshots;\n"
                    + schema
                    + after
                )
                if db.execute("PRAGMA foreign_key_check").fetchone():
                    raise ValueError("price history foreign key mismatch")
        finally:
            db.execute("PRAGMA foreign_keys=ON")

    def close(self):
        self.db.close()

    def scan_copy(self, row):
        """Archive one verified scanner copy without creating a price check."""
        raw = row["raw"]
        values = (
            row["id"],
            row["invocationId"],
            row["source"],
            row["outcome"],
            row["league"],
            row["copiedAt"],
            micros(row["copiedAt"]),
            clipboard_key(raw),
            raw,
        )
        with self.db:
            self.db.execute(
                """INSERT INTO scan_copies
                (event_id,invocation_id,source,outcome,league,copied_at,copied_us,item_key,raw_text)
                VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(event_id) DO NOTHING""",
                values,
            )
            stored = self.db.execute(
                "SELECT * FROM scan_copies WHERE event_id=?", (row["id"],)
            ).fetchone()
            if tuple(stored) != values:
                raise ValueError("snapshot copy ID collision")

    def ingest(self, row, mirrored=False):
        """The caller owns the transaction. Repeated transfers are idempotent."""
        db = self.db
        token = row["id"]
        check = row.get("checkId", token)
        at = row.get("copiedAt") or row["at"]
        us = micros(at)
        kind = row.get("event", "copy")
        data = packed(row)
        old = db.execute(
            "SELECT payload,mirrored FROM records WHERE event_id=?", (token,)
        ).fetchone()
        if old:
            if old["payload"] != data:
                raise ValueError("event ID collision")
            if mirrored and not old["mirrored"]:
                db.execute("UPDATE records SET mirrored=1 WHERE event_id=?", (token,))
            return not mirrored and not old["mirrored"]
        db.execute(
            """INSERT OR IGNORE INTO snapshots(check_id,league,source,observed_at,observed_us)
                      VALUES(?,?,?,?,?)""",
            (check, row["league"], row["source"], at, us),
        )
        current = db.execute(
            "SELECT league,source,item_key FROM snapshots WHERE check_id=?", (check,)
        ).fetchone()
        if not current or tuple(current)[:2] != (row["league"], row["source"]):
            raise ValueError("check identity changed")
        db.execute(
            "INSERT INTO records VALUES(?,?,?,?,?,?,?)",
            (token, check, kind, at, us, data, int(mirrored)),
        )
        db.execute(
            "UPDATE snapshots SET observed_at=?,observed_us=? WHERE check_id=? AND observed_us>?",
            (at, us, check, us),
        )
        if kind == "copy":
            raw = row["raw"]
            key = clipboard_key(raw)
            if current["item_key"] and current["item_key"] != key:
                raise ValueError("copy disagrees with item fingerprint")
            fields, mods = describe(raw)
            db.execute("INSERT INTO copies VALUES(?,?,?)", (check, at, raw))
            db.executemany(
                "INSERT INTO modifiers VALUES(?,?,?,?)", [(check, *v) for v in mods]
            )
            for column, value in fields.items():
                db.execute(
                    f"UPDATE snapshots SET {column}=coalesce({column},?) WHERE check_id=?",
                    (value, check),
                )
            db.execute(
                """UPDATE snapshots SET item_key=?,outcome=CASE WHEN outcome='pending'
                AND NOT EXISTS(SELECT 1 FROM records WHERE check_id=? AND kind='received') THEN 'copy_only' ELSE outcome END
                WHERE check_id=?""",
                (key, check, check),
            )
            return not mirrored
        d = row["details"]
        if kind == "received":
            key = d.get("itemKey")
            if key is not None and (not isinstance(key, str) or not KEY.fullmatch(key)):
                raise ValueError("invalid item key")
            if key and current["item_key"] and key != current["item_key"]:
                raise ValueError("item fingerprint disagrees with copy")
            db.execute(
                """UPDATE snapshots SET name=?,base=?,item_class=?,rarity=?,quantity=?,advanced=?,
             corrupted=?,unidentified=?,metrics_json=?,location=?,item_key=coalesce(item_key,?),
             outcome=CASE WHEN outcome='copy_only' THEN 'pending' ELSE outcome END WHERE check_id=?""",
                (
                    d.get("name"),
                    d.get("base"),
                    d.get("class"),
                    d.get("rarity"),
                    d.get("quantity"),
                    d.get("advanced"),
                    d.get("corrupted"),
                    d.get("unidentified"),
                    packed(d.get("metrics") or {}),
                    d.get("location") or None,
                    key,
                    check,
                ),
            )
            if row["source"] in ("ocr", "memory"):
                for n, line in enumerate(d.get("visibleStats") or []):
                    if isinstance(line, str) and len(line) < 128:
                        db.execute(
                            "INSERT OR IGNORE INTO modifiers VALUES(?,?,?,?)",
                            (check, n, row["source"], line),
                        )
        elif kind in ("ocrRequested", "copyTimeout", "memoryRequested"):
            # Old manual OCR rows used F7, including events with no trigger.
            trigger = "timeout"
            if kind == "memoryRequested":
                trigger = "F8-single"
            elif kind == "ocrRequested":
                trigger = "F8-double" if d.get("trigger") == "F8-double" else "F7"
            db.execute(
                "UPDATE snapshots SET trigger=? WHERE check_id=?",
                (trigger, check),
            )
        elif kind == "query":
            req = d.get("request") or {}
            db.execute(
                "INSERT INTO price_queries VALUES(?,?,?,?,?,?,?,?,?)",
                (
                    token,
                    check,
                    at,
                    d.get("provider", ""),
                    req.get("id"),
                    d.get("attempt"),
                    d.get("widened"),
                    d.get("conditions"),
                    packed(d),
                ),
            )
        elif kind == "response":
            self.response(row)
        elif kind in (
            "ocrMiss",
            "memoryMiss",
            "cancelled",
            "unsupported",
            "failure",
            "refreshFailed",
        ):
            status = {
                "ocrMiss": "ocr_miss",
                "memoryMiss": "memory_miss",
                "cancelled": "cancelled",
                "unsupported": "unsupported",
            }.get(kind, "failed")
            db.execute(
                """UPDATE snapshots SET reason=?,outcome=CASE WHEN display_at IS NULL THEN ? ELSE outcome END
                          WHERE check_id=? AND outcome<>'cancelled'""",
                (d.get("reason") or d.get("price") or kind, status, check),
            )
        elif kind == "display":
            # Keep old display outcomes stable on a JSONL replay. A v4+
            # reference has a displayed result but no valuation link.
            reference = (
                d.get("strategy") in ("affix-weights-v4", "affix-weights-v5")
                and d.get("smart") is True
                and d.get("notice") is True
                and not d.get("selectedRequestId")
                and isinstance(d.get("comparisonOnlyRequestId"), str)
                and ID.fullmatch(d["comparisonOnlyRequestId"])
            )
            way_reference = (
                d.get("wayReference") is True
                and d.get("notice") is True
                and not d.get("selectedRequestId")
                and isinstance(d.get("wayRequestId"), str)
                and ID.fullmatch(d["wayRequestId"])
            )
            tier_reference = (
                d.get("notice") is True
                and not d.get("selectedRequestId")
                and isinstance(d.get("tierReferenceId"), str)
                and ID.fullmatch(d["tierReferenceId"])
            )
            status = (
                "cached"
                if d.get("cachedFrom")
                else "reference"
                if reference or way_reference or tier_reference
                else "no_quote"
                if d.get("notice")
                else "priced"
            )
            db.execute(
                """UPDATE snapshots SET display_at=?,display_us=?,provider=?,title=?,price=?,conditions=?,
                reference=?,note=?,cached_from=?,response_id=NULL,unit_d=NULL,subtotal_d=NULL,rate_at=NULL,
                outcome=CASE WHEN outcome IN ('ocr_miss','memory_miss') THEN outcome ELSE ? END
                WHERE check_id=? AND (display_us IS NULL OR display_us<=?)""",
                (
                    at,
                    us,
                    d.get("provider"),
                    d.get("title"),
                    d.get("price"),
                    d.get("conditions"),
                    d.get("reference"),
                    d.get("note"),
                    d.get("cachedFrom") or None,
                    status,
                    check,
                    us,
                ),
            )
        if kind in ("display", "response"):
            self.link(check)
        return not mirrored

    def response(self, row):
        d = row["details"]
        token, check, at = row["id"], row["checkId"], row["at"]
        provider = d.get("provider", "")
        reviewed = provider == "official" and d.get("smart") is True
        reference_only = (
            reviewed or provider == "POE2WAY" or d.get("referenceOnly") is True
        )
        self.db.execute(
            "INSERT INTO responses VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)",
            (
                token,
                check,
                at,
                provider,
                d.get("requestId"),
                d.get("attempt"),
                d.get("total"),
                d.get("partial"),
                d.get("error"),
                None if reference_only else d.get("unitD"),
                None if reference_only else d.get("subtotalD"),
                None if reference_only else d.get("retrievedAt"),
                packed(d),
            ),
        )
        # Keep third-party snapshots for audit only. They cannot supply
        # official offers or alter the conversion rates of other items.
        if provider == "POE2WAY":
            return
        for n, offer in enumerate(d.get("offers") or []):
            code = offer.get("Currency", offer.get("currency"))
            amount = offer.get("Amount", offer.get("amount"))
            if (
                not positive(amount)
                or not isinstance(code, str)
                or not re.fullmatch("[a-z0-9-]{1,38}", code)
            ):
                raise ValueError("invalid offer")
            self.db.execute(
                "INSERT INTO offers VALUES(?,?,?,?)", (token, n, code, amount)
            )
        if d.get("rates") and d.get("ratesAt"):
            self.rates(row["league"], d["ratesAt"], d["rates"])
        if reviewed:
            self.reviewed(token, at, d)

    def reviewed(self, token, at, details):
        """Independently reproduce the display band in the observed currency epoch."""
        plan = details.get("planId")
        strategy = details.get("strategy", "")
        spread = strategy in (
            "buyer-v2",
            "affix-weights-v1",
            "affix-weights-v2",
            "affix-weights-v3",
            "affix-weights-v4",
            "affix-weights-v5",
        )
        offers = details.get("offers") or []
        projection = details.get("projection", {})
        comparison_only = details.get("comparisonOnly", False)
        sampled = details.get("sampledAt")
        reused = details.get("reused", False)
        if (
            not isinstance(plan, str)
            or not ID.fullmatch(plan)
            or not isinstance(offers, list)
            or len(offers) > (10 if spread else 5)
            or (not spread and strategy != "")
            or not isinstance(projection, dict)
            or type(comparison_only) is not bool
            or type(reused) is not bool
            or (
                sampled is not None
                and (type(sampled) is not int or not 0 < sampled < 10**10)
            )
            or (reused and not sampled)
        ):
            raise ValueError("invalid reviewed round")
        sampled_at = (
            dt.datetime.fromtimestamp(sampled, dt.timezone.utc).isoformat()
            if sampled
            else None
        )
        rates_at = details.get("ratesAt")
        rates = details.get("rates") or {}
        comparable, values, superior = 0, [], []
        native = {}
        for offer in offers:
            extra, repeat, better, unknown, different = (
                offer.get(k, offer.get(k[0].upper() + k[1:], False))
                for k in ("extra", "repeat", "better", "unknownSeller", "otherDomain")
            )
            if (
                not all(
                    type(b) is bool for b in (extra, repeat, better, unknown, different)
                )
                or (repeat or better or unknown or different)
                and not spread
                or better
                and (repeat or extra or unknown or different)
                or repeat
                and (extra or unknown or different)
                or different
                and extra
            ):
                raise ValueError("invalid sample flags")
            if extra or repeat or different:
                continue
            comparable += 1
            code = offer.get("Currency", offer.get("currency"))
            amount = offer.get("Amount", offer.get("amount"))
            rate = 1 if code == "divine" else rates.get(code) if rates_at else None
            if positive(rate):
                values.append(amount * rate)
                native.setdefault(code, []).append((amount, rate, better))
                if better:
                    superior.append(values[-1])
        band = (None, None, None)
        if (
            len(values) == comparable >= 5
            and sampled
            and not details.get("error")
            and details.get("partial") is False
            and details.get("total", 0) >= len(offers)
            and details.get("comparable") == comparable
        ):
            if spread:
                window, ranks = details.get("window"), details.get("ranks")
                if not (
                    type(window) is int
                    and 0 < window <= details["total"]
                    and isinstance(ranks, list)
                    and len(offers)
                    == len(ranks)
                    == min(10, window)
                    == min(10, details["total"])
                    and all(type(n) is int and 0 < n <= window for n in ranks)
                    and sorted(set(ranks)) == ranks
                ):
                    raise ValueError("invalid price sample ranks")
            if strategy in ("affix-weights-v3", "affix-weights-v4", "affix-weights-v5"):
                # Recompute from raw amounts and independently marked sellers,
                # never from the display or an aggregate converted cap.
                values = []
                for group in native.values():
                    better_asks = sorted(n for n, _, better in group if better)
                    cap = (
                        better_asks[2]
                        if len(group) >= 5 and len(better_asks) >= 3
                        else math.inf
                    )
                    values.extend(min(n, cap) * rate for n, rate, _ in group)
                ceiling = math.inf
            else:
                # Replaying an earlier journal must preserve its valuation.
                ceiling = sorted(superior)[1] if len(superior) >= 2 else math.inf
            values.sort()

            def quartile(q):
                i, remainder = divmod((len(values) - 1) * q, 4)
                return min(
                    ceiling, values[i] + (values[i + 1] - values[i]) * remainder / 4
                )

            if not (
                strategy in ("affix-weights-v4", "affix-weights-v5")
                and (
                    comparison_only
                    or projection.get("role") == "reference"
                    or projection.get("basis")
                    or projection.get("special")
                    or projection.get("possibleRune")
                )
            ):
                band = tuple(quartile(q) for q in (1, 2, 3))
        self.db.execute(
            "INSERT INTO reviewed_rounds VALUES(?,?,?,?,?,?,?,?,?,?,?)",
            (
                token,
                plan,
                sampled_at,
                sampled * 1000000 if sampled else None,
                int(reused),
                comparable,
                len(values),
                *band,
                rates_at,
            ),
        )

    def rates(self, league, at, rates):
        if not isinstance(rates, dict) or len(rates) > 256:
            raise ValueError("invalid table")
        for code, value in rates.items():
            if not re.fullmatch("[a-z0-9-]{1,48}", code) or not positive(value):
                raise ValueError("invalid conversion")
            self.db.execute(
                "INSERT OR IGNORE INTO exchange_rates VALUES(?,?,?,?,?,?)",
                (league, code, micros(at), at, value, "poe.ninja Exchange"),
            )

    def link(self, check):
        s = self.db.execute(
            "SELECT outcome,provider,display_at FROM snapshots WHERE check_id=?",
            (check,),
        ).fetchone()
        if s["outcome"] != "priced":
            return
        label = s["provider"] or ""
        display = self.db.execute(
            """SELECT payload FROM records WHERE check_id=? AND kind='display' AND at=?
               ORDER BY rowid DESC LIMIT 1""",
            (check, s["display_at"]),
        ).fetchone()
        details = json.loads(display[0])["details"] if display else {}
        if details.get("smart") or label.startswith(("智能比價", "詞綴比價")):
            wanted, plan = details.get("selectedRequestId"), details.get("planId")
            if not all(isinstance(x, str) and ID.fullmatch(x) for x in (wanted, plan)):
                return
            # A late reply may disqualify an earlier, already linked display.
            # price_cache also keys on outcome, so clearing the link alone
            # would leave the old amount visible in the stash.
            reference = self.db.execute(
                """SELECT 1 FROM responses p JOIN reviewed_rounds r ON r.response_id=p.event_id
                   WHERE p.check_id=? AND r.plan_id=? AND (
                       coalesce(json_extract(p.details_json,'$.projection.special'),'')<>''
                       OR json_extract(p.details_json,'$.projection.possibleRune')=1
                       OR (p.request_id=? AND json_extract(p.details_json,'$.projection.basis') IS NOT NULL))
                   LIMIT 1""",
                (check, plan, wanted),
            ).fetchone()
            if reference:
                self.db.execute(
                    "UPDATE snapshots SET outcome='reference',response_id=NULL WHERE check_id=?",
                    (check,),
                )
                return
            # The display may arrive before the chosen response. Never use a
            # later or merely successful round as a substitute during replay.
            matches = self.db.execute(
                """SELECT p.event_id FROM responses p JOIN reviewed_rounds a
                   ON a.response_id=p.event_id
                   WHERE p.check_id=? AND p.request_id=? AND a.plan_id=?
                   AND p.provider='official' AND coalesce(p.error,'')='' AND p.partial=0
                   AND json_extract(p.details_json,'$.projection.role') IS NOT 'reference'
                   AND coalesce(json_extract(p.details_json,'$.comparisonOnly'),0)=0
                   AND a.comparable>0 AND p.match_count>=a.comparable AND a.sampled_us IS NOT NULL""",
                (check, wanted, plan),
            ).fetchall()
            self.db.execute(
                "UPDATE snapshots SET response_id=? WHERE check_id=?",
                (matches[0][0] if len(matches) == 1 else None, check),
            )
            return
        actual = (
            "poe.ninja Exchange"
            if label.startswith("通貨交易所")
            else "Radar 參考價"
            if label.startswith("Radar")
            else "official"
        )
        chosen = self.db.execute(
            """SELECT p.* FROM responses p JOIN records r ON p.event_id=r.event_id
            WHERE p.check_id=? AND p.provider=? AND coalesce(p.error,'')=''
            ORDER BY coalesce(p.attempt,0) DESC,r.at_us DESC LIMIT 1""",
            (check, actual),
        ).fetchone()
        if chosen:
            self.db.execute(
                "UPDATE snapshots SET response_id=?,unit_d=?,subtotal_d=?,rate_at=? WHERE check_id=?",
                (
                    chosen["event_id"],
                    chosen["unit_d"],
                    chosen["subtotal_d"],
                    chosen["rate_at"],
                    check,
                ),
            )

    def cached(self, league, source, item_key, now_us, exclude):
        row = self.db.execute(
            """SELECT check_id,coalesce(a.sampled_at,s.display_at) display_at,title,price,conditions,reference,provider,display_us
             FROM snapshots s LEFT JOIN reviewed_rounds a ON a.response_id=s.response_id
             WHERE league=? AND source=? AND item_key=? AND outcome='priced'
             AND item_key IS NOT NULL AND check_id<>? AND display_us BETWEEN ? AND ?
             AND ((coalesce(provider,'') NOT LIKE '智能比價%' AND coalesce(provider,'') NOT LIKE '詞綴比價%') OR a.sampled_us BETWEEN ? AND ?)
             AND (coalesce(provider,'') NOT LIKE '詞綴比價%' OR EXISTS (
                 SELECT 1 FROM responses p WHERE p.event_id=s.response_id
                 AND json_extract(p.details_json,'$.strategy') IN ('affix-weights-v3','affix-weights-v4','affix-weights-v5')))
             AND coalesce(rarity,'')<>'quest' AND price IS NOT NULL AND title IS NOT NULL
             ORDER BY display_us DESC,observed_us DESC,check_id DESC LIMIT 1""",
            (
                league,
                source,
                item_key,
                exclude,
                now_us - CACHE_SECONDS * 1000000,
                now_us + 4000000,
                now_us - CACHE_SECONDS * 1000000,
                now_us + 4000000,
            ),
        ).fetchone()
        if not row:
            return {"hit": False}
        return dict(
            hit=True,
            checkId=row["check_id"],
            displayAt=row["display_at"],
            title=row["title"],
            price=row["price"],
            detail=row["conditions"] or "",
            reference=row["reference"] or "",
            provider=(row["provider"] or "").split("·")[0].strip(),
        )
