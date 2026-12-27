"""Install or control only the independent F9 companion in the signed-in session."""

import argparse
import hashlib
import json
import os
from pathlib import Path, PureWindowsPath
import secrets
import subprocess
import sys
import tempfile
import time

from inbox import (
    EXE,
    UUID,
    STATE,
    DEFAULT_OSD,
    decode,
    get,
    load_profile,
    locked,
    put,
    prepare,
    require,
    validate_osd,
)
from transport import CLIENT, REMOTE, SFTP, TransportError
from windows_companion.connection import app_data, pc
from windows_companion.frame import CAPTURE

ROOT = Path(__file__).resolve().parents[2]
APP = "windows-intent.exe"


def directory():
    folder = app_data() / "WindowsIntent"
    remote = "/" + folder.as_posix()
    require(
        folder.is_absolute() and REMOTE.fullmatch(remote) and ".." not in folder.parts,
        "unexpected_session_folder",
    )
    return remote


def foreground(exe):
    # The operator's maintained capture client owns the actual preflight.
    scratch = ROOT / ".scratch" / "windows-intent"
    scratch.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=scratch) as tmp:
        result = json.loads(
            subprocess.check_output(
                [sys.executable, str(CAPTURE), "--json", "--output-dir", tmp]
            )
        )
    rule, fg = result["rule"], result["foreground"]
    require(
        rule["status"] == "matched"
        and rule["schemaVersion"] == 7
        and rule["id"] == exe == fg["executable_name"]
        and rule["generation"]
        and fg["process_id"] > 0,
        "wrong_foreground",
    )
    print("Matched", exe, "PID", fg["process_id"], "generation", rule["generation"])
    return fg["executable_path"]


def transfer(folder, tmp, commands):
    # Avoid command injection through local names, the Mac profile or the PC.
    require(REMOTE.fullmatch(folder) and ".." not in folder.split("/"), "unsafe_folder")
    subprocess.run(
        [str(CLIENT), "-q", "-b", "-"],
        cwd=tmp,
        input=("\n".join(commands) + "\n").encode(),
        stdout=subprocess.DEVNULL,
        check=True,
        timeout=35,
    )


def stage(tmp, folder, name, data):
    (tmp / "upload").write_bytes(data)
    target = f"{folder}/incoming-{secrets.token_hex(8)}"
    transfer(folder, tmp, [f'@put upload "{target}"', f'@get "{target}" check'])
    require((tmp / "check").read_bytes() == data, "read_back_mismatch")
    print(name, hashlib.sha256(data).hexdigest(), "verified")
    return target


def replace(tmp, folder, name, data, new):
    target = stage(tmp, folder, name, data)
    path = folder + "/" + name
    backup = path + "." + secrets.token_hex(5) + ".previous"
    if not new:
        transfer(folder, tmp, [f'@rename "{path}" "{backup}"'])
    try:
        transfer(folder, tmp, [f'@rename "{target}" "{path}"'])
    except Exception:
        if not new:
            print(
                "Activation unconfirmed. Inspect",
                name,
                "and backup",
                Path(backup).name,
                file=sys.stderr,
            )
        raise
    transfer(folder, tmp, [f'@get "{path}" installed'])
    require((tmp / "installed").read_bytes() == data, "installed_file_mismatch")
    if not new:
        print("Previous", Path(backup).name)


def confirm_listener(folder, pid):
    """Require a heartbeat from this launch and another after a full idle period."""
    deadline = time.monotonic() + 30
    first = None
    while time.monotonic() < deadline:
        try:
            with SFTP(folder, STATE) as channel:
                while time.monotonic() < deadline:
                    status = decode(channel.get("status.json", 4096))
                    require(type(status) is dict, "bad_status")
                    stamp = status.get("updatedMs")
                    if (
                        status.get("pid") == pid
                        and type(stamp) is int
                        and abs(stamp / 1000 - time.time()) < 35
                    ):
                        require(status.get("version") == 1, "bad_status")
                        state = status.get("registration")
                        require(state in ("armed", "inactive"), "listener_not_ready")
                        if first is None:
                            first = stamp, time.monotonic()
                        elif (
                            stamp >= first[0] + 10_000
                            and time.monotonic() >= first[1] + 10
                        ):
                            return state
                    time.sleep(1)
        except TransportError:
            # The first boot has no status file until WGC and the tray are ready.
            # A missing file ends the SFTP batch. Retry the read, never the launch.
            time.sleep(1)
    raise ValueError("listener_heartbeat_unconfirmed")


