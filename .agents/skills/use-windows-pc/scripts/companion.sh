#!/usr/bin/env bash
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
source "$root/resolve-pc.sh"
exec python3 "$root/companion_resident.py" "$@"
