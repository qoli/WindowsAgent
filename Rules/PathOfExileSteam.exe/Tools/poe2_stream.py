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
TERMINAL = {"action.completed", "action.cancelled", "action.failed"}
LABELS = {
    "poe2/close-vendor": "CLOSE_VENDOR",
    "poe2/vendor-trade": "VENDOR_TRADE",
    "poe2/vendor-sale": "VENDOR_SALE",
    "poe2/locate-gems": "LOCATE_GEMS",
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
    "poe2/stash-withdraw": "STASH_WITHDRAW",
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
            and source["runtime"] == RUNTIME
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
        and report["runtime"] == RUNTIME,
        label + "_TERMINAL_MISMATCH",
        ref,
    )
    return report


def invoke(
    action,
    inputs,
    *,
    on_event=None,
    expected_version=None,
    reviewed_rule=None,
    map_refresh=False,
):
    label = LABELS[action]
    if action in ("poe2/withdraw-gems", "poe2/vendor-sale") and inputs.get("mode") == "APPLY":
        generation(expected_version)
    if action == "poe2/map-waypoints":
        require(map_refresh is True, "MAP_EXPLICIT_REFRESH_REQUIRED")
        generation(reviewed_rule)
    if action == "poe2/stash-sale" or (action == "poe2/stash-withdraw" and inputs.get("mode") == "WITHDRAW"):
        generation(reviewed_rule)
    client, origin = connection()
    expected = precondition(
        client,
        origin,
        expected_version if expected_version is not None else reviewed_rule,
    )
    payload = {"actionId": action, "inputs": inputs, "expectedRule": expected}
    with agent.request(
        client, "POST", origin + "/v1/actions/invoke", 20, action, payload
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
        and accepted["runtime"] == RUNTIME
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
    require(
        report["state"] == terminal["payload"]["state"]
        and report["ruleVersion"] == accepted["ruleVersion"]
        and report.get("output") == terminal["payload"].get("output"),
        label + "_TERMINAL_MISMATCH",
        ref,
    )
    if terminal["type"] != "action.completed" or report["state"] != "COMPLETED":
        raise agent.ClientError(
            f"{ref} {report['state']}: {report.get('error', 'no result')}"
        )
    return report
