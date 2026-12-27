#!/usr/bin/env bash
set -euo pipefail
skill_root="$HOME/.agents/skills/use-windows-pc"
source "$skill_root/scripts/resolve-pc.sh"
exec python3 -B "$(dirname "$0")/pc.py" "$@"
