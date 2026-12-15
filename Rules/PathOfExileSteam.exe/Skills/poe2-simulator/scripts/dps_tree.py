"""Read the pinned GGG tree. Running this file installs a verified copy from stdin."""

import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile

VERSION = "1.0.0"
SHA256 = "765bcfa6f95d7361d8f0dbd820a38b32fe0a02ecf616bfbac75eba4b8e0f5966"
LIMIT = 6 * 1024 * 1024


class TreeError(Exception):
    pass


def cache_path():
    root = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache")
    path = root / "windowsagent" / "poe2" / "dps" / f"{VERSION}-{SHA256}.json"
    if not root.is_absolute() or path.resolve().is_relative_to(
        Path(__file__).resolve().parents[5]
    ):
        raise TreeError("DPS_INVALID_TREE_CACHE")
    return path


def verified(stream):
    raw = stream.read(LIMIT + 1)
    if hashlib.sha256(raw).hexdigest() != SHA256:
        raise TreeError("DPS_TREE_DIGEST_MISMATCH")
    return raw


def load():
    path = cache_path()
    if path.is_symlink():
        raise TreeError("DPS_INVALID_TREE_CACHE")
    try:
        with path.open("rb") as stream:
            return json.loads(verified(stream))["nodes"]
    except FileNotFoundError:
        return None


def install(stream):
    raw = verified(stream)
    path = cache_path()
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    output = tempfile.NamedTemporaryFile(dir=path.parent, delete=False)
    temp = Path(output.name)
    try:
        with output:
            output.write(raw)
        os.replace(temp, path)
    finally:
        temp.unlink(missing_ok=True)
    return {"version": VERSION, "sha256": SHA256}


if __name__ == "__main__":
    try:
        print(json.dumps(install(sys.stdin.buffer)))
    except (TreeError, OSError) as error:
        code = str(error) if isinstance(error, TreeError) else "DPS_TREE_CACHE_IO"
        print(json.dumps({"error": {"code": code}}), file=sys.stderr)
        sys.exit(1)
