"""Package an existing x64 CMake build with the WindowsAgent detector and pinned model."""

import argparse
import hashlib
import json
import os
import shutil
import subprocess
import tempfile
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile

ROOT = Path(__file__).resolve().parents[1]


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("build", type=Path)
    cli.add_argument("model", type=Path)
    cli.add_argument("--no-restore", action="store_true", help="Use an existing win-x64 .NET restore")
    cli.add_argument("--strip", help="Optional cross-toolchain strip executable")
    args = cli.parse_args()
    manifest = json.loads((ROOT / "worker/screenparser.json").read_text())
    model = manifest["model"]
    if hashlib.sha256(args.model.read_bytes()).hexdigest() != model["sha256"]:
        cli.error("Unexpected ScreenParser model SHA-256")

    out = ROOT / ".build"
    out.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        folder = Path(tmp) / "Navshift"
        parser = folder / "parser"
        subprocess.run(["cmake", "--install", args.build, "--config", "Release", "--prefix", folder], check=True)
        if args.strip:
            subprocess.run([args.strip, folder / "navshift.exe"], check=True)
        publish = ["dotnet", "publish", ROOT / "worker", "-c", "Release", "-r", "win-x64",
                   "--self-contained", "true", "-o", parser]
        if args.no_restore:
            publish.append("--no-restore")
        subprocess.run(publish, check=True)
        for required in ("Navshift.Parser.exe", "DirectML.dll", "onnxruntime.dll", "screenparser.json"):
            if not (parser / required).is_file():
                raise RuntimeError(f"Missing {required}")
        shutil.copy2(args.model, parser / model["filename"])
        shutil.copy2(ROOT / "docs/QuickStart.txt", folder)
        licenses = folder / "licenses"
        licenses.mkdir()
        shutil.copy2(ROOT / "docs/ScreenParser-LICENSE.txt", licenses)
        shutil.copy2(ROOT.parent / "WindowsAgent/LICENSE", licenses / "WindowsAgent.txt")
        nuget = Path(os.environ.get("NUGET_PACKAGES", Path.home() / ".nuget/packages"))
        runtime = json.loads((parser / "Navshift.Parser.runtimeconfig.json").read_text())["runtimeOptions"]
        version = runtime["includedFrameworks"][0]["version"]
        for package in ("microsoft.ml.onnxruntime.directml/1.24.4", "microsoft.ai.directml/1.15.4",
                        f"microsoft.netcore.app.runtime.win-x64/{version}"):
            for file in (nuget / package).iterdir():
                if file.is_file() and file.name.lower().startswith(("license", "thirdparty", "third-party")):
                    shutil.copy2(file, licenses / (package.split("/")[0] + "-" + file.name))
        archive = Path(tmp) / "Navshift-win-x64.zip"
        with ZipFile(archive, "w", ZIP_DEFLATED, compresslevel=6) as z:
            for file in sorted(folder.rglob("*")):
                if file.is_file() and file.suffix != ".pdb" and file.name != "DirectML.Debug.dll":
                    z.write(file, file.relative_to(tmp))
        result = out / archive.name
        archive.replace(result)
        print(result, hashlib.sha256(result.read_bytes()).hexdigest())


if __name__ == "__main__":
    main()
