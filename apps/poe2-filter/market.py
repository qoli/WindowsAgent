"""Python standard library and system curl. Only public, same-league observations are accepted."""

import json
import math
import shutil
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parent
CAT = json.loads((ROOT / "catalog.json").read_text(encoding="utf8"))
LEAGUE = CAT["league"]


def require(ok, why):
    if not ok:
        raise ValueError(why)


def positive(x):
    return type(x) in (int, float) and math.isfinite(x) and x > 0


def public_bytes(url):
    curl = shutil.which("curl")
    require(curl, "System curl is required")
    result = subprocess.run(
        [
            curl,
            "-q",
            "--proto",
            "=https",
            "--silent",
            "--show-error",
            "--compressed",
            "--connect-timeout",
            "12",
            "--max-time",
            "95",
            "--max-filesize",
            "32000000",
            "--fail",
            "--location",
            "--max-redirs",
            "3",
            "--proto-redir",
            "=https",
            "--url",
            url,
        ],
        capture_output=True,
    )
    if result.returncode:
        raise RuntimeError(
            f"Public price download failed for {url}: {result.stderr.decode(errors='replace').strip()}"
        )
    require(0 < len(result.stdout) < 32_000_000, "unexpected public response size")
    return result.stdout
