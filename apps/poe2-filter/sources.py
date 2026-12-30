"""Read public third-party data. No game process, login, official trade search or outbound player data."""

import html
import json
import re
import statistics
import time
from datetime import date, datetime, timezone

from market import CAT as C
from market import LEAGUE, positive, prices_and_uniques, public_bytes, require

WAY = "https://www.poe2way.com/market/bases"
MRW = "https://poe2.mrwproject.com/exceptional/"
SMITH = "https://exilesmith.com/en/prices/unique-"
BANDS = ("<75", "75-79", "80", "81", "82", "83+")
LEVELS = ("<75", "79", "80", "81", "82", "83+")


def day(ts):
    return datetime.fromtimestamp(ts, timezone.utc).date()


def get_text(url):
    return public_bytes(url).decode("utf-8-sig")


def clean(s):
    return html.unescape(re.sub(r"<[^>]*>", "", s)).strip()


def decode_way(source):
    # Only read the serialized public initial dataset. Never evaluate remote JavaScript.
    dec = json.JSONDecoder()
    pieces = []
    for hit in re.finditer(r"self\.__next_f\.push\(", source):
        data, _ = dec.raw_decode(source[hit.end() :])
        if isinstance(data, list) and len(data) > 1 and data[0] == 1 and type(data[1]) is str:
            pieces.append(data[1])
    text = "".join(pieces)
    for h in re.finditer(r'\{"league":"[^"]+","asOfDay":', text):
        data, _ = dec.raw_decode(text[h.start() :])
        if data.get("items") and data["league"] == LEAGUE:
            return data
    raise ValueError("POE2WAY data structure or league changed")


def trend(seq):
    if not isinstance(seq, list):
        return None
    nums = [v for v in seq if positive(v)]
    if len(nums) < 6:
        return None
    # Last three vs prior three observations. Observations are not necessarily consecutive days.
    old = statistics.median(nums[-6:-3])
    return round((statistics.median(nums[-3:]) / old - 1) * 100, 1)


def parse_way(d, now):
    require(
        d["league"] == LEAGUE and d["windowDays"] == 14 and positive(d["exPerDiv"]),
        "POE2WAY league or units",
    )
    at = date.fromisoformat(d["asOfDay"])
    require(0 <= (day(now) - at).days <= 2, "POE2WAY stale/future day")
    out = {}
    known = set(C["study"])
    require(len(d["items"]) >= 640, "POE2WAY truncated page")
    for r in d["items"]:
        require(r["baseKind"] == "normal", "not ordinary POE2WAY prices")
        name = r["nameEn"]
        if name not in known:
            continue
        require(name not in out, "duplicate POE2WAY name")
        out[name] = {}
        for k, q in r["bands"].items():
            require(k in BANDS, "unknown item level band")

            def stats(x):
                start = date.fromisoformat(x["priceFrom"])
                end = date.fromisoformat(x["latestDay"])
                require(0 <= (at - start).days < 14 and start <= end <= at, "POE2WAY date range")
                require(type(x["priceListings"]) is int and x["priceListings"] > 0, "POE2WAY count")
                vs = [x[a] for a in ["p10Ex", "p25Ex", "medianEx", "p75Ex"]]
                require(
                    all(positive(n) for n in vs) and vs == sorted(vs), "invalid POE2WAY quartile"
                )
                return dict(
                    p10=vs[0],
                    lo=vs[1],
                    ex=vs[2],
                    hi=vs[3],
                    n=x["priceListings"],
                    age=(at - start).days + 1,
                    end=end.isoformat(),
                )

            val = stats(q)
            parts = {}
            for v in q.get("variants") or []:
                ns = v["sockets"]
                require(
                    type(ns) is int and 0 <= ns <= C["proof"][name][1] and v["maxQuality"] == 20,
                    "exceptional item in normal set",
                )
                require(str(ns) not in parts, "duplicate ordinary variant")
                sub = stats(v)
                sub["change"] = trend(v.get("spark"))
                parts[str(ns)] = sub
            val["slots"] = parts
            out[name][k] = val
    require(len(out) >= 650 and sum(map(len, out.values())) >= 2300, "POE2WAY base count dropped")
    return dict(normal=out, asOf=at.isoformat(), wayFX=d["exPerDiv"])


