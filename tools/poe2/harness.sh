#!/usr/bin/env bash
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
client="$root/../../.agents/skills/use-windows-pc/scripts"
case "$#:${1:-}" in
  1:player-state) script=poe2_player_state.py ;;
  1:currency) script=poe2_currency.py ;;
  1:snapshot) script=poe2_snapshot.py ;;
  1:cleanup) script=poe2_cleanup.py ;;
  *) echo 'Usage: harness.sh {player-state|currency|snapshot|cleanup} < request.json' >&2; exit 2 ;;
esac

# Use the same configured host and local certificate store as the PC Skill.
source "$client/resolve-pc.sh"
PYTHONPATH="$client" exec python3 "$root/$script"
