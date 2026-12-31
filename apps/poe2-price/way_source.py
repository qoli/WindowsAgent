"""Public POE2WAY market snapshots. No browser, trade session or item text."""

from datetime import date, datetime, timezone
from contextlib import closing
from email.utils import parsedate_to_datetime
import gzip
from html.parser import HTMLParser
import http.client
import io
import json
import math
import re
import sqlite3
from threading import Lock
import time
from urllib.parse import urlencode
import urllib.error
import urllib.request

ORIGIN = "https://www.poe2way.com"
MAX_BYTES = 8 << 20
MAX_SECONDS = 9
STEP = 1.0
IMPACT_URL = ORIGIN + "/api/db-option-values?"


class WayError(Exception):
    """Stable codes only. HTTP errors and private paths stay out of journals."""


def require(ok, code="DATA"):
    if not ok:
        raise WayError(code)


def valid_number(n, limit=1e10):
    return type(n) in (int, float) and 0 < n < limit and math.isfinite(n)


def utc_day(now):
    return datetime.fromtimestamp(now, timezone.utc).date()


def as_day(s):
    require(isinstance(s, str) and re.fullmatch(r"\d{4}-\d\d-\d\d", s))
    try:
        return date.fromisoformat(s)
    except ValueError:
        raise WayError("DATA") from None


def check_source(doc, league, now, days):
    require(doc["league"] == league and valid_number(doc["exPerDiv"]))
    require(isinstance(doc["items"], list) and 0 < len(doc["items"]) <= 8000)
    if days:
        require(doc["windowDays"] == days)
        require(0 <= (utc_day(now) - as_day(doc["asOfDay"])).days <= 1, "STALE")
    else:
        # lastHour is the START of the most recent completed UTC hour.
        hour = datetime.fromisoformat(doc["lastHour"].replace("Z", "+00:00"))
        require(
            hour.tzinfo is not None
            and hour.minute == hour.second == hour.microsecond == 0
        )
        require(-60 <= now - (hour.timestamp() + 3600) <= 7200, "STALE")


class ExchangeTable(HTMLParser):
    """Only decode JSON literals for the public, server-rendered price table.

    A partial HTML table can contain just the first 32 results. The complete
    data and its selected league are delivered together in the same page.
    Never evaluate a script or accept an unresolved league reference.
    """

    def __init__(self):
        super().__init__()
        self.inside = False
        self.tables = []

    def handle_starttag(self, tag, attrs):
        self.inside = tag == "script" and not any(k == "src" for k, _ in attrs)

    def handle_endtag(self, tag):
        if tag == "script":
            self.inside = False

    def handle_data(self, text):
        if not self.inside or "priceEx" not in text or "exPerDiv" not in text:
            return
        start = text.find("[")
        if start < 0:
            return
        block, _ = json.JSONDecoder().raw_decode(text, start)
        if (
            not isinstance(block, list)
            or len(block) != 2
            or not isinstance(block[1], str)
        ):
            return
        data = block[1]
        if '"initial":{' not in data:
            return
        table, _ = json.JSONDecoder().raw_decode(
            data, data.index('"initial":{') + len('"initial":')
        )
        if (
            not isinstance(table, dict)
            or not {"items", "lastHour", "exPerDiv", "league"} <= table.keys()
        ):
            return
        selected = table["league"]
        if isinstance(selected, str):
            ref = re.fullmatch(r"\$([a-f0-9]+):props:league", selected)
            require(
                ref and data.startswith(ref[1] + ":") and data.count('"league":{') == 1
            )
            selected, _ = json.JSONDecoder().raw_decode(
                data, data.index('"league":{') + len('"league":')
            )
        require(isinstance(selected, dict) and selected.get("active") is True)
        require(selected.get("lastSeen") == table["lastHour"])
        items = [
            {k: row[k] for k in ("nameEn", "category", "priceEx", "volume24h")}
            for row in table["items"]
        ]
        self.tables.append(
            dict(
                league=selected["name"],
                lastHour=table["lastHour"],
                exPerDiv=table["exPerDiv"],
                items=items,
            )
        )


