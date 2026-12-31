"""Read-only inventory of known WindowsAgent Harness folders (Python 3.10+)."""

import argparse
import json
import os
import re
import stat
from collections import Counter
from pathlib import Path

REPO = Path(__file__).resolve().parents[4]
CATEGORIES = {"config", "data", "state", "cache", "logs", "tmp"}
TASK = re.compile(r"(?<!\d)20\d{6}(?!\d)|^(?:items-blackbox-|tmp-)")


def owners(repo):
    result = {("Core",)}
    for group, source in (("Rules", "Rules"), ("Apps", "apps"), ("Tools", "tools")):
        for entry in (repo / source).iterdir():
            if entry.is_symlink() or not entry.is_dir() or entry.name.startswith("."):
                continue
            if group == "Rules" and not entry.name.lower().endswith(".exe"):
                continue
            name = entry.name.replace("_", "-") if group == "Tools" else entry.name
            result.add((group, name))
    return result


def classify(parts, known, directory):
    if parts[0] == "poe2":
        if len(parts) == 1:
            return "legacy/poe2"
        if TASK.search(parts[1]):
            return "legacy/poe2/task-like"
        if parts[1] == "userProfile":
            return "legacy/poe2/userProfile"
        return "legacy/poe2/other"
    depth = 1 if parts[0] == "Core" else 2
    if parts[0] not in ("Core", "Rules", "Apps", "Tools"):
        return "outside-layout"
    if len(parts) < depth:
        return "container" if directory else "misplaced-file"
    if parts[:depth] not in known:
        return "unknown-owner"
    if len(parts) == depth:
        return "container" if directory else "misplaced-file"
    if len(parts) == depth + 1 and not directory:
        return "misplaced-file"
    if parts[depth] not in CATEGORIES:
        return "outside-category"
    return "category/" + parts[depth]


def inspect(root, kind, known, details=False):
    row = dict(root=str(root), kind=kind, status="present", files=0, bytes=0,
               directories=0, symlinks=0, special=0, errors=0, groups={})
    if details:
        row["folders"] = {}
    try:
        for parent in (*reversed(root.parents), root):
            mode = parent.lstat().st_mode
            if stat.S_ISLNK(mode):
                row.update(status="symlink", symlinks=1)
                return row
            if not stat.S_ISDIR(mode):
                row.update(status="non-directory", errors=1)
                return row
    except FileNotFoundError:
        row["status"] = "missing"
        return row
    except OSError:
        row.update(status="unreadable", errors=1)
        return row

    def failed(_):
        row["errors"] += 1

    for base, dirs, files, fd in os.fwalk(root, onerror=failed, follow_symlinks=False):
        prefix = Path(base).relative_to(root).parts
        for name in dirs + files:
            try:
                meta = os.stat(name, dir_fd=fd, follow_symlinks=False)
            except OSError as exc:
                failed(exc)
                continue
            directory = stat.S_ISDIR(meta.st_mode)
            if not directory and not stat.S_ISREG(meta.st_mode):
                row["symlinks" if stat.S_ISLNK(meta.st_mode) else "special"] += 1
                continue
            parts = prefix + (name,)
            group = classify(parts, known, directory) if kind == "target" else kind
            totals = row["groups"].setdefault(group, Counter(bytes=0, files=0, directories=0))
            if details and (directory or prefix):
                keys = [parts[0]]
                if kind == "target" and parts[0] == "poe2" and (directory or len(prefix) >= 2) and len(parts) >= 2:
                    keys.append("/".join(parts[:2]))
                for key in keys:
                    folder = row["folders"].setdefault(key, Counter(bytes=0, files=0))
                    folder["latest_mtime"] = max(folder["latest_mtime"], meta.st_mtime)
                    if not directory:
                        folder["bytes"] += meta.st_size
                        folder["files"] += 1
            if directory:
                totals["directories"] += 1
                row["directories"] += 1
                if len(parts) == 1:
                    totals["top_dirs"] += 1
                if kind == "target" and len(parts) == 2 and parts[0] == "poe2":
                    totals["poe2_dirs"] += 1
            else:
                for counts in (row, totals):
                    counts["files"] += 1
                    counts["bytes"] += meta.st_size
    if row["errors"]:
        row["status"] = "partial"
    return row


def inventory(home, env, repo, details=False):
    known = owners(repo)
    roots = {}

    def add(base, name, kind):
        path = Path(base) / name
        if not path.is_absolute() or ".." in path.parts:
            raise ValueError("XDG bases must be absolute without traversal")
        roots.setdefault(path, kind)

    default = home / ".local/state"
    add(env.get("XDG_STATE_HOME") or default, "windowsagent", "target")
    add(default, "windowsagent", "legacy-state")
    add(default, "poe2-price", "legacy-price")
    for var, folder, kind in (("XDG_CONFIG_HOME", ".config", "legacy-config"),
                              ("XDG_CACHE_HOME", ".cache", "legacy-cache")):
        add(env.get(var) or home / folder, "windowsagent", kind)
        add(home / folder, "windowsagent", kind)
    add(repo, ".scratch", "scratch")
    return [inspect(path, kind, known, details) for path, kind in roots.items()]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--json", action="store_true", help="print JSON to stdout")
    parser.add_argument("--details", action="store_true", help="include private folder names and sizes")
    args = parser.parse_args()
    try:
        rows = inventory(Path.home(), os.environ, REPO, args.details)
    except (OSError, ValueError) as exc:
        parser.exit(1, f"Inventory failed: {exc}\n")
    if args.json:
        print(json.dumps(rows, sort_keys=True, indent=2))
    else:
        for row in rows:
            print("{kind} {root} [{status}] {bytes:,} bytes, {directories} dirs, "
                  "{files} files, {symlinks} symlinks, {special} special entries, {errors} errors".format(**row))
            for group, counts in sorted(row["groups"].items()):
                tag = "OK" if group.startswith("category/") or group == "container" else "WARN"
                if group == "scratch":
                    tag = "INFO"
                stats = ", ".join(f"{k}={v:,}" for k, v in counts.items())
                print(f"  [{tag}] {group}: {stats}")
            for name, counts in sorted(row.get("folders", {}).items(), key=lambda kv: -kv[1]["bytes"]):
                print(f"    {ascii(name)}: {counts['bytes']:,} bytes, {counts['files']} files")
    return int(any(row["errors"] or row["status"] == "symlink" for row in rows))


if __name__ == "__main__":
    raise SystemExit(main())
