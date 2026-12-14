#!/usr/bin/env bash
# Keep the operator entrypoint stable. The private PC identity belongs to the
# same resolver used by Capture, Windows Execution and SFTP.
set -euo pipefail
cd "$(dirname "$0")/.."
exec python3 scripts/deploy-windows-runtime.py "$@"
