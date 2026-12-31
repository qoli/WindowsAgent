"""Private per-EXE F9 answering preferences on the Desktop Harness."""

import argparse
import fcntl
import json
import os
from pathlib import Path
import re
import stat
import sys

from channel import EXE, ROOT, require, safe_error
from windows_companion.artifacts import atomic

LIMIT = 32 * 1024
HEADER = re.compile(
    r"---\nversion: 1\nenabled: (true|false)\nrevision: ([1-9][0-9]{0,17})\n---\n"
)


def location(exe, *, create=False):
    require(EXE.fullmatch(exe) and len(exe.encode()) <= 255, "invalid_executable")
    base = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state")
    folder = base / "windowsagent" / "Rules" / exe / "config"
    require(
        base.is_absolute()
        and folder.resolve() == folder
        and not folder.is_relative_to(ROOT),
        "unsafe_f9_directory",
    )
    if create:
        for directory in (*reversed(folder.parents), folder):
            if not directory.exists():
                directory.mkdir(mode=0o700, exist_ok=True)
    return folder / "f9.md"


def read(path):
    try:
        info = path.lstat()
    except FileNotFoundError:
        return {"revision": 0, "enabled": True, "markdown": ""}
    require(
        stat.S_ISREG(info.st_mode)
        and info.st_nlink == 1
        and info.st_uid == os.getuid()
        and not info.st_mode & 0o077,
        "unsafe_f9_preferences",
    )
    require(info.st_size <= LIMIT, "f9_preferences_too_large")
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), "rb") as stream:
        raw = stream.read(LIMIT + 1)
    require(len(raw) <= LIMIT, "f9_preferences_too_large")
    text = raw.decode("utf-8")
    match = HEADER.match(text)
    require(match and "\x00" not in text, "invalid_f9_preferences")
    enabled, revision = match.groups()
    return dict(
        revision=int(revision),
        enabled=enabled == "true",
        markdown=text[match.end() :].strip(),
    )


def for_batch(exe):
    prefs = read(location(exe))
    if not prefs["enabled"]:
        prefs["markdown"] = ""
    return prefs


def manage(exe, action, revision=None, body=None):
    from pc import rule_folder

    rule_folder(exe, ROOT / "Rules")
    if action == "show":
        return read(location(exe))
    require(action in ("set", "pause", "resume", "reset"), "invalid_f9_operation")
    require(revision is not None, "missing_f9_revision")
    if action == "set":
        require(body and body.strip() and "\x00" not in body, "invalid_f9_text")
    path = location(exe, create=True)
    # Serialize read-modify-write across independent Desktop conversations.
    fd = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX)
        old = read(path)
        require(revision == old["revision"], "f9_revision_conflict")
        enabled, markdown = old["enabled"], old["markdown"]
        if action == "set":
            markdown = body.strip()
        elif action == "reset":
            enabled, markdown = True, ""
        else:
            require(markdown, "no_f9_preferences")
            enabled = action == "resume"
        if (enabled, markdown) == (old["enabled"], old["markdown"]):
            return old
        new = dict(enabled=enabled, markdown=markdown, revision=revision + 1)
        header = f"---\nversion: 1\nenabled: {str(enabled).lower()}\nrevision: {revision + 1}\n---\n"
        require(HEADER.fullmatch(header), "invalid_f9_revision")
        data = (header + "\n" + markdown + "\n").encode()
        require(len(data) <= LIMIT, "f9_preferences_too_large")
        atomic(path, data)
        require(read(path) == new, "f9_preferences_verification_failed")
        return new
    finally:
        os.close(fd)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=("show", "set", "pause", "resume", "reset"))
    parser.add_argument("--exe", required=True)
    parser.add_argument("--revision", type=int)
    args = parser.parse_args()
    body = sys.stdin.buffer.read(LIMIT + 1) if args.action == "set" else None
    if body is not None:
        require(len(body) <= LIMIT, "f9_preferences_too_large")
        body = body.decode("utf-8")
    result = manage(args.exe, args.action, args.revision, body)
    print(json.dumps({"exe": args.exe, **result}, ensure_ascii=False))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps({"error": safe_error(exc)}))
        sys.exit(1)
