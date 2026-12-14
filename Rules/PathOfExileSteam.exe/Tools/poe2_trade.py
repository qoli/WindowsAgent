"""Read PoE2 market JSON. No browser, game input, redirects or retries."""

import hashlib
import json
import math
import re
from datetime import datetime, timezone
from urllib.parse import quote

from poe2_evidence import StateError, number, require
from poe2_trade_client import INVALID


def stamp():
    return (
        datetime.now(timezone.utc)
        .isoformat(timespec="milliseconds")
        .replace("+00:00", "Z")
    )


def valid_text(value, limit):
    return (
        isinstance(value, str)
        and 0 < len(value) <= limit
        and value == value.strip()
        and value.isprintable()
    )


def valid_league(value):
    return (
        valid_text(value, 96)
        and value not in (".", "..")
        and not re.search(r"[\\/?#%]", value)
    )


def listing_id(value):
    return isinstance(value, str) and re.fullmatch("[a-f0-9]{64}", value)


def search_id(value):
    return isinstance(value, str) and re.fullmatch("[A-Za-z0-9_-]{1,4096}", value)


def positive(value):
    return type(value) in (int, float) and 0 < value <= 1e12 and math.isfinite(value)


def digest(data):
    raw = json.dumps(data, sort_keys=True, separators=(",", ":"), allow_nan=False)
    return hashlib.sha256(raw.encode()).hexdigest()


def project_item(item):
    """Only game data. Exclude account, stash, note, chat and opaque fields."""
    out = {}
    for name in ("name", "typeLine", "baseType", "rarity"):
        value = item.get(name)
        if value:
            require(valid_text(value, 512), INVALID)
            out[name] = value
    require(out.get("typeLine"), INVALID)
    for name in ("ilvl", "stackSize"):
        if name in item:
            require(number(item[name], 0), INVALID)
            out[name] = item[name]
    for name in ("identified", "corrupted", "desecrated"):
        if name in item:
            require(type(item[name]) is bool, INVALID)
            out[name] = item[name]
    for key in ("properties", "requirements", "supportGemRequirements"):
        if key not in item:
            continue
        values = item[key]
        require(isinstance(values, list) and len(values) <= 64, INVALID)
        out[key] = []
        for entry in values:
            require(
                isinstance(entry, dict) and isinstance(entry.get("name"), str), INVALID
            )
            pairs = entry.get("values")
            require(
                isinstance(pairs, list)
                and all(
                    isinstance(pair, list) and pair and isinstance(pair[0], str)
                    for pair in pairs
                ),
                INVALID,
            )
            out[key].append({"name": entry["name"], "values": [p[0] for p in pairs]})
    for key in (
        "explicitMods",
        "implicitMods",
        "runeMods",
        "desecratedMods",
        "enchantMods",
        "fracturedMods",
        "craftedMods",
        "corruptedMods",
    ):
        if key not in item:
            continue
        mods = item[key]
        require(isinstance(mods, list) and len(mods) <= 64, INVALID)
        out[key] = []
        for mod in mods:
            if isinstance(mod, str):
                mod = {"description": mod}
            require(
                isinstance(mod, dict) and isinstance(mod.get("description"), str),
                INVALID,
            )
            # A desecrated roll may be inside explicitMods. Preserve its real domain.
            out[key].append(
                {
                    k: mod[k]
                    for k in ("description", "domain", "hash")
                    if isinstance(mod.get(k), str)
                }
            )
    metrics = item.get("extended")
    if isinstance(metrics, dict):
        out["metrics"] = {
            k: metrics[k]
            for k in ("dps", "pdps", "edps", "ar", "ev", "es")
            if positive(metrics.get(k))
        }
    return out


def project(row, league, query, profile):
    item, listing = row.get("item"), row.get("listing")
    require(isinstance(item, dict) and isinstance(listing, dict), INVALID)
    require(
        item.get("id") == row["id"]
        and item.get("realm") == "poe2"
        and item.get("league") == league,
        "MARKET_LISTING_MISMATCH",
    )
    indexed = listing.get("indexed")
    require(isinstance(indexed, str), INVALID)
    try:
        require(datetime.fromisoformat(indexed.replace("Z", "+00:00")).tzinfo, INVALID)
    except ValueError as exc:
        raise StateError(INVALID) from exc
    fee, price = listing.get("fee"), listing.get("price")
    require(fee is None or number(fee, 0), INVALID)
    if price is not None:
        require(
            isinstance(price, dict)
            and positive(price.get("amount"))
            and valid_text(price.get("currency"), 128)
            and valid_text(price.get("type"), 32),
            INVALID,
        )
        price = {k: price[k] for k in ("amount", "currency", "type")}
    result = {
        "id": row["id"],
        "indexed": indexed,
        "item": project_item(item),
        "price": price,
        "fee": fee,
    }
    account = listing.get("account")
    seller = account.get("name") if isinstance(account, dict) else None
    # A quote identifies the reviewed seller/item combination. Only a
    # signed-in client can establish current eligibility to travel.
    if price and fee is not None and valid_text(seller, 128):
        result["travelRef"] = {
            "league": league,
            "searchId": query,
            "id": row["id"],
            "price": price,
            "fee": fee,
            "fingerprint": digest(
                [profile, league, query, row["id"], seller, result["item"], price, fee]
            ),
        }
    return result


def fetch(client, league, query, ids, *, for_travel=False):
    require(valid_league(league) and search_id(query))
    require(
        isinstance(ids, list)
        and 1 <= len(ids) <= 10
        and all(listing_id(x) for x in ids)
        and len(ids) == len(set(ids))
    )
    path = "fetch/" + ",".join(ids) + "?query=" + quote(query, safe="") + "&realm=poe2"
    require(not for_travel or len(ids) == 1)
    rows = client.listings(path, ids[0] if for_travel else None).get("result")
    require(isinstance(rows, list) and len(rows) <= len(ids), INVALID)
    found = {}
    for row in rows:
        if row is None:
            continue
        require(
            isinstance(row, dict) and row.get("id") in ids and row["id"] not in found,
            INVALID,
        )
        found[row["id"]] = project(row, league, query, client.profile)
    missing = [x for x in ids if x not in found]
    report = {
        "source": "poe2.trade2.fetch",
        "fetchedAt": stamp(),
        "league": league,
        "searchId": query,
        "requested": len(ids),
        "returned": len(found),
        "coverage": "partial" if missing else "complete",
        "missingIds": missing,
        "listings": [found[x] for x in ids if x in found],
    }
    return report
