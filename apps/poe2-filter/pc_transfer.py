"""Verify versioned Windows deliveries before retiring unselected, byte-identical copies."""

import json
import os
import re
import subprocess
import tempfile
import uuid
from pathlib import Path

from market import require
from versions import BLUE12, filename, number_of, sha

CONFIG = "poe2_production_Config.ini"
RECEIPT = "Windows-versions.json"
BLUE_ALIAS = "Ange-T15-NS4.5-Blue12E.filter"


def selected(data):
    """Only the selection and last successful load leave this function."""
    encoding = "utf-16" if data[:2] in (b"\xff\xfe", b"\xfe\xff") else "utf-8-sig"
    keys = {"item_filter", "item_filter_loaded_successfully"}
    values = {}
    for line in data.decode(encoding).splitlines():
        key, sep, value = line.partition("=")
        if sep and key.strip() in keys:
            key = key.strip()
            require(key not in values, "ambiguous Windows filter selection")
            name = re.split(r"[/\\]", value.strip().strip('"'))[-1].casefold()
            values[key] = name.removesuffix(".filter") + ".filter" if name else ""
    require(values.keys() == keys, "unknown Windows filter selection")
    return set(values.values()) - {""}


class WindowsFolder:
    def __init__(self, scratch):
        self.client = Path(os.environ.get("POE2_FILTER_SFTP", ""))
        require(
            self.client.is_absolute() and self.client.is_file() and os.access(self.client, os.X_OK),
            "SFTP client must be an absolute path to a configured executable",
        )
        self.local = scratch / "payload"
        require(not any(x in str(self.local) for x in '"\n\r'), "bad SFTP temporary directory")
        self.cd = ""
        roots = self.batch(r"ls -1 /c:/Users/*/Documents/My\ Games/Path\ of\ Exile\ 2/" + CONFIG)
        paths = [z.rsplit("/", 1)[0] for z in roots if z.endswith("/" + CONFIG)]
        require(
            len(paths) == 1
            and re.fullmatch(
                '/[cC]:/Users/[^/"\r\n]+/Documents/My Games/Path of Exile 2', paths[0]
            ),
            "Expected one Windows PoE2 configuration directory",
        )
        self.cd = 'cd "' + paths[0] + '"\n'

    def batch(self, cmd):
        p = subprocess.run(
            [str(self.client), "-q", "-b", "-"],
            input=self.cd + cmd + "\n",
            text=True,
            capture_output=True,
            timeout=40,
        )
        require(p.returncode == 0, "WindowsAgent SFTP failed")
        return [x.strip() for x in p.stdout.splitlines() if x.strip() and not x.startswith("sftp>")]

    def names(self):
        return {z.rsplit("/", 1)[-1] for z in self.batch("ls -1")}

    def read(self, name):
        require(re.fullmatch(r"[A-Za-z0-9_.-]+", name), "invalid SFTP file")
        self.local.unlink(missing_ok=True)
        self.batch(f'get "{name}" "{self.local}"')
        data = self.local.read_bytes()
        self.local.unlink()
        return data

    def selection(self):
        return selected(self.read(CONFIG))

    def add(self, name, body):
        number_of(name)
        stage = "AngeT15-" + uuid.uuid4().hex + ".part"
        self.local.write_bytes(body)
        self.batch(f'put "{self.local}" "{stage}"')
        try:
            require(self.read(stage) == body, "SFTP staging read-back mismatch")
            require(
                name.casefold() not in {n.casefold() for n in self.names()},
                "file changed during SFTP",
            )
            self.batch(f'rename "{stage}" "{name}"')
        except BaseException:
            if stage in self.names():
                self.batch(f'rm "{stage}"')
            raise
        require(self.read(name) == body, "SFTP read-back mismatch")

    def retire(self, name, expected):
        require(name == BLUE_ALIAS or number_of(name), "unknown Windows version")
        require(name.casefold() not in self.selection(), "selection changed during cleanup")
        require(self.read(name) == expected, "Windows NS4.5 differs from managed version")
        self.batch(f'rm "{name}"')


def sync(remote, editions, known):
    """The receipt contains the last verified pair, independent of local-only updates."""
    require(1 <= len(editions) <= 2, "expected one or two local editions")
    for name in editions:
        number_of(name)
    for name, digest in known.items():
        if name == BLUE_ALIAS:
            require(digest == BLUE12, "wrong legacy digest")
        else:
            number_of(name)
        require(re.fullmatch("[0-9a-f]{64}", digest), "bad Windows receipt")
    names = remote.names()
    active = remote.selection()
    # Neither an old receipt nor an older toolkit can authorize removing a newer version.
    highest = max(map(number_of, editions))
    require(
        not any(
            int(m[1]) > highest
            for n in names
            if (m := re.fullmatch(r"Ange-T15-v([0-9]{3,9})\.filter", n, re.I))
        ),
        "Windows has a newer release",
    )
    expected = dict(known)
    for name, data in editions.items():
        require(name not in known or known[name] == sha(data), "version number already used")
        expected[name] = sha(data)
    expected[BLUE_ALIAS] = BLUE12
    before = {}
    for name in expected:
        if name not in names:
            require(
                name.casefold() not in {n.casefold() for n in names},
                "Windows filename case changed",
            )
            continue
        before[name] = remote.read(name)
        require(
            sha(before[name]) == expected[name],
            "Windows NS4.5 differs from managed copies; preserved",
        )
    pinned = {n: data for n, data in before.items() if n.casefold() in active}
    desired = {}
    for name, data in editions.items():
        alias = BLUE_ALIAS if name == filename(5) and BLUE_ALIAS in pinned else name
        desired[alias] = data
    # Keep the selected file in the second slot until the player switches.
    keep = dict(pinned)
    for name, data in desired.items():
        if len(keep) < 2 or name in keep:
            keep[name] = data
    require(next(iter(desired)) in keep, "both Windows slots are in use")
    for name, data in keep.items():
        if name not in before:
            remote.add(name, data)
    require(
        all(remote.read(n) == data for n, data in keep.items()), "Windows pair read-back failed"
    )
    removed = sorted(before.keys() - keep.keys())
    for name in removed:
        remote.retire(name, before[name])
    final = remote.names()
    require(
        not set(removed) & final
        and set(keep) <= final
        and all(remote.read(n) == data for n, data in keep.items()),
        "Windows retention read-back failed",
    )
    return dict(
        verified=True,
        status="versions verified",
        files=sorted(keep),
        protected=bool(set(pinned) - set(editions)),
        removed=removed,
    ), {k: sha(v) for k, v in keep.items()}


def transfer(root, editions):
    from update import atomic, serialized

    path = root / RECEIPT
    require(not path.is_symlink(), "Windows receipt is a link")
    known = json.loads(path.read_bytes()) if path.exists() else {}
    with tempfile.TemporaryDirectory(prefix="ange-") as tmp:
        result, kept = sync(WindowsFolder(Path(tmp)), editions, known)
    atomic(path, serialized(kept))
    return result
