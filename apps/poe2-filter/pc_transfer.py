"""Optional explicit SFTP publication, using an explicitly configured batch client."""

import os
import re
import subprocess
import tempfile
import uuid
from pathlib import Path

from build import TARGET
from market import require

PREVIOUS = "Ange-T15-Bases-v2.filter"


def transfer(body, allowed):
    client = Path(os.environ.get("POE2_FILTER_SFTP", ""))
    require(
        client.is_absolute() and client.is_file() and os.access(client, os.X_OK),
        "SFTP client must be an absolute path to a configured executable",
    )

    def batch(cmd):
        p = subprocess.run(
            [str(client), "-q", "-b", "-"],
            input=cmd + "\n",
            text=True,
            capture_output=True,
            timeout=40,
        )
        require(p.returncode == 0, "WindowsAgent SFTP failed; no game configuration was requested")
        return [x.strip() for x in p.stdout.splitlines() if x.strip() and not x.startswith("sftp>")]

    roots = batch("ls -1 /c:/Users/*/Documents/My\\ Games/Path\\ of\\ Exile\\ 2/" + PREVIOUS)
    choices = [z.rsplit("/", 1)[0] for z in roots if z.endswith("/" + PREVIOUS)]
    require(
        len(choices) == 1
        and re.fullmatch('/[cC]:/Users/[^/"\r\n]+/Documents/My Games/Path of Exile 2', choices[0]),
        "Expected one existing PoE2 directory containing v2",
    )
    cd = 'cd "' + choices[0] + '"\n'
    with tempfile.TemporaryDirectory(prefix="ange-") as tmp:
        root = Path(tmp)
        local = root / "local.filter"
        require(not any(x in str(local) for x in '"\n\r'), "bad local temporary directory")

        def get(name):
            out = root / "remote.filter"
            batch(cd + 'get "' + name + '" "' + str(out) + '"')
            return out.read_bytes()

        def current():
            files = [v.rsplit("/", 1)[-1] for v in batch(cd + "ls -1")]
            if TARGET in files:
                return get(TARGET)
            require(
                TARGET.lower() not in {k.lower() for k in files},
                "unexpected case of existing filter filename",
            )
            return None

        before = current()
        if before == body:
            return "already verified"
        require(
            before is None or before in allowed,
            "Windows NS4.5 differs from managed copies; preserved",
        )
        v2 = get(PREVIOUS)
        local.write_bytes(body)
        stage = "AngeT15-" + uuid.uuid4().hex + ".part"
        batch(cd + 'put "' + str(local) + '" "' + stage + '"')
        require(get(stage) == body, "SFTP staging read-back mismatch")
        require(current() == before, "NS4.5 changed during publication; preserved")
        batch(cd + 'rename "' + stage + '" "' + TARGET + '"')
        require(get(TARGET) == body and get(PREVIOUS) == v2, "publication read-back failed")
    return "new file verified" if before is None else "managed NS4.5 replaced and verified"
