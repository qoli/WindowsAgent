#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p .build
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags="-s -w -H=windowsgui" -o .build/windows-screen-osd.exe ./cmd/windows-screen-osd
python3 scripts/verify-windows-pe-subsystem.py .build/windows-screen-osd.exe --expect gui
