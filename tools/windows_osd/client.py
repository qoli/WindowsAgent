"""On-demand authenticated Windows display client. No F9 profile or chat relay."""

import argparse
from hashlib import sha256
import json
import os
from pathlib import Path, PureWindowsPath
import re
import secrets
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from windows_osd.scene import parse_xml, serialize
from windows_companion.artifacts import (
    ID,
    UUID,
    atomic,
    decode,
    get,
    locked,
    put,
    require,
    verify,
)
from windows_companion.frame import current_frame
from windows_companion.connection import app_data, pc, CLIENT, SFTP, TransportError

ROOT = Path(__file__).resolve().parents[2]
APP = "windows-screen-osd.exe"
HOST = "windows-screen-osd-v1"
STATE = Path.home() / ".local/state/windowsagent/screen-osd"
FOLDER = re.compile(r'/[A-Za-z]:/[^\\\r\n"\x00*?\[\]]+/WindowsScreenOSD')


def private(path):
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(
        not path.is_symlink() and path.is_dir() and not path.stat().st_mode & 0o077,
        "private_state_required",
    )
    return path


def owner():
    key = os.environ.get("CODEX_THREAD_ID", "")
    require(UUID.fullmatch(key), "local_codex_thread_required")
    return sha256((HOST + "/" + key).encode()).hexdigest()[:32]


def transfer(tmp, lines):
    subprocess.run(
        [str(CLIENT), "-q", "-b", "-"],
        cwd=tmp,
        input=("\n".join(lines) + "\n").encode(),
        stdout=subprocess.DEVNULL,
        check=True,
        timeout=35,
    )


def folder():
    path = app_data(quiet=True) / "WindowsScreenOSD"
    directory = "/" + path.as_posix()
    require(
        path.is_absolute() and FOLDER.fullmatch(directory) and ".." not in path.parts,
        "invalid_installation",
    )
    return directory


def install():
    directory = folder()
    source = ROOT / ".build" / APP
    subprocess.run(
        [
            sys.executable,
            str(ROOT / "scripts/verify-windows-pe-subsystem.py"),
            str(source),
            "--expect",
            "gui",
        ],
        stdout=subprocess.DEVNULL,
        check=True,
    )
    data = source.read_bytes()
    digest = sha256(data).hexdigest()
    stamp = STATE / "installed.json"
    path = directory + "/" + APP
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        stage = Path(tmp)
        if stamp.exists():
            require(get(stamp)["folder"] == directory, "installation_changed")
            transfer(stage, [f'@get "{path}" current'])
            existing = (stage / "current").read_bytes()
            if existing == data:
                return {"state": "verified", "sha256": digest}
            require(
                sha256(existing).hexdigest() == get(stamp)["sha256"],
                "unknown_installed_binary",
            )
        else:
            transfer(stage, [f'@mkdir "{directory}"'])
        (stage / "app").write_bytes(data)
        pending = path + "." + secrets.token_hex(8)
        transfer(stage, [f'@put app "{pending}"', f'@get "{pending}" staged'])
        require((stage / "staged").read_bytes() == data, "stage_mismatch")
        backup = path + "." + secrets.token_hex(8) + ".previous"
        if stamp.exists():
            transfer(stage, [f'@rename "{path}" "{backup}"'])
        try:
            transfer(
                stage, [f'@rename "{pending}" "{path}"', f'@get "{path}" installed']
            )
            require((stage / "installed").read_bytes() == data, "install_mismatch")
        except Exception:
            if stamp.exists():
                print(
                    "Check previous installer artifact " + Path(backup).name,
                    file=sys.stderr,
                )
            raise
        put(stamp, {"folder": directory, "sha256": digest})
    return {"state": "installed", "sha256": digest}


class Display(SFTP):
    files = re.compile(r"status\.json")
    directories = re.compile(FOLDER.pattern + r"/[a-f0-9]{32}")

    def publish(self, request, xml, image):
        # The unique request commits only after all its artifacts are closed.
        ref = request["id"]
        require(ID.fullmatch(ref), "invalid_request_id")
        local = Path(self.tmp.name) / "post"
        for extension, data in (
            ("jpg", image),
            ("xml", xml),
            ("json", json.dumps(request).encode()),
        ):
            if data is None:
                continue
            local.write_bytes(data)
            self._send(f'@put post "{self.directory}/{ref}.{extension}"')
        self._send(
            f'@rename "{self.directory}/{ref}.json" "{self.directory}/request.json"'
        )


