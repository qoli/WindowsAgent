"""Shared strict JSON, time and evidence checks for local PoE2 callers."""

import json
import re
from datetime import datetime, timezone


class StateError(Exception):
    def __init__(self, code, invocation=None):
        self.detail = {"code": code}
        if invocation:
            self.detail["invocationId"] = invocation
        super().__init__(code)


def require(condition, code="INVALID_STATE_INPUT", invocation=None):
    if not condition:
        raise StateError(code, invocation)


def fields(data, required, optional=()):
    require(
        isinstance(data, dict)
        and set(required) <= data.keys() <= set(required) | set(optional)
    )


def number(x, minimum=1, maximum=2**32 - 1):
    return type(x) is int and minimum <= x <= maximum


def read_input(stream, *, limit=2**21):
    def unique(pairs):
        data = dict(pairs)
        require(len(data) == len(pairs), "DUPLICATE_FIELD")
        return data

    raw = stream.read(limit + 1)
    require(len(raw) <= limit, "STATE_INPUT_TOO_LARGE")
    try:
        return json.loads(raw, object_pairs_hook=unique)
    except (ValueError, RecursionError) as exc:
        raise StateError("INVALID_STATE_INPUT") from exc


def utc(value):
    require(
        isinstance(value, str)
        and re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z", value),
        "INVALID_TIMESTAMP",
    )
    # Python 3.10 accepts exactly three or six fractional digits.
    try:
        return datetime.fromisoformat(
            value[:19] + "." + (value[20:-1] + "000000")[:6]
        ).replace(tzinfo=timezone.utc)
    except ValueError as exc:
        raise StateError("INVALID_TIMESTAMP") from exc


def age(start, end, now, max_age):
    require(
        start <= end and (now - end).total_seconds() >= -2, "EVIDENCE_TIME_MISMATCH"
    )
    return "recent" if (now - start).total_seconds() <= max_age else "stale"


def item_coverage(stash):
    """Count copied descriptions separately from page and footprint coverage."""
    pages = []
    for tab in stash["tabs"]:
        if tab.get("items") is None:
            continue
        items = tab["items"]
        detailed = sum(
            isinstance(item.get("sections"), list)
            and bool(item.get("fingerprint"))
            for item in items
        )
        pages.append({
            "index": tab["index"],
            "identified": len(items),
            "detailed": detailed,
            "headerOnly": len(items) - detailed,
            "result": tab["result"],
        })
    return pages
