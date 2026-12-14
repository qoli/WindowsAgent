"""Compose the optional planning step of the offline player-state CLI."""

import json
import sys

import poe2_player_state as profile
from poe2_evidence import StateError, read_input, require


def compose(request):
    require(isinstance(request, dict))
    inputs = request.copy()
    build = inputs.pop("build", None)
    state = profile.compose(inputs)
    if build is None:
        return state

    from poe2_build_progress import compare

    try:
        return {**state, "build": compare(state, build)}
    except (KeyError, TypeError, IndexError, AttributeError) as exc:
        raise StateError("MALFORMED_EVIDENCE") from exc


if __name__ == "__main__":
    try:
        print(json.dumps(compose(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
