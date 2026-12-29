"""Install or control only the independent F9 companion in the signed-in session."""

import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path, PureWindowsPath
import re
import secrets
import subprocess
import sys
import tempfile
import time

from channel import (
    CLIENT,
    EXE,
    ID,
    REMOTE,
    ROOT,
    SCRATCH,
    SFTP,
    TransportError,
    decode,
    directory,
    require,
    safe_error,
    status,
)
from windows_companion.artifacts import get, locked
from windows_companion.connection import pc
from windows_companion.frame import CAPTURE

APP = "windows-intent.exe"
PRIVATE = Path.home() / ".local/state/windowsagent"
LEGACY = PRIVATE / "intent"


DEFAULT_OSD = {"preferredPosition": [12, 82], "maxTags": 3}


def stop_legacy(root=LEGACY):
    """One-time shutdown handshake with an idle pre-migration receiver."""
    lock = root / "receiver.lock"
    if not lock.exists():
        return "absent"
    require(
        root.is_dir()
        and not root.is_symlink()
        and not root.stat().st_mode & 0o077
        and lock.is_file()
        and not lock.is_symlink(),
        "private_directory_required",
    )
    with lock.open("rb") as handle:

        def stopped():
            try:
                fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return False
            return True

        with locked(root):
            router = root / "router.json"
            if router.exists():
                require(time.time() - get(router)["at"] >= 40, "legacy_router_active")
            for path in (root / "receipts").glob("*.json"):
                require(
                    get(path)["state"] != "dispatching", "legacy_unconfirmed_delivery"
                )
            if stopped():
                return "stopped"
            stop = root / "stop"
            if not stop.exists():
                stop.touch(mode=0o600, exist_ok=False)
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            if stopped():
                return "stopped"
            time.sleep(0.1)
    raise ValueError("legacy_stop_unconfirmed")


def require_stopped():
    out = pc(
        "exec",
        "run",
        "--executable",
        r"C:\Windows\System32\tasklist.exe",
        "--arg",
        "/FI",
        "--arg",
        "IMAGENAME eq " + APP,
        "--arg",
        "/FO",
        "--arg",
        "CSV",
        "--arg",
        "/NH",
        quiet=True,
    )
    require(
        out["exitCode"] == 0 and out["stdout"]["text"].strip(), "listener_check_failed"
    )
    require(APP not in out["stdout"]["text"].casefold(), "stop_listener_first")


def normalized(v, length):
    return (
        type(v) is list
        and len(v) == length
        and all(type(i) is int and 0 <= i <= 1000 for i in v)
    )


def validate_osd(o):
    require(
        type(o) is dict
        and set(o) == {"preferredPosition", "maxTags"}
        and normalized(o["preferredPosition"], 2)
        and type(o["maxTags"]) is int
        and 0 <= o["maxTags"] <= 3,
        "invalid_osd",
    )
    return o


def foreground(exe):
    # The operator's maintained capture client owns the actual preflight.
    scratch = SCRATCH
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
            with SFTP(folder, SCRATCH) as channel:
                while time.monotonic() < deadline:
                    status = decode(channel.get("F9/status.json", 8192))
                    require(type(status) is dict, "bad_status")
                    stamp = status.get("updatedMs")
                    if (
                        status.get("pid") == pid
                        and type(stamp) is int
                        and abs(stamp / 1000 - time.time()) < 35
                    ):
                        require(
                            status.get("version") == 1
                            and isinstance(status.get("remote"), dict),
                            "bad_status",
                        )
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


