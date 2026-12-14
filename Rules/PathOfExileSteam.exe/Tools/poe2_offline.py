"""Match the current character before any optional local Build operation."""

import json
import sys

import poe2_player_state as profile
from poe2_evidence import StateError, read_input, require


def compose(request, command="player-state"):
    require(isinstance(request, dict))
    inputs = request.copy()
    if command == "build-progress":
        options = {k: inputs.pop(k) for k in ("op", "plan", "stageId") if k in inputs}
    else:
        require(command == "player-state", "INVALID_COMMAND")
        build = inputs.pop("build", None)
        if build is None:
            return profile.compose(inputs)
        require(build == "working-profile", "UNSUPPORTED_BUILD")
        options = {}
    state = profile.compose(inputs)
    from poe2_build_progress import run

    try:
        return {**state, "build": run(state, options)}
    except (KeyError, TypeError, IndexError, AttributeError) as exc:
        raise StateError("MALFORMED_EVIDENCE") from exc


if __name__ == "__main__":
    try:
        command = sys.argv[1] if len(sys.argv) > 1 else "player-state"
        result = compose(read_input(sys.stdin.buffer), command)
        print(json.dumps(result, ensure_ascii=False))
    except StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
