"""Shared location for PoE2 settings and persistent state."""

import os
from pathlib import Path

from poe2_evidence import require


def state_root():
    base = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state")
    root = base / "windowsagent/poe2"
    require(
        root.is_absolute()
        and not root.is_symlink()
        and not root.resolve().is_relative_to(Path(__file__).resolve().parents[3]),
        "PRIVATE_PROFILE_REQUIRED",
    )
    return root


def config_dir():
    path = state_root() / "config"
    require(not path.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    return path