def exchange_doc(html):
    parser = ExchangeTable()
    parser.feed(html)
    parser.close()
    require(len(parser.tables) == 1)
    doc = parser.tables[0]
    # The table contains both expensive and inexpensive items, all in E.
    for name, expected in (("Divine Orb", doc["exPerDiv"]), ("Exalted Orb", 1)):
        values = [r["priceEx"] for r in doc["items"] if r["nameEn"] == name]
        require(values == [expected] and valid_number(values[0]))
    return doc


def market_url(league, section, variant, unique_key=""):
    if section == "impact":
        require(not unique_key and re.fullmatch("[a-z][a-z0-9-]{0,47}", variant))
        return IMPACT_URL + urlencode(dict(page=variant, locale="en", view="page"))
    if section == "exchange":
        return ORIGIN + "/market/browse?" + urlencode({"league": league, "lang": "en"})
    params = {"kind": section, "league": league}
    if section == "uniques":
        require(variant in ("standard", "corrupted"))
        params.update(variant=variant, days=7, minListings=3)
        if unique_key:
            params["optionsFor"] = unique_key
        else:
            params["options"] = 0
    else:
        require(
            section == "bases"
            and variant in ("normal", "exceptional_normal")
            and not unique_key
        )
        params.update(baseKind=variant, days=14, minListings=3)
    return ORIGIN + "/api/market/item-values?" + urlencode(params)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def remaining(stop, deadline):
    require(not stop.is_set(), "CANCELLED")
    left = deadline - time.monotonic()
    require(left > 0, "TIMEOUT")
    return left


def read_public(url, stop, deadline):
    html = url.startswith(ORIGIN + "/market/browse?")
    require(html or url.startswith((ORIGIN + "/api/market/item-values?", IMPACT_URL)))
    media = "text/html" if html else "application/json"
    ask = urllib.request.Request(
        url,
        headers={
            "Accept": media,
            "Accept-Encoding": "gzip",
            "User-Agent": "PoE2Price/1 (public market reference)",
        },
    )
    try:
        with urllib.request.build_opener(NoRedirect).open(
            ask, timeout=min(5, remaining(stop, deadline))
        ) as response:
            require(
                response.status == 200 and response.headers.get_content_type() == media
            )
            encoding = response.headers.get("Content-Encoding", "identity")
            require(encoding in ("identity", "gzip"))
            body = bytearray()
            while True:
                remaining(stop, deadline)
                chunk = response.read(65536)
                if not chunk:
                    break
                body.extend(chunk)
                require(len(body) <= MAX_BYTES)
            if encoding == "gzip":
                with gzip.GzipFile(fileobj=io.BytesIO(body)) as stream:
                    body = stream.read(MAX_BYTES + 1)
                    require(len(body) <= MAX_BYTES)
            remaining(stop, deadline)
            return exchange_doc(body.decode("utf-8")) if html else json.loads(body)
    except urllib.error.HTTPError as err:
        with err:
            if err.code == 429:
                retry = err.headers.get("Retry-After", "")
                if re.fullmatch("[0-9]{1,8}", retry):
                    delay = int(retry)
                else:
                    try:
                        stamp = parsedate_to_datetime(retry)
                        delay = (
                            math.ceil(stamp.timestamp() - time.time())
                            if stamp.tzinfo
                            else 300
                        )
                    except (TypeError, ValueError, OverflowError, OSError):
                        delay = 300
                raise RateLimited(delay) from None
            raise WayError("HTTP") from None
    except TimeoutError:
        raise WayError("TIMEOUT") from None
    except (OSError, http.client.HTTPException):
        raise WayError("NETWORK") from None


