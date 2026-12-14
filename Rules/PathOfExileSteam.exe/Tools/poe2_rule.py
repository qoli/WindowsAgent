"""Bind dependent PoE2 calls to the generation that supplied their evidence."""

import re

import windowsagent_client as agent
from poe2_player_state import require

RULE = "PathOfExileSteam.exe"


def generation(record):
    value = record.get("generation") if isinstance(record, dict) else None
    require(
        isinstance(value, str) and re.fullmatch(r"[0-9a-f]{64}", value),
        "RULE_GENERATION_REQUIRED",
    )
    return value


def precondition(client, origin, reviewed=None):
    with agent.request(
        client, "GET", origin + "/v1/rules/" + RULE + "/status", 10, "Rule status"
    ) as response:
        status = agent.read_json(response, "Rule status")
    require(
        isinstance(status, dict)
        and status.get("ruleId") == RULE
        and status.get("schemaVersion") == 7
        and status.get("supportsExpectedRule") is True,
        "RULE_PRECONDITION_UNSUPPORTED",
    )
    installed = generation(status)
    expected = generation(reviewed) if reviewed is not None else installed
    require(installed == expected, "RULE_GENERATION_CONFLICT")
    # The installer may switch immediately after GET. Only the POST can
    # compare this generation with the actual execution snapshot.
    return {"id": RULE, "generation": expected}
