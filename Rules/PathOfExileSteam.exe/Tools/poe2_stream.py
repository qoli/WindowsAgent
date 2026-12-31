"""One PoE2 stream per request. Bind every response to the watched invocation."""

import json
import os
import re
import sys
from http.client import HTTPException

import windowsagent_client as agent
from poe2_evidence import require
from poe2_rule import RULE, generation, precondition

RUNTIME = "windows-streaming-action-v1"
TERMINAL = {
    "action.completed": "COMPLETED",
    "action.cancelled": "CANCELLED",
    "action.failed": "FAILED",
}
SEQUENCE = "system/ephemeral-action-sequence"
SEQUENCE_RUNTIME = "windows-ephemeral-action-sequence-v1"


def runtime(action):
    return SEQUENCE_RUNTIME if action == SEQUENCE else RUNTIME


LABELS = {
    SEQUENCE: "MERCHANT_SEQUENCE",
    "poe2/merchant-route": "MERCHANT_ROUTE",
    "poe2/merchant-space": "MERCHANT_SPACE",
    "poe2/merchant-sell": "MERCHANT_SELL",
    "poe2/merchant-quick-place": "MERCHANT_QUICK_PLACE",
    "poe2/close-merchant": "CLOSE_MERCHANT",
    "poe2/cancel-merchant-editor": "CANCEL_MERCHANT_EDITOR",
    "poe2/close-vendor": "CLOSE_VENDOR",
    "poe2/vendor-trade": "VENDOR_TRADE",
    "poe2/merchant-review": "MERCHANT_REVIEW",
    "poe2/merchant-list": "MERCHANT_LIST",
    "poe2/vendor-sale": "VENDOR_SALE",
    "poe2/locate-gems": "LOCATE_GEMS",
    "poe2/withdraw-waystones": "WITHDRAW_WAYSTONES",
    "poe2/withdraw-socketable": "WITHDRAW_SOCKETABLE",
    "poe2/withdraw-gems": "WITHDRAW_GEMS",
    "poe2/check-item": "CHECK_ITEM",
    "poe2/ensure-keyboard-ui": "KEYBOARD_UI",
    "poe2/open-character": "OPEN_CHARACTER",
    "poe2/open-inventory": "OPEN_INVENTORY",
    "poe2/open-stash": "OPEN_STASH",
    "poe2/close-panel": "CLOSE_PANEL",
    "poe2/select-stash-tab": "SELECT_STASH_TAB",
    "poe2/select-stash-section": "SELECT_STASH_SECTION",
    "poe2/snapshot": "SNAPSHOT",
    "poe2/backpack-audit": "BACKPACK_AUDIT",
    "poe2/stash-sale": "STASH_SALE",
    "poe2/stash-sale-batch": "STASH_SALE_BATCH",
    "poe2/stash-withdraw-batch": "STASH_WITHDRAW_BATCH",
    "poe2/stash-withdraw": "STASH_WITHDRAW",
    "poe2/stash-organize": "STASH_ORGANIZE",
    "poe2/stash-swap": "STASH_SWAP",
    "poe2/map-waypoints": "MAP_WAYPOINTS",
}


def invocation_path(ref, label):
    require(
        isinstance(ref, str) and re.fullmatch(r"act_[a-zA-Z0-9_-]{1,80}", ref),
        label + "_ID",
    )
    return "/v1/action-invocations/" + ref


def watch(action, lines, ref, after, on_event=None):
    label = LABELS[action]
    terminal = previous = None
    for raw in lines:
        require(len(raw) <= 1 << 20, label + "_EVENT_SIZE", ref)
        event = json.loads(raw)
        source = event["source"]
        require(
            terminal is None
            and event["sessionId"]
            == event["correlationId"]
            == source["instanceId"]
            == ref
            and source["moduleId"] == action
            and source["runtime"] == runtime(action)
            and event["sequence"] > after
            and event["eventId"]
            and (
                event.get("causationId") == previous
                if previous
                else event["type"] == "action.started"
            ),
            label + "_WATCH_CHAIN",
            ref,
        )
        previous, after = event["eventId"], event["sequence"]
        if on_event:
            on_event(event, ref)
        if event["type"] in TERMINAL:
            terminal = event
    require(terminal is not None, label + "_MISSING_TERMINAL", ref)
    return terminal


def connection():
    origin = agent.normalize_base_url(os.environ["WINDOWS_AGENT_HTTP_ORIGIN"])
    client = agent.opener()
    agent.health(client, origin, 10)
    return client, origin


def result(action, ref, *, connected=None):
    label = LABELS[action]
    path = invocation_path(ref, label)
    client, origin = connected or connection()
    with agent.request(
        client, "GET", origin + path, 10, action + " result"
    ) as response:
        report = agent.read_json(response, action)
    require(
        report["invocationId"] == ref
        and report["ruleId"] == RULE
        and report["actionId"] == action
        and report["runtime"] == runtime(action),
        label + "_TERMINAL_MISMATCH",
        ref,
    )
    return report


