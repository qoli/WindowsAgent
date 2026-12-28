"""One browser-independent search or exact listing lookup for the PoE2 Harness."""

import json
import re
import sys
from urllib.parse import quote

from poe2_evidence import StateError, fields, number, read_input, require
from poe2_trade import (
    fetch,
    listing_id,
    search_id,
    stamp,
    valid_league,
    valid_text,
)
from poe2_trade_client import HOST, INVALID, status, trade_client

GROUPS = {
    "type_filters": "category rarity ilvl quality",
    "equipment_filters": "damage aps crit dps pdps edps reload_time ar ev es ward block spirit rune_sockets total_augment_sockets",
    "req_filters": "lvl str dex int",
    "misc_filters": "gem_level gem_sockets area_level stack_size corrupted identified",
    "trade_filters": "price indexed",
}


def bounds(value, option=False):
    fields(value, [], ["min", "max", "option"] if option else ["min", "max"])
    if "option" in value:
        require(
            isinstance(value["option"], str)
            and re.fullmatch("[a-z0-9_.-]{1,64}", value["option"])
        )
    limits = [value[k] for k in ("min", "max") if value.get(k) is not None]
    require(limits or "option" in value)
    require(all(type(v) in (float, int) and -1e9 <= v <= 1e9 for v in limits))
    require(len(limits) < 2 or limits[0] <= limits[1])


def validate(query):
    fields(query, ["status"], ["term", "name", "type", "stats", "filters"])
    require(query["status"] == {"option": "securable"}, "INSTANT_BUYOUT_REQUIRED")
    require("term" not in query or not ({"name", "type"} & query.keys()))
    selectors = {"term", "name", "type"} & query.keys()
    for key in selectors:
        require(valid_text(query[key], 128))
    stats = query.get("stats", [])
    require(isinstance(stats, list) and len(stats) <= 4)
    count = 0
    for group in stats:
        fields(group, ["type", "filters"], ["disabled", "value"])
        require(
            group["type"] in ("and", "count") and group.get("disabled", False) is False
        )
        require(isinstance(group["filters"], list))
        if group["type"] == "count":
            value = group.get("value")
            fields(value, ["min"], ["max"])
            require(number(value["min"], 1, len(group["filters"])))
            if "max" in value:
                require(number(value["max"], value["min"], len(group["filters"])))
        else:
            require("value" not in group)
        for stat in group["filters"]:
            fields(stat, ["id"], ["value", "disabled"])
            require(
                stat.get("disabled", False) is False
                and isinstance(stat["id"], str)
                and re.fullmatch(r"[a-z]+\.[A-Za-z0-9_.|-]{1,128}", stat["id"])
            )
            if "value" in stat:
                bounds(stat["value"])
            count += 1
            require(count <= 20)
    groups = query.get("filters", {})
    fields(groups, [], GROUPS)
    for key, group in groups.items():
        fields(group, ["filters"], ["disabled"])
        require(group.get("disabled", False) is False)
        fields(group["filters"], [], GROUPS[key].split())
        for name, value in group["filters"].items():
            if name in ("category", "rarity", "indexed", "corrupted", "identified"):
                fields(value, ["option"])
            bounds(
                value,
                name
                in (
                    "category",
                    "rarity",
                    "indexed",
                    "corrupted",
                    "identified",
                    "price",
                ),
            )
    require(
        selectors
        or count
        or groups.get("type_filters", {}).get("filters", {}).get("category")
        or groups.get("equipment_filters", {}).get("filters"),
        "MARKET_FILTER_REQUIRED",
    )


def run(data):
    if data == {"mode": "STATUS"}:
        return status()
    require(isinstance(data, dict) and valid_league(data.get("league")))
    league = data["league"]
    if "id" in data or "searchId" in data:
        fields(data, ["league", "searchId", "id"])
        require(search_id(data["searchId"]) and listing_id(data["id"]))
        with trade_client() as client:
            report = fetch(client, league, data["searchId"], [data["id"]])
            return {**report, "quota": client.quotas}
    fields(data, ["league", "query"], ["sort", "limit", "sample"])
    validate(data["query"])
    sort, limit = data.get("sort", {"price": "asc"}), data.get("limit", 10)
    require(sort in ({"price": "asc"}, {"price": "desc"}) and number(limit, 1, 10))
    spread = "sample" in data
    if spread:
        require(data["sample"] == "spread" and sort == {"price": "asc"} and limit == 10)
    with trade_client() as client:
        report = search(client, league, data["query"], sort, limit, spread=spread)
        return {**report, "quota": client.quotas}


def search(client, league, query, sort, limit, *, spread=False):
    path = "search/poe2/" + quote(league, safe="")
    payload = {"query": query, "sort": sort}
    result = client.search(path, payload)
    searched = stamp()
    key, total, ids = result.get("id"), result.get("total"), result.get("result")
    require(
        search_id(key)
        and number(total, 0)
        and isinstance(ids, list)
        and len(ids) <= total
        and bool(total) == bool(ids)
        and all(listing_id(x) for x in ids)
        and len(set(ids)) == len(ids),
        INVALID,
    )
    # Spread within the returned window, which can be smaller than total.
    if spread:
        size = len(ids)
        positions = list(range(size)) if size <= 10 else [
            0, 1, *(1 + round((size - 2) * i / 8) for i in range(1, 9))
        ]
        ids = [ids[i] for i in positions]
    if ids:
        try:
            report = fetch(client, league, key, ids[:limit], group_sellers=spread)
        except StateError as error:
            error.detail["completedSearch"] = {
                "searchedAt": searched,
                "total": total,
                "requested": len(ids[:limit]),
                "quota": client.quotas["search"],
            }
            raise
    else:
        report = {
            "source": "poe2.trade2.search",
            "league": league,
            "searchId": key,
            "requested": 0,
            "returned": 0,
            "coverage": "complete",
            "missingIds": [],
            "goneIds": [],
            "listings": [],
        }
    if spread:
        report["sample"] = {"mode": "spread", "window": size, "ranks": [i + 1 for i in positions]}
    return {
        **report,
        **payload,
        "searchedAt": searched,
        "total": total,
        "searchUrl": "https://" + HOST + "/trade2/" + path + "/" + key,
    }


if __name__ == "__main__":
    try:
        print(
            json.dumps(
                run(read_input(sys.stdin.buffer)), ensure_ascii=False, allow_nan=False
            )
        )
    except StateError as exc:
        raise SystemExit(json.dumps({"error": exc.detail})) from None
