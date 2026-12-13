"""Source checkout entry point for the bundled Companion client."""

import sys
from pathlib import Path

sys.path.insert(
    0,
    str(Path(__file__).resolve().parents[2] / ".agents/skills/use-windows-pc/scripts"),
)
from companion_client import Client  # noqa: E402

__all__ = ["Client"]

if __name__ == "__main__":
    import os

    wrapper = (
        Path(__file__).resolve().parents[2]
        / ".agents/skills/use-windows-pc/scripts/companion.sh"
    )
    os.execv(wrapper, [str(wrapper), *sys.argv[1:]])
