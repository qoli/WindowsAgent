"""Explicit, private bookmarks. A search never creates a directory or a file."""

import json
import os
import tempfile
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path

from poe2_build_sources import identity, label
from poe2_evidence import StateError, fields, read_input, require, utc

ROOT = Path(__file__).resolve().parents[5]


def location():
    raw = os.environ.get("POE2_BUILD_HOME")
    require(raw, "COLLECTION_NOT_CONFIGURED")
    directory = Path(raw)
    require(
        directory.is_absolute()
        and directory.is_dir()
        and not directory.is_symlink()
        and not directory.resolve().is_relative_to(ROOT),
        "PRIVATE_DIRECTORY_REQUIRED",
    )
    if os.name == "posix":
        mode = directory.stat()
        require(
            mode.st_uid == os.getuid() and not mode.st_mode & 0o077,
            "PRIVATE_DIRECTORY_REQUIRED",
        )
    path = directory.resolve() / "poe2-builds-v1.json"
    require(
        not path.is_symlink() and (not path.exists() or path.is_file()),
        "INVALID_COLLECTION",
    )
    return path


def read_collection(path, validate):
    if not path.exists():
        return {"version": 1, "following": None, "bookmarks": {}}
    try:
        with path.open("rb") as stream:
            data = read_input(stream)
        fields(data, ["version", "following", "bookmarks"])
        rows = data["bookmarks"]
        require(
            type(data["version"]) is int
            and data["version"] == 1
            and isinstance(rows, dict)
            and len(rows) <= 250
        )
        for key, row in rows.items():
            fields(row, ["entry", "savedAt", "archived"], ["note"])
            validate(row["entry"], private=True)
            require(key == identity(row["entry"]) and type(row["archived"]) is bool)
            utc(row["savedAt"])
            if "note" in row:
                label(row["note"], 300)
        active = data["following"]
        require(
            active is None
            or (
                isinstance(active, str)
                and active in rows
                and not rows[active]["archived"]
            )
        )
        return data
    except StateError as exc:
        raise StateError("INVALID_COLLECTION") from exc


@contextmanager
def locked(path):
    """Serialize edits to the bookmarks and any plans referencing them."""
    lock = path.with_suffix(".lock")
    try:
        lock.mkdir(mode=0o700)
    except FileExistsError as exc:
        raise StateError("COLLECTION_BUSY") from exc
    try:
        yield
    finally:
        lock.rmdir()


def publish(path, data, size_error):
    raw = json.dumps(data, ensure_ascii=False).encode()
    require(len(raw) <= 2**21, size_error)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        tmp = Path(f.name)
        try:
            f.write(raw)
            f.flush()
            os.fsync(f.fileno())
            f.close()
            tmp.replace(path)
        finally:
            tmp.unlink(missing_ok=True)


def update(request, validate):
    """Serialize writers and publish the full, validated collection atomically."""
    op = request["op"]
    if op == "save":
        fields(request, ["op", "entry"], ["note"])
        entry = request["entry"]
        validate(entry, private=True)
        key = identity(entry)
    else:
        fields(request, ["op", "id"])
        key = label(request["id"])
    path = location()
    with locked(path):
        data = read_collection(path, validate)
        rows = data["bookmarks"]
        if op == "save":
            require(key not in rows, "ALREADY_SAVED")
            require(len(rows) < 250, "COLLECTION_FULL")
            now = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
            rows[key] = {"entry": entry, "savedAt": now, "archived": False}
            if "note" in request:
                rows[key]["note"] = label(request["note"], 300)
        elif op == "follow":
            require(key in rows and not rows[key]["archived"], "BOOKMARK_NOT_FOUND")
            require(rows[key]["entry"].get("status") != "withdrawn", "WITHDRAWN_BUILD")
            data["following"] = key
        else:
            require(op == "archive" and key in rows, "BOOKMARK_NOT_FOUND")
            rows[key]["archived"] = True
            if data["following"] == key:
                data["following"] = None
        publish(path, data, "COLLECTION_FULL")
        return {"id": key, "following": data["following"], "op": op}
