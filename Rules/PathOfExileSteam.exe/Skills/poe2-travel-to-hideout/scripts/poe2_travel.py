"""Consume one market travelRef for a single selected destination."""

import json
import sqlite3
import sys
from urllib.parse import quote as quote_url

from poe2_evidence import StateError, fields, number, read_input, require
from poe2_trade import (
    digest,
    listing_id,
    listing_key,
    positive,
    search_id,
    valid_league,
    valid_text,
)
from poe2_trade_client import HOST, trade_client


def validate(quote):
    fields(quote, ["league", "id", "searchId", "price", "fee", "fingerprint"])
    require(
        valid_league(quote["league"])
        and listing_id(quote["id"])
        and search_id(quote["searchId"])
        and listing_id(quote["fingerprint"])
    )
    price = quote["price"]
    fields(price, ["amount", "currency", "type"])
    require(
        positive(price["amount"])
        and valid_text(price["currency"], 128)
        and valid_text(price["type"], 32)
        and number(quote["fee"], 0)
    )


def dispatch(client, quote):
    selected = quote["id"]
    referer = (
        "https://"
        + HOST
        + "/trade2/search/poe2/"
        + quote_url(quote["league"], safe="")
        + "/"
        + quote["searchId"]
    )
    outcome = {"id": selected, "arrival": "UNVERIFIED"}
    ticket = client.take_hideout(digest([client.profile, quote]))
    try:
        response = client.travel(ticket, referer)
    except StateError as exc:
        status = exc.detail.get("httpStatus")
        rejected = status in (400, 401, 403, 404, 409, 410, 422, 429)
        if status == 404 and exc.detail.get("apiCode") == 1:
            # The trade UI invalidates this row. It does not prove a sale.
            exc.detail["listingInvalidated"] = True
            try:
                client.remember_hideouts(
                    [], [listing_key(client.profile, quote["league"], selected)]
                )
            except (OSError, sqlite3.Error, StateError):
                exc.detail["revocationError"] = "TRADE_STORE_UNAVAILABLE"
        if exc.detail.get("phase") == "continuation" and exc.detail["code"] in (
            "TRAVEL_EXPIRED",
            "TRADE_COOLDOWN",
        ):
            rejected = True
        return {
            **outcome,
            "status": "REJECTED" if rejected else "DELIVERY_UNKNOWN",
            "error": exc.detail,
        }
    except (OSError, sqlite3.Error):
        return {
            **outcome,
            "status": "DELIVERY_UNKNOWN",
            "error": {"code": "TRADE_STORE_UNAVAILABLE"},
        }
    if (
        response.get("success") is True
        and "error" not in response
        and "continue" not in response
    ):
        return {**outcome, "status": "ACKNOWLEDGED"}
    if (
        response.get("success") is False
        and "continue" in response
        and "error" not in response
    ):
        return {**outcome, "status": "REJECTED", "error": {"code": "TRAVEL_IN_DEMAND"}}
    if response.get("success") is False or isinstance(response.get("error"), dict):
        return {**outcome, "status": "REJECTED", "error": {"code": "TRAVEL_REJECTED"}}
    return {**outcome, "status": "DELIVERY_UNKNOWN"}


def run(quote):
    validate(quote)
    with trade_client(travel=True) as client:
        return dispatch(client, quote)


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