class RateLimited(WayError):
    def __init__(self, delay):
        self.delay = max(delay, 60)
        super().__init__("LIMIT")


class MarketData:
    """Shared public endpoint budget. Refresh only the requested league/table."""

    def __init__(self, root, league, fetch=read_public):
        self.path = root / "poe2way.sqlite3"
        require(not self.path.is_symlink(), "STORE")
        self.path.touch(mode=0o600, exist_ok=True)
        self.path.chmod(0o600)
        self.league = league
        self.fetch = fetch
        self.network = Lock()
        self.next_at = 0
        self.cooldown = 0
        db = sqlite3.connect(self.path, timeout=1)
        try:
            db.execute("""CREATE TABLE IF NOT EXISTS public_quotes(
                league TEXT NOT NULL, section TEXT NOT NULL, variant TEXT NOT NULL,
                item TEXT NOT NULL, fetched INTEGER NOT NULL, body BLOB NOT NULL,
                PRIMARY KEY(league,section,variant,item))""")
            with db:
                db.execute(
                    "DELETE FROM public_quotes WHERE fetched < ?",
                    (time.time() - 86400,),
                )
        finally:
            db.close()

    def _fetch(self, identity, stop, deadline):
        remaining(stop, deadline)
        require(time.monotonic() >= self.cooldown, "LIMIT")
        delay = max(0, self.next_at - time.monotonic())
        stop.wait(min(delay, remaining(stop, deadline)))
        remaining(stop, deadline)
        self.next_at = time.monotonic() + STEP
        try:
            doc = self.fetch(market_url(*identity), stop, deadline)
        except RateLimited as err:
            self.cooldown = time.monotonic() + err.delay
            raise
        remaining(stop, deadline)
        return doc

    @staticmethod
    def save(db, identity, fetched, doc):
        raw = json.dumps(
            doc, allow_nan=False, ensure_ascii=False, separators=(",", ":")
        ).encode()
        require(len(raw) <= MAX_BYTES)
        with db:
            db.execute(
                "INSERT OR REPLACE INTO public_quotes VALUES(?,?,?,?,?,?)",
                (*identity, fetched, raw),
            )

    def impact(self, page, stop, deadline):
        with closing(sqlite3.connect(self.path, timeout=0.15)) as db:
            return self.get(db, "impact", page, stop, deadline)

    def get(self, db, section, variant, stop, deadline, *, key="", asof=None):
        remaining(stop, deadline)
        identity = (self.league, section, variant, key)
        ttl = {"exchange": 3600, "impact": 21600}.get(section, 10800)

        def validate(doc, stamp):
            if section == "impact":
                from way_impact import check_table

                check_table(doc, variant, self.league, stamp)
            elif key:
                require(
                    doc.get("uniqueKey") == key and doc.get("tableDay") == asof, "STALE"
                )
            else:
                days = {"exchange": 0, "uniques": 7, "bases": 14}[section]
                check_source(doc, self.league, stamp, days)

        now = time.time()
        row = db.execute(
            "SELECT fetched,body FROM public_quotes WHERE league=? AND section=? AND variant=? AND item=?",
            identity,
        ).fetchone()
        if row and 0 <= now - row[0] < ttl:
            doc = json.loads(row[1])
            try:
                validate(doc, now)
                return doc, row[0], True
            except WayError as err:
                if str(err) != "STALE":
                    raise
        while not self.network.acquire(timeout=min(0.05, remaining(stop, deadline))):
            pass
        try:
            doc = self._fetch(identity, stop, deadline)
        finally:
            self.network.release()
        fetched = int(time.time())
        if key:
            require(
                doc["uniqueKey"] == key
                and isinstance(doc["options"], list)
                and len(doc["options"]) <= 2000
            )
            require(isinstance(doc["optionLabels"], dict))
            doc = dict(doc, tableDay=asof)
        validate(doc, fetched)
        self.save(db, identity, fetched, doc)
        return doc, fetched, False