def read_status(directory, root, expected):
    deadline = time.monotonic() + 13
    while True:
        try:
            with Display(directory, root) as channel:
                while True:
                    data = decode(channel.get("status.json", 4096))
                    if data.get("id") == expected:
                        require(
                            data.get("capability") == HOST
                            and type(data.get("version")) is int
                            and data["version"] == 1
                            and type(data.get("pid")) is int
                            and data["pid"] > 0
                            and type(data.get("requested")) is int
                            and data.get("phase")
                            in ("shown", "hidden", "suppressed", "failed")
                            and type(data.get("marks")) is int
                            and 0 <= data["marks"] <= data["requested"] <= 3,
                            "invalid_response",
                        )
                        if data["phase"] == "shown":
                            require(
                                data.get("excluded") is True
                                and type(data.get("untilMs")) is int,
                                "display_not_protected",
                            )
                            if data["untilMs"] < int(time.time() * 1000) - 1500:
                                data["phase"] = "unconfirmed"
                        return data
                    if time.monotonic() >= deadline:
                        raise ValueError("ack_timeout")
                    time.sleep(0.1)
        except TransportError:
            if time.monotonic() >= deadline:
                raise
            time.sleep(0.25)


def reference(root):
    frame, data, meta = current_frame(root)
    dest = root / "reference.jpg"
    atomic(dest, data)
    put(root / "frame.json", frame)
    return {
        "image_path": str(dest),
        "frame": frame["id"],
        "width": frame["width"],
        "height": frame["height"],
        **meta,
    }


def forget(root):
    for name in ("reference.jpg", "frame.json"):
        (root / name).unlink(missing_ok=True)


def submit(root, folder, channel, action, xml=None, frame=None, seconds=15):
    directory = folder + "/" + channel
    require(
        Display.directories.fullmatch(directory) and ".." not in directory.split("/"),
        "unknown_installation",
    )
    last = root / "last.json"
    if action == "status":
        if not last.exists():
            return {"phase": "idle"}
        return read_status(directory, root, get(last)["id"])
    request = {"version": 1, "id": secrets.token_hex(16), "action": action}
    image = None
    if action == "show":
        scene = parse_xml(xml)
        xml = serialize(scene)
        require(type(seconds) is int and 1 <= seconds <= 3600, "duration_out_of_range")
        request.update(durationSeconds=seconds, layoutSha256=sha256(xml).hexdigest())
        if scene["tags"]:
            require(
                frame and ID.fullmatch(frame) and (root / "frame.json").is_file(),
                "frame_required",
            )
            f = get(root / "frame.json")
            require(
                f["id"] == frame and not (root / "reference.jpg").is_symlink(),
                "wrong_frame",
            )
            image = (root / "reference.jpg").read_bytes()
            verify(f, image)
            request["referenceSha256"] = f["sha256"]
    else:
        require(action == "clear", "unsupported_action")
        if not last.exists():
            forget(root)
            return {"phase": "hidden", "reason": "no_scene"}
    if not last.exists():
        transfer(root, [f'-@mkdir "{directory}"'])
    with Display(directory, root) as link:
        request["atMs"] = time.time_ns() // 1000000
        link.publish(request, xml, image)
    put(last, {"id": request["id"]})
    exe = str(PureWindowsPath(folder[1:]) / APP)
    run = pc(
        "exec",
        "start",
        "--executable",
        exe,
        "--arg=--channel",
        "--arg=" + channel,
        "--window",
        "hidden",
        quiet=True,
    )
    result = read_status(directory, root, request["id"])
    result["sessionId"] = run["sessionId"]
    if action == "clear" and result["phase"] == "hidden":
        forget(root)
    return result


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="action", required=True)
    for action in ("capture", "status", "clear", "install"):
        commands.add_parser(action)
    show = commands.add_parser("show")
    show.add_argument("--xml", default="-")
    show.add_argument("--seconds", type=int, default=15)
    show.add_argument("--frame")
    args = parser.parse_args()
    private(STATE)
    pc("health", quiet=True)
    if args.action == "install":
        with locked(STATE):
            return install()
    channel = owner()
    root = private(STATE / channel)
    with locked(root):
        if args.action == "capture":
            return reference(root)
        installed = get(STATE / "installed.json")
        if args.action == "show":
            xml = (
                sys.stdin.read(4097)
                if args.xml == "-"
                else Path(args.xml).read_text("utf-8")
            )
            return submit(
                root,
                installed["folder"],
                channel,
                "show",
                xml,
                args.frame,
                args.seconds,
            )
        return submit(root, installed["folder"], channel, args.action)


if __name__ == "__main__":
    try:
        result = main()
        print(json.dumps(result, ensure_ascii=False))
        if result.get("phase") in ("failed", "suppressed", "unconfirmed"):
            sys.exit(1)
    except Exception as exc:
        print(
            json.dumps(
                {
                    "error": str(exc)
                    if isinstance(exc, ValueError)
                    and re.fullmatch("[a-z_]{1,64}", str(exc))
                    else type(exc).__name__
                }
            )
        )
        sys.exit(1)