def verify_terminal(action, ref, version, report, terminal):
    require(
        report["state"] == terminal["payload"]["state"] == TERMINAL[terminal["type"]]
        and report["ruleVersion"] == version
        and report.get("output") == terminal["payload"].get("output"),
        LABELS[action] + "_TERMINAL_MISMATCH",
        ref,
    )


def read_history(action, ref, cursor, version, on_event):
    """Read one already-terminal invocation from its original acceptance cursor."""
    label = LABELS[action]
    path = invocation_path(ref, label)
    require(type(cursor) is int and cursor >= 0, label + "_CURSOR", ref)
    client, origin = connection()
    report = result(action, ref, connected=(client, origin))
    require(
        report["ruleVersion"] == version and report["state"] in TERMINAL.values(),
        label + "_HISTORY_UNCONFIRMED",
        ref,
    )
    with agent.request(
        client, "GET", origin + path + "/events?after=" + str(cursor), 15, action + " history"
    ) as response:
        terminal = watch(action, response, ref, cursor, on_event)
    verify_terminal(action, ref, version, report, terminal)
    return report


def invoke(
    action,
    inputs,
    *,
    on_event=None,
    on_accepted=None,
    on_terminal=None,
    expected_version=None,
    reviewed_rule=None,
    map_refresh=False,
):
    label = LABELS[action]
    if action in ("poe2/withdraw-gems", "poe2/vendor-sale", "poe2/merchant-list") and inputs.get("mode") == "APPLY":
        generation(expected_version)
    if action == "poe2/map-waypoints":
        require(map_refresh is True, "MAP_EXPLICIT_REFRESH_REQUIRED")
        generation(reviewed_rule)
    if action in ("poe2/withdraw-waystones", "poe2/withdraw-socketable", "poe2/merchant-sell", "poe2/merchant-quick-place", SEQUENCE, "poe2/stash-sale", "poe2/stash-sale-batch", "poe2/stash-withdraw-batch", "poe2/stash-swap", "poe2/stash-organize") or (action == "poe2/stash-withdraw" and inputs.get("mode") == "WITHDRAW"):
        generation(reviewed_rule)
    client, origin = connection()
    expected = precondition(
        client,
        origin,
        expected_version if expected_version is not None else reviewed_rule,
    )
    payload = {"actionId": action, "inputs": inputs, "expectedRule": expected}
    route = "/v1/actions/invoke"
    if action == SEQUENCE:
        steps = inputs["steps"]
        require(1 <= len(steps) <= 20 and all(step["action"] == "poe2/merchant-sell" for step in steps), "MERCHANT_STEPS")
        route = "/v1/action-sequences/invoke"
        payload = dict(ruleId=RULE, expectedRule=expected, steps=steps)
    with agent.request(
        client, "POST", origin + route, 20, action, payload
    ) as response:
        require(response.status == 202, label + "_HTTP")
        accepted = agent.read_json(response, action)
        location = response.headers.get("Location")
    ref = accepted["invocationId"]
    path = invocation_path(ref, label)
    cursor = accepted["watch"]["afterCursor"]
    events = path + "/events?after=" + str(cursor)
    require(
        accepted["actionId"] == action
        and accepted["ruleId"] == RULE
        and accepted["runtime"] == runtime(action)
        and type(cursor) is int and cursor >= 0
        and location == path
        and accepted["watch"]["url"] == events
        and accepted["stop"] == {"method": "POST", "url": path + "/stop"},
        label + "_ACCEPTANCE",
        ref,
    )
    try:
        require(
            generation(accepted["ruleVersion"]) == expected["generation"]
            and (
                expected_version is None or accepted["ruleVersion"] == expected_version
            ),
            label + "_VERSION_CHANGED",
            ref,
        )
        if on_accepted is not None:
            on_accepted(ref, cursor, accepted["ruleVersion"])
        with agent.request(
            client, "GET", origin + events, 90, action + " watch"
        ) as response:
            terminal = watch(action, response, ref, cursor, on_event)
    except (KeyboardInterrupt, Exception):
        # A supervising callback can also cancel or time out while watching.
        # Never replay an input operation when the watch is interrupted.
        try:
            with agent.request(
                client, "POST", origin + path + "/stop", 10, "stop " + action
            ):
                pass
        except (HTTPException, OSError, agent.ClientError) as stop_error:
            print(
                f"Could not confirm cancellation of {ref}: {stop_error}",
                file=sys.stderr,
            )
        raise
    report = result(action, ref, connected=(client, origin))
    verify_terminal(action, ref, accepted["ruleVersion"], report, terminal)
    if on_terminal is not None:
        on_terminal(ref, report["state"])
    if terminal["type"] != "action.completed" or report["state"] != "COMPLETED":
        raise agent.ClientError(
            f"{ref} {report['state']}: {report.get('error', 'no result')}"
        )
    return report