def rule_folder(exe, root, *, create=False):
    """Only an exact, unambiguous Windows executable under the Rules root."""
    require(
        EXE.fullmatch(exe)
        and len(exe.encode()) <= 255
        and exe.isprintable()
        and not re.fullmatch(
            r"con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]|conin\$|conout\$",
            exe.partition(".")[0].rstrip(" "),
            re.I,
        ),
        "invalid_executable",
    )
    require(not root.is_symlink() and root.is_dir(), "invalid_rule_root")
    matches = [p.name for p in root.iterdir() if p.name.casefold() == exe.casefold()]
    folder = root / exe
    if create:
        require(not matches, "rule_workspace_exists")
        folder.mkdir()
        return folder
    require(matches == [exe] and not folder.is_symlink(), "invalid_rule_owner")
    owner = folder / "rule.json"
    require(not owner.is_symlink() and owner.is_file(), "invalid_rule_owner")
    deployed = get(owner)
    require(
        type(deployed) is dict
        and type(deployed.get("schemaVersion")) is int
        and deployed["schemaVersion"] == 7,
        "invalid_rule_owner",
    )
    return folder


def init_rule(exe, root=ROOT / "Rules", *, new_workspace=False):
    """Create local files exclusively. Never install or authorize the executable."""
    folder = rule_folder(exe, root, create=new_workspace)
    if new_workspace:
        manifest = {
            "schemaVersion": 7,
            "description": "Foreground identity for Windows F9 screen questions.",
            "runtimeProfiles": {},
            "actions": {},
            "ephemeralActionSequence": {"allowedActions": []},
            "registrations": {},
        }
        with (folder / "rule.json").open("x", encoding="utf-8") as f:
            f.write(json.dumps(manifest, indent=2) + "\n")
        with (folder / "AGENTS.md").open("x", encoding="utf-8") as f:
            f.write(
                "# Windows F9\n\n"
                "This Rule identifies the foreground executable. It declares no Actions.\n"
                "Use the shared `use-windows-intent-f9` skill for a captured batch\n"
                "and `use-windows-intent` for enrollment and policy changes.\n"
            )
    target = folder / "Intent"
    require(not target.is_symlink(), "invalid_intent_directory")
    target.mkdir(exist_ok=True)
    rule = {
        "schemaVersion": 1,
        "kind": "codex-screen-intent",
        "targetExecutable": exe,
        "hotkey": "F9",
        "defaultPrompt": "根據這批畫面和我最近的目標，建議下一步並說明原因。",
        "visualLog": False,
        "osd": DEFAULT_OSD,
    }
    try:
        with (target / "config.json").open("x", encoding="utf-8") as f:
            f.write(json.dumps(rule, ensure_ascii=False, indent=2) + "\n")
    except FileExistsError:
        raise ValueError("intent_rule_exists") from None


def intent_rule(exe, root=ROOT / "Rules"):
    source = rule_folder(exe, root) / "Intent" / "config.json"
    require(
        not source.parent.is_symlink()
        and not source.is_symlink()
        and source.is_file()
        and source.stat().st_size <= 16384,
        "missing_intent_rule",
    )
    rule = get(source)
    require(
        type(rule) is dict
        and set(rule)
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
        and rule["defaultPrompt"].strip()
        and len(rule["defaultPrompt"]) <= 2000
        and "\0" not in rule["defaultPrompt"],
        "invalid_intent_rule",
    )
    validate_osd(rule["osd"])
    return rule


def binding(exe, path, prompt_file=None):
    require(
        EXE.fullmatch(exe)
        and PureWindowsPath(path).is_absolute()
        and PureWindowsPath(path).name.casefold() == exe.casefold(),
        "wrong_foreground",
    )
    if prompt_file:
        require(
            prompt_file.is_file() and prompt_file.stat().st_size <= 16384,
            "invalid_prompt_file",
        )
        prompt = prompt_file.read_text().strip()
        require(0 < len(prompt) <= 2000 and "\0" not in prompt, "invalid_prompt")
        osd, watch = DEFAULT_OSD, False
    else:
        rule = intent_rule(exe)
        prompt, osd, watch = rule["defaultPrompt"], rule["osd"], rule["visualLog"]
    return dict(
        version=1,
        route=secrets.token_hex(16),
        executable=exe,
        path=path,
        enabled=True,
        prompt=prompt,
        osd=osd,
        visualLog=watch,
    )


