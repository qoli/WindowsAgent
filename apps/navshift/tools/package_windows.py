"""Build a standalone Navshift ZIP from a Release CMake build and pinned FP16 model."""

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
REPO = ROOT.parents[1]
PROFILE = REPO / "internal/screenparser/profile.json"
ARCHIVE = "Navshift-win-x64.zip"


def manifest():
    profile = json.loads(PROFILE.read_text(encoding="utf-8"))
    model = profile["model"]
    metadata = REPO / "tools/screenparser-model/artifacts" / (model["artifactId"] + ".json")
    artifact = json.loads(metadata.read_text(encoding="utf-8"))
    if any(artifact[key] != value for key, value in model.items() if key != "labels"):
        raise ValueError("ScreenParser profile does not match the pinned artifact")
    return dict(profile, targetExecutable="navshift.exe")


def copy_notices(licenses, publish):
    # Build-only packages such as Microsoft.AI.DirectML can be absent from
    # .deps.json even when MSBuild copies their native DLL into the publish.
    assets = json.loads((ROOT / "worker/obj/project.assets.json").read_text(encoding="utf-8-sig"))
    packages = {key.split("/")[0].lower(): value["path"] for key, value in assets["libraries"].items()
                if value["type"] == "package"}
    runtime = json.loads((publish / "Navshift.Parser.runtimeconfig.json").read_text(encoding="utf-8-sig"))
    framework, = [f for f in runtime["runtimeOptions"]["includedFrameworks"] if f["name"] == "Microsoft.NETCore.App"]
    runtime_name = "microsoft.netcore.app.runtime.win-x64"
    packages[runtime_name] = runtime_name + "/" + framework["version"]
    for name in ("microsoft.ml.onnxruntime.directml", "microsoft.ml.onnxruntime.managed",
                 "microsoft.ai.directml", runtime_name):
        if name not in packages:
            raise ValueError(f"Missing restored package: {name}")
        candidates = [Path(root) / packages[name] for root in assets["packageFolders"]]
        folder = next((path for path in candidates if path.is_dir()), None)
        if folder is None:
            raise ValueError(f"Missing package directory: {packages[name]}")
        files = [file for file in folder.iterdir()
                 if file.is_file() and file.name.lower().startswith(("license", "thirdparty", "third-party"))]
        if not any(file.name.lower().startswith("license") for file in files):
            raise ValueError(f"Missing license for {name}")
        for file in files:
            shutil.copy2(file, licenses / (name + "-" + file.name))


def worker_files(deps):
    # ProjectReference also publishes the detector's separate Action executable.
    # Only take the DLLs used by our worker and its own apphost and metadata.
    target = deps["runtimeTarget"]["name"]
    if not target.endswith("/win-x64"):
        raise ValueError("Expected a win-x64 worker")
    files = {Path(asset).name for package in deps["targets"][target].values()
             for kind in ("runtime", "native") for asset in package.get(kind, {})
             if asset.lower().endswith(".dll")}
    required = {"Navshift.Parser.dll", "ScreenParser.DirectML.dll", "Microsoft.ML.OnnxRuntime.dll",
                "onnxruntime.dll", "coreclr.dll", "hostfxr.dll", "hostpolicy.dll"}
    if not required <= files:
        raise ValueError(f"Missing worker dependencies: {sorted(required - files)}")
    # Microsoft.AI.DirectML supplies this native DLL via an MSBuild target.
    return files | {"DirectML.dll", "Navshift.Parser.exe", "Navshift.Parser.runtimeconfig.json",
                    "Navshift.Parser.deps.json"}


def check_install(folder):
    profiles = {"app.ini", "default.ini", "RelicCoH3.exe.ini", "wasd.example.ini", "macros.example.ini", "xbox.example.ini"}
    expected = {"navshift.exe"} | {"profiles/" + name for name in profiles}
    installed = set()
    for file in folder.rglob("*"):
        if file.is_symlink():
            raise ValueError("Unexpected link in Navshift install")
        if file.is_file():
            installed.add(file.relative_to(folder).as_posix())
    if installed != expected:
        raise ValueError(f"Unexpected Navshift install contents: {sorted(installed ^ expected)}")
    for name in profiles:
        if (folder / "profiles" / name).read_bytes() != (ROOT / "profiles" / name).read_bytes():
            raise ValueError(f"Installed profile differs from source: {name}")


