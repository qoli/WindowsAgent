#!/usr/bin/env bash
set -euo pipefail
source "$HOME/.agents/skills/use-windows-pc/scripts/resolve-pc.sh"
exec python3 -B "$(dirname "$0")/client.py" "$@"
