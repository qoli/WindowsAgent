"""Run the bundled read-only Companion client from a source checkout."""

import os
from pathlib import Path
import sys


if __name__ == "__main__":
    wrapper = (
        Path(__file__).resolve().parents[2]
        / ".agents/skills/use-windows-pc/scripts/companion.sh"
    )
    os.execv(wrapper, [str(wrapper), *sys.argv[1:]])