def parse_mrw(source):
    body = html.unescape(source)
    require("League: " + LEAGUE + "<" in body, "MrW league mismatch")
    match = re.search(r"1 div = ([0-9.]+) ex", body)
    require(match and positive(float(match[1])), "MrW missing conversion")
    fx = float(match[1])
    out = {}
    known = set(C["study"])
    for m in re.finditer(r'<tr data-name="([^"]+)">(.*?)</tr>', source, re.S):
        b = html.unescape(m[1])
        if b not in known:
            continue
        cells = re.findall(r"<td\b([^>]*)>(.*?)</td>", m[2], re.S)
        require(len(cells) == 7, "MrW schema")

        def field(i):
            return re.search(r'data-v="([^"]+)"', cells[i][0])[1]

        typ, il = clean(cells[1][1]), clean(cells[2][1])
        require(il in ("79–81", "82+"), "MrW level bands changed")
        require(
            typ in ("21%+ quality", str(C["proof"][b][1] + 1) + " sockets"), "MrW slot mismatch"
        )
        key = ("q" if typ.startswith("21%") else "s") + il[:2]
        age = clean(cells[-1][1]).split()
        require(age[1] in ["min", "m", "h", "day", "days"], "MrW updated age format")
        hours = int(age[0]) * ({"min": 1 / 60, "m": 1 / 60, "h": 1, "day": 24, "days": 24}[age[1]])
        week = float(field(4)) if "%" in clean(cells[4][1]) else None
        price = float(field(3))
        n = int(field(5))
        require(positive(price) and n >= 1 and key not in out.get(b, {}), "MrW invalid market row")
        out.setdefault(b, {})[key] = dict(
            ex=price, n=n, hrs=hours, week=week, div=round(price / fx, 4)
        )
    require(len(out) >= 280 and sum(map(len, out.values())) >= 1070, "MrW truncated board")
    return dict(exceptional=out, mrwFX=fx)


def parse_scout(pages, now):
    flags = {}
    unique_count = 0
    known = set(C["unique"])
    for page in pages:
        require(LEAGUE + " · updated" in page and "poe2scout" in page, "wrong Scout league")
        text = page.replace('\\"', '"')
        start = text.rfind("[", 0, text.index('{"id":"u'))
        records, _ = json.JSONDecoder().raw_decode(text[start:])
        require(len(records) > 85, "Scout category incomplete")
        for x in records:
            b = x["base"]
            if b not in known or not x.get("days"):
                continue
            vals = [v for v in x.get("hist", []) if positive(v)]
            dt = date.fromisoformat(x["days"][-1])
            require(dt <= day(now), "future Scout sample")
            low = len(vals) >= 4 and max(vals) <= 1.1 and positive(x["price"]) and x["price"] <= 1
            flags.setdefault(b, []).append([x["name"], dt.isoformat(), low])
            unique_count += 1
    require(unique_count > 360, "Scout missing pages")
    return flags


def check_snapshot(m):
    require(m["league"] == LEAGUE and type(m["ts"]) is int, "wrong game league")
    require(0 <= m["ts"] - m["latest"] <= 86400, "stale or future Radar report")
    require(len(m["prices"]) >= 565 and len(m["uniques"]) >= 330, "market feed incomplete")
    require(m["prices"]["Divine Orb"][1] == 1, "currency scale")
    for n, (k, d, v) in m["prices"].items():
        require(positive(d) and (positive(v) or v == 0), "invalid exchange")
    require(0 <= (day(m["ts"]) - date.fromisoformat(m["asOf"])).days <= 2, "stale POE2WAY")
    require(len(m["normal"]) >= 650 and len(m["exceptional"]) >= 280, "missing base price data")
    require(
        all(
            positive(m["normal"][b]["82"]["ex"])
            for b in ["Ancestral Tiara", "Greatsword", "Gold Amulet", "Warmonger Bow"]
        ),
        "missing anchor price",
    )
    return m


def obtain(notify=None):
    now = int(time.time())
    if notify:
        notify("source", name="POE2WAY")
    w = parse_way(decode_way(get_text(WAY)), now)
    if notify:
        notify(
            "received", name="POE2WAY", count=sum(map(len, w["normal"].values())), unit="組基底行情"
        )
        notify("source", name="MrW")
    extra = parse_mrw(get_text(MRW))
    if notify:
        notify(
            "received",
            name="MrW",
            count=sum(map(len, extra["exceptional"].values())),
            unit="組洞數與品質行情",
        )
        notify("source", name="ExileSmith / PoE2Scout")
    scout = parse_scout([get_text(SMITH + k) for k in ("armour", "weapon", "accessory")], now)
    if notify:
        notify("received", name="ExileSmith / PoE2Scout", count=len(scout), unit="種交叉比對底材")
    return check_snapshot(dict(prices_and_uniques(notify=notify), scout=scout, **w, **extra))
