"""Read one verified WGC reference through the maintained capture helper."""

import re
import secrets
import subprocess
import sys
import tempfile
from datetime import datetime
from pathlib import Path

from .artifacts import decode, require, verify

ROOT = Path(__file__).resolve().parents[2]
CAPTURE = ROOT.parent / "gameGuide/tools/pc_screenshot/capture_go_agent.py"


def observation_ms(stamp):
    # WGC emits RFC3339Nano. Python 3.10 accepts only 3 or 6 fractional
    # digits, while Windows stamps often include 7 digits (100 ns).
    m = re.fullmatch(
        r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)", stamp
    )
    require(m, "invalid_observation_time")
    seconds = datetime.fromisoformat(m[1] + m[3].replace("Z", "+00:00"))
    return int(seconds.timestamp()) * 1000 + int(((m[2] or "") + "000")[:3])


def current_frame(root):
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        result = decode(
            subprocess.check_output(
                [
                    sys.executable,
                    str(CAPTURE),
                    "--json",
                    "--profile",
                    "native-jpeg",
                    "--output-dir",
                    tmp,
                ],
                timeout=30,
            )
        )
        path = Path(result["image_path"])
        require(
            path.parent.resolve() == Path(tmp).resolve()
            and not path.is_symlink()
            and result["profile"] == "native-jpeg"
            and result["format"] == "jpeg"
            and 0 < result["bytes"] <= 32 << 20,
            "unexpected_capture",
        )
        f = {k: result[k] for k in ("width", "height", "sha256", "bytes")}
        data = path.read_bytes()
        verify(f, data)
        stamp = result["foreground"]["observed_at"]
        f.update(
            id=secrets.token_hex(16),
            observedMs=observation_ms(stamp),
        )
        return (
            f,
            data,
            {
                "captureId": result["id"],
                "observedAt": stamp,
                "foreground": result["foreground"]["executable_name"],
            },
        )
