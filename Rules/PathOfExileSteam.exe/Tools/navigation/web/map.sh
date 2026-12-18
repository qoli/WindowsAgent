#!/usr/bin/env bash
# A manual, bounded map session. No login item, daemon or Rule installation.
set -euo pipefail
umask 077
here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
root="$(git -C "$here" rev-parse --show-toplevel)"
nav="$(dirname "$here")"
state="${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/poe2/webatlas"
port=8799
mkdir -p -m 700 "$state"
cd "$root"
case "${1:-}" in
  build)
    go build -trimpath -o "$state/server.new" "$nav/web"
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -tags webatlas \
      -ldflags='-H=windowsgui -s -w' -o "$state/atlas.new.exe" "$nav"
    python3 scripts/verify-windows-pe-subsystem.py "$state/atlas.new.exe" --expect gui
    (
      cd "$here/ui"
      npm ci --ignore-scripts --no-fund --no-audit
      npm test
      npm run build
      mkdir -p "$state/ui/assets"
      cp dist/assets/* "$state/ui/assets/"
      cp dist/index.html "$state/ui/index.new"
      mv "$state/ui/index.new" "$state/ui/index.html"
    )
    mv "$state/server.new" "$state/server"
    mv "$state/atlas.new.exe" "$state/atlas.exe"
    ;;
  data)
    python3 "$here/campaign.py" "$state/public-cache" "$state/campaign.json"
    ;;
  serve)
    if [[ ! -e "$state/key" ]]; then
      python3 -c 'import secrets, sys; open(sys.argv[1], "xb").write(secrets.token_bytes(32))' "$state/key"
    fi
    exec "$state/server" -listen "0.0.0.0:$port" -ui "$state/ui" \
      -campaign "$state/campaign.json" -key "$state/key"
    ;;
  connect)
    skill="${WINDOWS_PC_SKILL:-$HOME/.agents/skills/use-windows-pc}"
    # shellcheck disable=SC1091
    source "$skill/scripts/resolve-pc.sh"
    shift
    exec python3 "$here/connect.py" "$state/atlas.exe" "$state/key" --port "$port" "$@"
    ;;
  status)
    python3 - "$port" <<'PY'
import json, sys, urllib.request
with urllib.request.urlopen(f"http://127.0.0.1:{sys.argv[1]}/api/state",timeout=4) as response:
    data=json.load(response)
print(json.dumps({k:data[k] for k in ("version","status","area","level","mode","player","at","segment") if k in data}))
PY
    ;;
  *)
    printf 'Usage: %s {build|data|serve|connect [--seconds 10..86400]|status}\n' "$0" >&2
    exit 2
    ;;
esac
