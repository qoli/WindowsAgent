#!/usr/bin/env bash
set -euo pipefail

source_dir="$(cd "$(dirname "$0")" && pwd)"
"${RETICLE_WINDOWS_CC:-x86_64-w64-mingw32-gcc}" -std=c11 -O3 -Wall -Wextra -Werror \
  -shared -static-libgcc -Wl,--no-insert-timestamp -s "$source_dir/reticle.c" \
  -o "$source_dir/windows-amd64/elite-reticle-track.dll"