def run(folder, quit=False):
    args = [
        "exec",
        "start",
        "--executable",
        str(PureWindowsPath(folder[1:]) / APP),
        "--window",
        "hidden",
    ]
    if quit:
        args += ["--arg=--quit"]
    out = pc(*args)
    if not quit:
        state = confirm_listener(folder, out["pid"])
    print(
        "Created" if quit else "Verified",
        out["pid"],
        "session",
        out["sessionId"],
        "quit request" if quit else "listener " + state,
    )


def intent_rule(exe, root=ROOT / "Rules"):
    """Resolve only an explicit, committed executable workspace on this Mac."""
    require(EXE.fullmatch(exe) and Path(exe).name == exe, "invalid_executable")
    folder = root / exe
    source = folder / "Intent" / "config.json"
    require(
        not any(p.is_symlink() for p in (folder, source.parent, source))
        and source.is_file()
        and source.stat().st_size <= 16384,
        "missing_intent_rule",
    )
    rule = get(source)
    require(
        set(rule)
        == {
            "schemaVersion",
            "kind",
            "targetExecutable",
            "hotkey",
            "defaultPrompt",
            "osd",
            "visualLog",
        }
        and type(rule["schemaVersion"]) is int
        and rule["schemaVersion"] == 1
        and type(rule["visualLog"]) is bool
        and rule["kind"] == "codex-screen-intent"
        and rule["targetExecutable"] == exe
        and rule["hotkey"] == "F9"
        and type(rule["defaultPrompt"]) is str
        and 0 < len(rule["defaultPrompt"].strip()) <= 2000,
        "invalid_intent_rule",
    )
    validate_osd(rule["osd"])
    # This file belongs to the local workspace. No change to v7 payload bytes.
    deployed = get(folder / "rule.json")
    require(
        deployed["schemaVersion"] == 7 and not (folder / "rule.json").is_symlink(),
        "invalid_rule_owner",
    )
    return rule


def binding(exe, thread=None, prompt_file=None):
    if thread and prompt_file:
        require(EXE.fullmatch(exe), "invalid_executable")
        prompt = prompt_file.read_text().strip()
        osd = DEFAULT_OSD
        watch = False
    else:
        rule = intent_rule(exe)
        if not thread:
            dest = STATE / "threads" / (exe + ".txt")
            require(
                not dest.parent.is_symlink()
                and not dest.is_symlink()
                and dest.is_file()
                and dest.stat().st_size <= 64,
                "missing_private_thread",
            )
            thread = dest.read_text().strip()
        prompt = (
            prompt_file.read_text().strip() if prompt_file else rule["defaultPrompt"]
        )
        osd = rule["osd"]
        watch = rule["visualLog"]
    require(UUID.fullmatch(thread) and 0 < len(prompt) <= 2000, "invalid_route")
    return {"threadId": thread, "prompt": prompt, "osd": osd, "visualLog": watch}


def refresh_rule(root, exe):
    # Applying a new prompt/display policy must not silently change a trusted
    # destination or orphan snapshots waiting for the original binding.
    selected = binding(exe)
    with locked(root):
        p = load_profile(root)
        target = next(
            (
                entry
                for entry in (p, *p.get("additional", []))
                if entry["executable"] == exe
            ),
            None,
        )
        require(
            target is not None and p["threadId"] == selected.pop("threadId"),
            "retarget_required",
        )
        target.update(selected)
        put(root / "profile.json", p)
    return {"state": "updated", "executable": exe, "visualLog": selected["visualLog"]}


