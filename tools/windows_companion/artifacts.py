"""Private companion artifacts shared by the Mac clients."""

import fcntl
import hashlib
import io
import json
import os
import re
import tempfile
from contextlib import contextmanager
from pathlib import Path

from PIL import Image

ID = re.compile(r"[0-9a-f]{32}")
UUID = re.compile(r"[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}")


def require(test, code):
    if not test:
        raise ValueError(code)


def unique(pairs):
    result = dict(pairs)
    require(len(result) == len(pairs), "duplicate_key")
    return result


def decode(data):
    return json.loads(data, object_pairs_hook=unique)


def atomic(path, data):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        tmp = Path(f.name)
        try:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
            os.replace(tmp, path)
        finally:
            tmp.unlink(missing_ok=True)


def put(path, value):
    atomic(path, json.dumps(value, ensure_ascii=False, allow_nan=False).encode())


def get(path):
    return decode(path.read_bytes())


def verify(f, data):
    require(
        len(data) == f["bytes"] and hashlib.sha256(data).hexdigest() == f["sha256"],
        "digest_mismatch",
    )
    with Image.open(io.BytesIO(data), formats=["JPEG"]) as im:
        require(im.size == (f["width"], f["height"]), "dimensions_mismatch")
        im.load()


@contextmanager
def locked(root):
    with (root / "inbox.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield
