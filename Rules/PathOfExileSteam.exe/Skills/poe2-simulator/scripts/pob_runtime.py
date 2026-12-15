"""Install a content-locked, headless PoB 2 on the Mac. Never run by simulate."""

from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

from poe2_evidence import StateError, require

SKILL = Path(__file__).resolve().parents[1]
LOCK_FILE = SKILL / "references" / "runtime-lock.json"
LOCK = json.loads(LOCK_FILE.read_bytes())
PROJECT = "PathOfBuildingCommunity/PathOfBuilding-PoE2"
URL = f"https://github.com/{PROJECT}/releases/download/{LOCK['release']}/PathOfBuildingCommunity-PoE2-Portable.zip"
BINARIES = ("luajit", "lua-utf8.so")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def identity():
    return {
        "name": "Path of Building Community (PoE2)",
        "release": LOCK["release"],
        "revision": LOCK["revision"],
        "treeSha256": LOCK["treeSha256"],
        "luajitRevision": LOCK["luaJIT"]["revision"],
        "utf8Revision": LOCK["utf8"]["revision"],
        "architecture": platform.machine(),
        "lockSha256": sha(LOCK_FILE.read_bytes()),
    }


def location():
    cache = Path(os.getenv("XDG_CACHE_HOME") or Path.home() / ".cache")
    root = cache / "windowsagent/poe2/simulator"
    require(
        cache.is_absolute() and not root.resolve().is_relative_to(SKILL.parents[3]),
        "POB_INVALID_CACHE",
    )
    return root / (identity()["lockSha256"][:16] + "-" + platform.machine())


def tree_sha(root):
    result = hashlib.sha256()
    for path in sorted(root.rglob("*")):
        require(not path.is_symlink(), "POB_INTEGRITY_ERROR")
        if path.is_file():
            result.update(
                (
                    path.relative_to(root).as_posix()
                    + " "
                    + sha(path.read_bytes())
                    + "\n"
                ).encode()
            )
    return result.hexdigest()


def receipt(root):
    return {
        **identity(),
        "binaries": {k: sha((root / k).read_bytes()) for k in BINARIES},
    }


def verify(root):
    require(sys.platform == "darwin", "POB_MAC_REQUIRED")
    require(root.is_dir(), "POB_SETUP_REQUIRED")
    try:
        require(
            not root.is_symlink()
            and root.stat().st_uid == os.getuid()
            and not root.stat().st_mode & 0o077,
            "POB_INVALID_CACHE",
        )
        require(
            all(
                not (root / n).is_symlink() for n in (*BINARIES, "pob", "receipt.json")
            ),
            "POB_INTEGRITY_ERROR",
        )
        require(
            json.loads((root / "receipt.json").read_bytes()) == receipt(root)
            and os.access(root / "luajit", os.X_OK)
            and tree_sha(root / "pob") == LOCK["treeSha256"],
            "POB_INTEGRITY_ERROR",
        )
    except (ValueError, OSError) as exc:
        raise StateError("POB_INTEGRITY_ERROR") from exc
    return root


def fetch(url, digest, *, offset=None, length=None):
    cmd = [
        "/usr/bin/curl",
        "-q",
        "--proto",
        "=https",
        "--proto-redir",
        "=https",
        "-fsSL",
        "--connect-timeout",
        "12",
        "--max-time",
        "120",
        "--max-filesize",
        str(length or 4 * 1024 * 1024),
    ]
    if offset is not None:
        cmd.extend(["--range", f"{offset}-{offset + length - 1}"])
    r = subprocess.run([*cmd, url], capture_output=True, timeout=130)
    require(not r.returncode, "POB_DOWNLOAD_FAILED")
    require(
        (length is None or len(r.stdout) == length) and sha(r.stdout) == digest,
        "POB_DOWNLOAD_DIGEST_MISMATCH",
    )
    return r.stdout


def extract_program(work, target):
    # Sparse copy of the official portable zip. Authenticate every byte range
    # (including the central directory) before asking zipfile to interpret it.
    def part(spec):
        off, size, digest = spec
        return off, fetch(URL, digest, offset=off, length=size)

    archive = work / "portable.zip"
    with archive.open("wb") as out, ThreadPoolExecutor(4) as pool:
        out.truncate(LOCK["portableSize"])
        for offset, payload in pool.map(part, LOCK["ranges"]):
            out.seek(offset)
            out.write(payload)
    target.mkdir()
    with zipfile.ZipFile(archive) as bundle:
        for info in bundle.infolist():
            if info.filename.endswith(".lua") or info.filename == "LICENSE.md":
                dest = target / info.filename
                require(
                    dest.resolve().is_relative_to(target.resolve()),
                    "POB_INVALID_ARCHIVE",
                )
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(bundle.read(info))
    for name, digest in LOCK["scripts"].items():
        url = (
            f"https://raw.githubusercontent.com/{PROJECT}/{LOCK['revision']}/src/{name}"
        )
        (target / name).write_bytes(fetch(url, digest))
    require(tree_sha(target) == LOCK["treeSha256"], "POB_INTEGRITY_ERROR")


def sources(work, project, pinned):
    src = work / project.split("/")[1]
    archive = src.with_suffix(".tar.gz")
    url = f"https://codeload.github.com/{project}/tar.gz/{pinned['revision']}"
    archive.write_bytes(fetch(url, pinned["sha256"]))
    with tarfile.open(archive, "r:gz") as tar:
        for member in tar:
            if member.isdir():
                continue
            dest = src.joinpath(*Path(member.name).parts[1:])
            require(
                member.isfile() and dest.resolve().is_relative_to(src.resolve()),
                "POB_INVALID_ARCHIVE",
            )
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(tar.extractfile(member).read())
            dest.chmod(member.mode & 0o755)
    return src


def build(work, target):
    jit = sources(work, "LuaJIT/LuaJIT", LOCK["luaJIT"])
    utf = sources(work, "starwing/luautf8", LOCK["utf8"])
    env = {"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "MACOSX_DEPLOYMENT_TARGET": "11.0"}

    def compile_step(args):
        p = subprocess.run(args, cwd=work, env=env, capture_output=True, timeout=180)
        require(not p.returncode, "POB_COMPILE_FAILED")

    compile_step(["make", "-C", str(jit), "-j4", "BUILDMODE=static"])
    compile_step(
        [
            "cc",
            "-O2",
            "-bundle",
            "-undefined",
            "dynamic_lookup",
            "-I",
            str(jit / "src"),
            str(utf / "lutf8lib.c"),
            "-o",
            str(target / "lua-utf8.so"),
        ]
    )
    shutil.copy2(jit / "src/luajit", target / "luajit")
    shutil.copyfile(jit / "COPYRIGHT", target / "LuaJIT.COPYRIGHT")
    shutil.copyfile(utf / "LICENSE", target / "luautf8.LICENSE")


def install():
    require(sys.platform == "darwin", "POB_MAC_REQUIRED")
    destination = location()
    if destination.exists() or destination.is_symlink():
        return verify(destination)
    destination.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=destination.parent) as tmp:
        work = Path(tmp)
        stage = work / "runtime"
        stage.mkdir(mode=0o700)
        extract_program(work, stage / "pob")
        build(work, stage)
        (stage / "receipt.json").write_text(json.dumps(receipt(stage), indent=2))
        verify(stage)
        stage.rename(destination)
    return verify(destination)


if __name__ == "__main__":
    try:
        os.umask(0o077)
        install()
        print(json.dumps({"status": "verified", "engine": identity()}))
    except (
        StateError,
        OSError,
        subprocess.SubprocessError,
        tarfile.TarError,
        zipfile.BadZipFile,
    ) as error:
        detail = (
            error.detail
            if isinstance(error, StateError)
            else {"code": "POB_SETUP_FAILED"}
        )
        print(json.dumps({"error": detail}), file=sys.stderr)
        sys.exit(1)
