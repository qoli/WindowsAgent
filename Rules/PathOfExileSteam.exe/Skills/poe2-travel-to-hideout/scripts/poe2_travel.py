"""One quote, one fresh check, at most one approved hideout request."""

import json
import re
import sqlite3
import sys
from urllib.parse import quote as quote_url

from poe2_evidence import StateError, fields, number, read_input, require
from poe2_trade import fetch, listing_id, positive, search_id, valid_league, valid_text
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


def dispatch(client, quote, approval):
    selected = quote["id"]
    referer = (
        "https://"
        + HOST
        + "/trade2/search/poe2/"
        + quote_url(quote["league"], safe="")
        + "/"
        + quote["searchId"]
    )
    outcome = {"id": selected, "approvalId": approval, "arrival": "UNVERIFIED"}
    try:
        response = client.travel(selected, approval, referer)
    except StateError as exc:
        # If no attempt was claimed, no bytes could have been sent.
        if not client.ledger.consumed(approval):
            raise
        status = exc.detail.get("httpStatus")
        rejected = status in (400, 401, 403, 404, 409, 410, 422, 429)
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
    if response.get("success") is True and "error" not in response:
        return {**outcome, "status": "ACKNOWLEDGED"}
    if response.get("success") is False or isinstance(response.get("error"), dict):
        return {**outcome, "status": "REJECTED", "error": {"code": "TRAVEL_REJECTED"}}
    return {**outcome, "status": "DELIVERY_UNKNOWN"}


def run(data):
    fields(data, ["mode", "quote"], ["approvalId"])
    quote = data["quote"]
    validate(quote)
    apply = data["mode"] == "APPLY"
    approval = data.get("approvalId")
    if apply:
        require(
            isinstance(approval, str) and re.fullmatch("[0-9a-f]{32}", approval),
            "APPROVAL_REQUIRED",
        )
    else:
        require(data["mode"] == "PREVIEW" and "approvalId" not in data)
    with trade_client() as client:
        if apply:
            require(not client.ledger.consumed(approval), "APPROVAL_CONSUMED")
            client.ledger.check("travel")
        report = fetch(
            client, quote["league"], quote["searchId"], [quote["id"]], for_travel=True
        )
        require(report["returned"] == 1, "LISTING_UNAVAILABLE")
        current = report["listings"][0]
        require(current.get("travelRef") == quote, "QUOTE_CHANGED")
        available = client.can_travel(quote["id"])
        if not apply:
            return {
                "status": "PREVIEW",
                "fetchedAt": report["fetchedAt"],
                "listing": current,
                "quota": client.quotas,
                "travelOffered": available,
                "dispatched": False,
            }
        require(available, "TRAVEL_UNAVAILABLE")
        return dispatch(client, quote, approval)


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
