"""One-shot Windows F9 inspection. No daemon, routing, pairing or mailbox."""

from pathlib import Path, PureWindowsPath
import hashlib
import json
import os
import re
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from windows_companion.artifacts import ID, UUID, decode, require
from windows_companion.connection import (
    CLIENT as CLIENT,
    SFTP as Channel,
    TransportError,
    app_data,
)

ROOT = Path(__file__).resolve().parents[2]
SCRATCH = ROOT / ".scratch" / "windows-intent"
REMOTE = re.compile(r'/[A-Za-z]:/[^\\\r\n"\x00*?\[\]]+/WindowsIntent')
EXE = re.compile(r'[^/\\:"<>|?*\x00-\x1f]{1,220}\.exe', re.I)
SHA = re.compile(r"[0-9a-f]{64}")


class SFTP(Channel):
    directories = REMOTE
    files = re.compile(
        r"F9/(?:status\.json|index\.json|queue\.json|receipts/[0-9a-f]{32}\.json|frames/[0-9a-f]{32}\.jpg)"
    )

    def require_inactive(self):
        """Check authoritative markers before replacing an enrolled policy."""
        entries = self._send(f'@ls -1 "{self.directory}/F9"').decode().splitlines()
        names = {name.rsplit("/", 1)[-1] for name in entries}
        require("profile.json" in names, "invalid_profile")
        if "index.json" not in names:
            require("queue" not in names, "missing_index")
            return
        index = decode(self.get("F9/index.json", 256 << 10))
        require(index["version"] == 1 and len(index["batches"]) <= 90, "invalid_index")
        entries = (
            self._send(f'@ls -1 "{self.directory}/F9/queue"').decode().splitlines()
        )
        names = {name.rsplit("/", 1)[-1] for name in entries}
        for batch in index["batches"]:
            bid = batch["id"]
            require(ID.fullmatch(bid), "invalid_index")
            if batch["state"] in ("ready", "open"):
                markers = {name for name in names if name.startswith(bid + ".")}
                require(
                    markers in ({bid + ".done"}, {bid + ".cancelled"}), "active_batches"
                )

    def watch_file(self, name, data):
        require(
            re.fullmatch(r"[0-9a-f]{32}(?:-[0-9a-f]{32}\.jpg|\.json)", name)
            and 0 < len(data) <= (8192 if name.endswith(".json") else 32 << 20),
            "invalid_watch_file",
        )
        source = Path(self.tmp.name) / "reference"
        source.write_bytes(data)
        path = self.directory + "/F9/watch/" + name
        self._send('@put reference "' + path + '.part"')
        self._send(f'@rename "{path}.part" "{path}"')

    def remove_reference(self, bid, image):
        require(ID.fullmatch(bid) and ID.fullmatch(image), "invalid_watch_file")
        self._send(f'@rm "{self.directory}/F9/watch/{bid}-{image}.jpg"')


def directory():
    folder = app_data(quiet=True) / "WindowsIntent"
    remote = "/" + folder.as_posix()
    require(
        folder.is_absolute() and REMOTE.fullmatch(remote) and ".." not in folder.parts,
        "unexpected_session_folder",
    )
    return remote


def safe_error(exc):
    if isinstance(exc, (ValueError, TransportError)) and re.fullmatch(
        r"[a-zA-Z0-9_]{1,64}", str(exc)
    ):
        return str(exc)
    return type(exc).__name__


def status(channel):
    data = decode(channel.get("F9/status.json", 8192))
    require(
        data["version"] == 1
        and type(data["updatedMs"]) is int
        and abs(time.time() - data["updatedMs"] / 1000) < 35
        and data["registration"] != "stopped"
        and isinstance(data["remote"], dict),
        "listener_offline",
    )
    return data


def frame_digest(batch):
    # Match Go intent.Frame field order independently of index formatting.
    keys = (
        "id",
        "pressedMs",
        "observedMs",
        "cursor",
        "width",
        "height",
        "bytes",
        "sha256",
    )
    frames = []
    for frame in batch["frames"]:
        row = {key: frame[key] for key in keys}
        if row["cursor"] is not None:
            row["cursor"] = {k: row["cursor"][k] for k in ("x", "y")}
        frames.append(row)
    encoded = json.dumps(frames, separators=(",", ":")).encode()
    return hashlib.sha256(batch["rule"]["id"].encode() + b"\0" + encoded).hexdigest()


def batch_access(channel, bid, *, followup=False, latest=False):
    """Read the exact sent batch. The account and binding remain on Windows."""
    thread = os.environ.get("CODEX_THREAD_ID", "")
    require(ID.fullmatch(bid) and UUID.fullmatch(thread), "invalid_f9_destination")
    health = status(channel)
    r = decode(channel.get(f"F9/receipts/{bid}.json", 8192))
    require(
        r["batch"] == bid
        and r["threadHash"] == hashlib.sha256(thread.encode()).hexdigest()
        and r["state"] in ("dispatching", "answering")
        and UUID.fullmatch(r["clientId"]),
        "wrong_or_closed_answer",
    )
    queue = decode(channel.get("F9/queue.json", 16384))
    index = decode(channel.get("F9/index.json", 256 << 10))
    require(
        index["version"] == queue["version"] == 1
        and len(index["batches"]) <= 90
        and queue["states"].get(bid) in ("waiting", "dispatching", "answering"),
        "inactive_batch",
    )
    matches = [b for b in index["batches"] if b["id"] == bid]
    require(len(matches) == 1, "unknown_batch")
    b = matches[0]
    require(
        b["state"] == "ready"
        and ID.fullmatch(b["binding"])
        and b["binding"] == r["binding"]
        and ID.fullmatch(b["route"])
        and b["route"] == r["route"]
        and EXE.fullmatch(b["rule"]["id"])
        and SHA.fullmatch(b["rule"]["generation"])
        and 0 < len(b["frames"]) <= 90,
        "invalid_batch",
    )
    if "framesHash" in r:
        require(r["framesHash"] == frame_digest(b), "changed_frame_manifest")
    if followup or latest:
        require(
            r["state"] == "answering"
            and (not followup or r["visualLog"] is True)
            and health["last"]["batch"] == bid
            and health["last"]["state"] == "ready"
            and queue["states"].get(bid) == "answering"
            and queue["index"] == index["revision"],
            "inactive_followup" if followup else "inactive_task",
        )
    return r, b


def pc_path(value):
    path = PureWindowsPath(value)
    require(
        path.is_absolute()
        and path.parent.parts[-3:] == ("WindowsIntent", "F9", "frames")
        and path.suffix == ".jpg"
        and ID.fullmatch(path.stem)
        and ".." not in path.parts
        and str(path) == value,
        "invalid_pc_frame_path",
    )
    remote = "/" + path.parents[2].as_posix()
    require(REMOTE.fullmatch(remote), "invalid_pc_frame_path")
    return remote, path.stem