def compose_profiles(p, windows, exe, path=None):
    # All secondary bindings inherit the one destination authorized for this
    # session. A PC manifest never supplies a prompt, a thread ID or an alias.
    installed = (windows, *windows.get("additional", []))
    local = (p, *p.get("additional", []))
    require(len(installed) == len(local), "profile_pair_changed")
    for w, m in zip(installed, local):
        require(
            set(w) - {"additional"}
            == {"version", "enabled", "route", "executable", "path"}
            and w["version"] == 1
            and type(w["enabled"]) is bool
            and w["route"] == m["route"]
            and w["executable"] == m["executable"]
            and PureWindowsPath(w["path"]).is_absolute()
            and PureWindowsPath(w["path"]).name.casefold()
            == w["executable"].casefold(),
            "profile_pair_changed",
        )
    if path is None:
        require(any(e["executable"] == exe for e in local[1:]), "secondary_not_found")
        entries = [e for e in local[1:] if e["executable"] != exe]
        extras = [e for e in installed[1:] if e["executable"] != exe]
    else:
        require(
            all(e["executable"].casefold() != exe.casefold() for e in local),
            "duplicate_executable",
        )
        require(
            PureWindowsPath(path).is_absolute()
            and PureWindowsPath(path).name.casefold() == exe.casefold(),
            "wrong_foreground",
        )
        selected = binding(exe)
        require(selected.pop("threadId") == p["threadId"], "different_destination")
        route = secrets.token_hex(16)
        entries = [*local[1:], dict(route=route, executable=exe, **selected)]
        extras = [
            *installed[1:],
            dict(version=1, enabled=True, route=route, executable=exe, path=path),
        ]
    return {**p, "additional": entries}, {**windows, "additional": extras}


def main():
    parser = argparse.ArgumentParser()
    modes = parser.add_subparsers(dest="action", required=True)
    for action in ("refresh-rule", "add-exe", "remove-exe"):
        modes.add_parser(action).add_argument("--exe", required=True)
    for action in ("install", "retarget", "check-rule"):
        sub = modes.add_parser(action)
        sub.add_argument("--exe", required=True)
        sub.add_argument("--thread")
        sub.add_argument("--prompt-file", type=Path)
    for action in ("start", "quit", "update"):
        modes.add_parser(action)
    a = parser.parse_args()
    os.umask(0o077)
    if a.action == "check-rule":
        binding(a.exe)
        print(json.dumps(intent_rule(a.exe), ensure_ascii=False, indent=2))
        return
    if a.action == "refresh-rule":
        print(json.dumps(refresh_rule(STATE, a.exe)))
        return
    pc("health")
    prepare(STATE)
    folder = directory()
    new = a.action == "install"
    if new:
        require(not (STATE / "profile.json").exists(), "already_configured")
    else:
        require(load_profile()["folder"] == folder, "wrong_installation")
    if a.action in ("quit", "start"):
        return run(folder, a.action == "quit")
    with tempfile.TemporaryDirectory(dir=STATE) as d:
        tmp = Path(d)
        if a.action in ("add-exe", "remove-exe"):
            require(EXE.fullmatch(a.exe), "invalid_executable")
            path = foreground(a.exe) if a.action == "add-exe" else None
            transfer(folder, tmp, [f'@get "{folder}/profile.json" existing'])
            with locked(STATE):
                p = load_profile()
                profile, windows = compose_profiles(
                    p, get(tmp / "existing"), a.exe, path
                )
                put(tmp / "profile.json", profile)
                load_profile(tmp)
                data = json.dumps(windows).encode()
                require(len(data) <= 16384, "windows_profile_too_large")
                replace(tmp, folder, "profile.json", data, False)
                put(STATE / "profile.json", profile)
            return
        if a.action in ("install", "retarget"):
            selected = binding(a.exe, a.thread, a.prompt_file)
            path = foreground(a.exe)
            route = secrets.token_hex(16)
            profile = dict(
                version=1,
                route=route,
                executable=a.exe,
                **selected,
                folder=folder,
            )
            windows = dict(
                version=1, route=route, executable=a.exe, path=path, enabled=True
            )
            put(tmp / "profile.json", profile)
            load_profile(tmp)
        if a.action in ("install", "update"):
            binary = ROOT / ".build" / APP
            subprocess.run(
                [
                    sys.executable,
                    str(ROOT / "scripts/verify-windows-pe-subsystem.py"),
                    str(binary),
                    "--expect",
                    "gui",
                ],
                check=True,
            )
            if new:
                transfer(folder, tmp, [f'@mkdir "{folder}"'])
            replace(tmp, folder, APP, binary.read_bytes(), new)
        if a.action in ("install", "retarget"):
            replace(tmp, folder, "profile.json", json.dumps(windows).encode(), new)
            put(STATE / "profile.json", profile)
        if a.action in ("install", "update"):
            run(folder)


if __name__ == "__main__":
    main()