def package(build, model_path, output, strip=None, no_restore=False):
    profile = manifest()
    model = profile["model"]
    if hashlib.sha256(model_path.read_bytes()).hexdigest() != model["sha256"]:
        raise ValueError("Unexpected ScreenParser model SHA-256")

    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output) as tmp:
        folder = Path(tmp) / "Navshift"
        parser = folder / "parser"
        publish = Path(tmp) / "publish"
        subprocess.run(["cmake", "--install", build, "--config", "Release", "--prefix", folder], check=True)
        check_install(folder)
        if strip:
            # GNU strip rewrites the COFF timestamp unless the epoch is explicit.
            subprocess.run([strip, folder / "navshift.exe"], check=True,
                           env={**os.environ, "SOURCE_DATE_EPOCH": "0"})
        # Keep release intermediates separate. An incremental build can otherwise
        # reuse a developer DLL with embedded debug paths despite DebugType=None.
        command = ["dotnet", "publish", ROOT / "worker", "-c", "Release", "-r", "win-x64",
                   "--self-contained", "true", "-p:DebugType=None", "-p:DebugSymbols=false",
                   "-p:IntermediateOutputPath=obj/navshift-package/", "-p:OutputPath=bin/navshift-package/",
                   "-o", publish]
        if no_restore:
            command.append("--no-restore")
        subprocess.run(command, check=True)
        deps = json.loads((publish / "Navshift.Parser.deps.json").read_text(encoding="utf-8-sig"))
        parser.mkdir()
        for name in worker_files(deps):
            shutil.copy2(publish / name, parser)
        for file, subsystem in [(folder / "navshift.exe", "gui"), (parser / "Navshift.Parser.exe", "console")]:
            subprocess.run([sys.executable, REPO / "scripts/verify-windows-pe-subsystem.py",
                            file, "--expect", subsystem], check=True)
        (parser / "screenparser.json").write_text(json.dumps(profile, indent=2) + "\n", encoding="utf-8")
        shutil.copy2(model_path, parser / model["filename"])
        shutil.copy2(ROOT / "docs/QuickStart.txt", folder)
        shutil.copy2(ROOT / "docs/GameMacros.md", folder)
        licenses = folder / "licenses"
        licenses.mkdir()
        shutil.copy2(ROOT / "docs/ScreenParser-LICENSE.txt", licenses)
        shutil.copy2(REPO / "LICENSE", licenses / "WindowsAgent.txt")
        copy_notices(licenses, publish)

        archive = Path(tmp) / ARCHIVE
        with ZipFile(archive, "x") as writer:
            for file in sorted(folder.rglob("*")):
                if file.is_file():
                    # Keep checkout and build timestamps out of the release digest.
                    entry = ZipInfo(file.relative_to(tmp).as_posix())
                    entry.create_system = 0
                    entry.external_attr = 0x20  # Windows archive bit
                    writer.writestr(entry, file.read_bytes(), ZIP_DEFLATED, compresslevel=6)
        with ZipFile(archive) as reader:
            model_file = "Navshift/parser/" + model["filename"]
            if reader.testzip() or hashlib.sha256(reader.read(model_file)).hexdigest() != model["sha256"]:
                raise ValueError("Navshift archive verification failed")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        checksum = Path(tmp) / "SHA256SUMS"
        checksum.write_bytes(f"{digest}  {ARCHIVE}\n".encode("ascii"))
        archive.replace(output / ARCHIVE)
        checksum.replace(output / checksum.name)
        print(output / ARCHIVE, digest)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("build", type=Path)
    cli.add_argument("model", type=Path)
    cli.add_argument("--output", type=Path, default=ROOT / ".build")
    cli.add_argument("--no-restore", action="store_true", help="Use an existing win-x64 .NET restore")
    cli.add_argument("--strip", help="Optional cross-toolchain strip executable")
    args = cli.parse_args()
    try:
        package(args.build.resolve(), args.model, args.output.resolve(), args.strip, args.no_restore)
    except (OSError, ValueError) as error:
        cli.error(str(error))
