#!/usr/bin/env python3
"""Create and verify the only two public AssistGUI assets from a clean publish."""

import argparse
import hashlib
from pathlib import Path
import subprocess
import sys
import zipfile

GUI = "windows-assist-gui"
BACKEND = "windows-assist-backend.exe"
REQUIRED = {GUI + suffix for suffix in (".exe", ".dll", ".pri", ".runtimeconfig.json", ".deps.json")}


def package(gui, backend, output):
    if gui.is_symlink() or backend.is_symlink() or backend.name != BACKEND:
        raise ValueError("expected a clean GUI publish and its sibling backend")
    files = {}
    for path in sorted(gui.rglob("*")):
        if path.is_symlink():
            raise ValueError("linked publish entry")
        if path.is_dir():
            continue
        name = path.relative_to(gui).as_posix()
        if not path.is_file() or (name.lower().endswith(".exe") and name != GUI + ".exe"):
            raise ValueError(f"unexpected program in GUI publish: {name}")
        if path.suffix.lower() in {".zip", ".ps1", ".md", ".log", ".go", ".py", ".sh"} or name.lower() in {
            "sha256sums", "windowsagent-release.json", "rule.json",
        }:
            raise ValueError(f"unexpected non-GUI file: {name}")
        files[name] = path
    if REQUIRED - files.keys() or len({name.casefold() for name in files}) != len(files):
        raise ValueError("incomplete or ambiguous framework-dependent GUI publish")
    files[BACKEND] = backend
    for program in (files[GUI + ".exe"], backend):
        subprocess.run([sys.executable, Path(__file__).with_name("verify-windows-pe-subsystem.py"),
                        program, "--expect", "gui"], check=True)
    output.mkdir(parents=True, exist_ok=False)
    archive = output / (GUI + ".zip")
    with zipfile.ZipFile(archive, "x", zipfile.ZIP_DEFLATED) as writer:
        for name, path in files.items():
            writer.write(path, name)
    with zipfile.ZipFile(archive) as reader:
        if reader.namelist() != list(files) or any(reader.read(n) != p.read_bytes() for n, p in files.items()):
            raise ValueError("archive differs from intended GUI files")
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    (output / "SHA256SUMS").write_bytes(f"{digest}  {archive.name}\n".encode("ascii"))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--gui", type=Path, required=True)
    parser.add_argument("--backend", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    package(args.gui, args.backend, args.output)