def profiles(data, legacy=False):
    require(type(data) is dict, "invalid_profile")
    primary = dict(data)
    additional = primary.pop("additional", [])
    require(type(additional) is list, "invalid_profile")
    result = [primary, *additional]
    names, routes = set(), set()
    keys = {"version", "enabled", "route", "executable", "path"}
    if not legacy:
        keys |= {"prompt", "osd", "visualLog"}
    for row in result:
        require(type(row) is dict and set(row) == keys, "invalid_profile")
        exe, path = row["executable"], PureWindowsPath(row["path"])
        require(
            type(row["version"]) is int
            and row["version"] == 1
            and type(row["enabled"]) is bool
            and ID.fullmatch(row["route"])
            and row["route"] not in routes
            and EXE.fullmatch(exe)
            and exe.casefold() not in names
            and path.is_absolute()
            and path.name.casefold() == exe.casefold(),
            "invalid_profile",
        )
        routes.add(row["route"])
        names.add(exe.casefold())
        if not legacy:
            require(
                type(row["prompt"]) is str
                and row["prompt"].strip()
                and len(row["prompt"]) <= 2000
                and "\0" not in row["prompt"]
                and type(row["visualLog"]) is bool,
                "invalid_policy",
            )
            validate_osd(row["osd"])
    return result


def policy_bytes(rows):
    data = dict(rows[0], additional=rows[1:])
    profiles(data)
    raw = json.dumps(data, ensure_ascii=False).encode()
    require(len(raw) <= 128 << 10, "windows_profile_too_large")
    return raw


def migrate_profile(data):
    # Import only reviewed executable paths. Never copy destinations, keys,
    # queued images, documents or credentials from the previous sender.
    rows = []
    for old in profiles(data, legacy=True):
        entry = binding(old["executable"], old["path"])
        entry["enabled"] = old["enabled"]
        rows.append(entry)
    return policy_bytes(rows)


def existing(folder, tmp, name):
    transfer(folder, tmp, [f'@get "{folder}/{name}" existing'])
    return get(tmp / "existing")


def describe_profiles(data, root=ROOT / "Rules"):
    """Compare configuration without returning private paths, prompts or routes."""
    result = []
    for i, row in enumerate(profiles(data)):
        try:
            rule = intent_rule(row["executable"], root)
            same = (
                row["prompt"] == rule["defaultPrompt"]
                and row["osd"] == rule["osd"]
                and row["visualLog"] == rule["visualLog"]
            )
            workspace = "matches" if same else "different"
        except (ValueError, OSError) as exc:
            workspace = safe_error(exc)
        result.append(
            dict(
                executable=row["executable"],
                primary=i == 0,
                enabled=row["enabled"],
                osd=row["osd"],
                visualLog=row["visualLog"],
                workspace=workspace,
            )
        )
    return result


def deploy(folder, tmp, args):
    action = args.action
    require_stopped()
    binary = ROOT / ".build" / APP
    if action in ("install", "migrate", "update"):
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
    if action == "install":
        data = policy_bytes([binding(args.exe, foreground(args.exe), args.prompt_file)])
        transfer(folder, tmp, [f'@mkdir "{folder}"'])
    elif action == "migrate":
        data = migrate_profile(existing(folder, tmp, "profile.json"))
    else:
        rows = profiles(existing(folder, tmp, "F9/profile.json"))
        if action != "update":
            with SFTP(folder, tmp) as channel:
                channel.require_inactive()
            index = next(
                (
                    i
                    for i, p in enumerate(rows)
                    if p["executable"].casefold() == args.exe.casefold()
                ),
                None,
            )
            if action == "add-exe":
                require(index is None, "duplicate_executable")
                rows.append(binding(args.exe, foreground(args.exe), args.prompt_file))
            elif action == "remove-exe":
                require(index is not None and index > 0, "secondary_not_found")
                del rows[index]
            elif action == "refresh-rule":
                require(index is not None, "unknown_executable")
                old = rows[index]
                rows[index] = binding(old["executable"], old["path"], args.prompt_file)
                rows[index]["enabled"] = old["enabled"]
            data = policy_bytes(rows)
    new = action in ("install", "migrate")
    if new:
        transfer(folder, tmp, [f'@mkdir "{folder}/F9"'])
    if action != "update":
        replace(tmp, folder, "F9/profile.json", data, new)
    if action in ("install", "migrate", "update"):
        replace(tmp, folder, APP, binary.read_bytes(), action == "install")
    print("Files verified. Listener not started.")
    if action != "update":
        print(
            'Run tools/windows_intent/pc.sh connect-remote --thread "$THREAD_ID" on the Harness to review and bind.'
        )


