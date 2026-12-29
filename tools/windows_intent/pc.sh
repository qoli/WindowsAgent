#!/usr/bin/env bash
set -euo pipefail
case "${1:-}" in
  check-rule|stop-legacy|--help|-h) ;;
  *) source "$HOME/.agents/skills/use-windows-pc/scripts/resolve-pc.sh" ;;
esac
exec python3 -B "$(dirname "$0")/pc.py" "$@"
