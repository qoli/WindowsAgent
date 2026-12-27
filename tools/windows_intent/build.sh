#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p .build
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags="-s -w -H=windowsgui" -o .build/windows-intent.exe ./cmd/windows-intent
python3 scripts/verify-windows-pe-subsystem.py .build/windows-intent.exe --expect gui