def main():
    parser = argparse.ArgumentParser()
    modes = parser.add_subparsers(dest="action", required=True)
    init = modes.add_parser(
        "init-rule", help="Create an offline F9 policy without overwriting files"
    )
    init.add_argument("--exe", required=True)
    init.add_argument(
        "--new-workspace",
        action="store_true",
        help="Also create a new identity-only Rule v7 workspace for an unknown EXE",
    )
    modes.add_parser("list-exe", help="Compare installed F9 policies with local Rules")
    for action in ("install", "check-rule", "add-exe", "remove-exe", "refresh-rule"):
        sub = modes.add_parser(action)
        sub.add_argument("--exe", required=True)
        if action in ("install", "add-exe", "refresh-rule"):
            sub.add_argument("--prompt-file", type=Path)
    for action in (
        "start",
        "quit",
        "status",
        "migrate",
        "update",
        "stop-legacy",
    ):
        modes.add_parser(action)
    check = modes.add_parser(
        "check-remote",
        help="Verify the saved policy and live conversation without sending a turn",
    )
    check.add_argument("--thread", required=True)
    check.set_defaults(lan=False)
    for action in (
        "setup-remote",
        "enroll-remote",
        "pair-remote",
        "bind-remote",
        "connect-remote",
    ):
        op = modes.add_parser(action)
        op.add_argument(
            "--lan",
            action="store_true",
            default=action == "connect-remote",
            required=action in ("pair-remote", "bind-remote"),
            help="Serve a temporary HTTP page on the trusted Windows LAN",
        )
        if action in ("bind-remote", "connect-remote"):
            op.add_argument("--thread", required=True)
    args = parser.parse_args()
    os.umask(0o077)
    if args.action == "stop-legacy":
        print(json.dumps({"legacyReceiver": stop_legacy()}))
        return
    if args.action in ("init-rule", "check-rule"):
        if args.action == "init-rule":
            init_rule(args.exe, new_workspace=args.new_workspace)
        print(json.dumps(intent_rule(args.exe), ensure_ascii=False, indent=2))
        return
    pc("health")
    SCRATCH.mkdir(mode=0o700, parents=True, exist_ok=True)
    folder = directory()
    if args.action in ("quit", "start"):
        return run(folder, args.action == "quit")
    if args.action == "status":
        with SFTP(folder, SCRATCH) as channel:
            health = status(channel)
            print(json.dumps(health))
        return
    # Deployment may read an existing private Windows profile and custom
    # prompt. Do not stage those under the public checkout, even transiently.
    PRIVATE.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(not PRIVATE.is_symlink(), "private_directory_required")
    if args.action in (
        "setup-remote",
        "enroll-remote",
        "pair-remote",
        "bind-remote",
        "connect-remote",
        "check-remote",
    ):
        from authorization import authorize

        require_stopped()
        return authorize(
            folder,
            PRIVATE,
            APP,
            args.action,
            lan=args.lan,
            thread=getattr(args, "thread", None),
        )
    with tempfile.TemporaryDirectory(dir=PRIVATE, prefix="f9-install-") as d:
        if args.action == "list-exe":
            data = existing(folder, Path(d), "F9/profile.json")
            print(json.dumps(describe_profiles(data), ensure_ascii=False, indent=2))
            return
        deploy(folder, Path(d), args)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps({"error": safe_error(exc)}))
        sys.exit(1)
