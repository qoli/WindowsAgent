"""Fetch standard Skill folders. All execution and working state belong to the Harness."""

import argparse
import hashlib
import http.client
import io
import ipaddress
import json
import os
import re
import socket
import stat
import tempfile
import zipfile
from pathlib import Path
from urllib.parse import quote, urlsplit


PRIVATE = tuple(
    ipaddress.ip_network(prefix)
    for prefix in (
        "127.0.0.0/8",
        "10.0.0.0/8",
        "172.16.0.0/12",
        "192.168.0.0/16",
        "100.64.0.0/10",
        "::1/128",
        "fc00::/7",
    )
)
NAME = re.compile(r"[a-z0-9]+(?:-[a-z0-9]+)*")
RESERVED = re.compile(r"(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])(\.|$)")
SHA256 = re.compile(r"[0-9a-f]{64}")
MAX_ARCHIVE = 17 << 20


def digest(data):
    return hashlib.sha256(data).hexdigest()


def check(condition, message):
    if not condition:
        raise ValueError(message)


def rule_path(rule):
    check(
        isinstance(rule, str)
        and rule.lower().endswith(".exe")
        and not RESERVED.match(rule)
        and not any(c in rule for c in "/\\:\0\r\n"),
        "Invalid Rule identity",
    )
    return "/v1/skills/" + quote(rule, safe="$&+:=@-._~")


def validate_catalog(groups):
    check(isinstance(groups, list), "Invalid Skill catalog")
    seen = set()
    for group in groups:
        check(
            isinstance(group, dict) and set(group) == {"id", "skills"}, "Invalid Rule"
        )
        rule = group["id"]
        base = rule_path(rule)
        check(rule.lower() not in seen, "Duplicate Rule")
        seen.add(rule.lower())
        entries = group["skills"]
        check(isinstance(entries, list) and len(entries) <= 32, "Invalid Skill list")
        names = set()
        for entry in entries:
            check(
                isinstance(entry, dict)
                and set(entry) == {"name", "description", "entry", "download", "sha256"}
                and all(isinstance(v, str) for v in entry.values()),
                "Invalid Skill metadata",
            )
            name = entry["name"]
            prefix = base + "/" + name
            check(
                NAME.fullmatch(name)
                and len(name) <= 64
                and name not in names
                and entry["description"].strip()
                and len(entry["description"]) <= 1024
                and entry["entry"] == prefix + "/SKILL.md"
                and entry["download"] == prefix + ".zip"
                and SHA256.fullmatch(entry["sha256"]),
                "Invalid Skill identity or navigation",
            )
            names.add(name)


def members(data, name):
    """Check the complete archive before writing anything to the cache."""
    files = {}
    seen = set()
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        check(len(archive.infolist()) <= 256, "Too many Skill files")
        total = 0
        for item in archive.infolist():
            parts = item.filename.split("/")
            total += item.file_size
            check(
                item.orig_filename == item.filename
                and len(parts) >= 2
                and parts[0] == name
                and item.filename.casefold() not in seen
                and item.compress_type == zipfile.ZIP_STORED
                and total <= 16 << 20
                and stat.S_ISREG(item.external_attr >> 16)
                and all(
                    p
                    and not p.startswith(".")
                    and p == p.strip().rstrip(".")
                    and not any(c in p for c in "\\:\0\r\n")
                    and not RESERVED.match(p)
                    for p in parts
                ),
                "Unsafe Skill archive",
            )
            seen.add(item.filename.casefold())
            files["/".join(parts[1:])] = archive.read(item)
    check("SKILL.md" in files, "Missing Skill guide")
    return files


def materialize(files, parent, name):
    target = parent / name
    parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    if not target.exists() and not target.is_symlink():
        with tempfile.TemporaryDirectory(dir=parent) as tmp:
            stage = Path(tmp) / name
            for member, data in files.items():
                path = stage / member
                path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                with path.open("xb") as handle:
                    handle.write(data)
            stage.rename(target)
    # Never run or silently repair a changed local copy.
    check(target.is_dir() and not target.is_symlink(), "Invalid Skill cache")
    found = set()
    for path in target.rglob("*"):
        check(not path.is_symlink(), "Linked Skill cache member")
        if path.is_dir():
            continue
        member = path.relative_to(target).as_posix()
        check(
            path.is_file()
            and member in files
            and path.stat().st_size == len(files[member])
            and path.read_bytes() == files[member],
            "Skill cache changed",
        )
        found.add(member)
    check(found == files.keys(), "Incomplete Skill cache")
    return target


class Client:
    def __init__(self, origin):
        url = urlsplit(origin)
        check(
            url.scheme == "http"
            and url.hostname
            and url.port
            and url.username is None
            and url.password is None
            and not url.path
            and not url.query
            and not url.fragment,
            "Invalid Companion origin",
        )
        self.host, self.port = url.hostname, url.port
        self.cache_key = digest(origin.encode())

    def get(self, path, expected=None):
        family, kind, proto, _, addr = socket.getaddrinfo(
            self.host, self.port, type=socket.SOCK_STREAM
        )[0]
        check(
            any(ipaddress.ip_address(addr[0]) in block for block in PRIVATE),
            "Companion requires a trusted LAN address",
        )
        with socket.socket(family, kind, proto) as raw:
            raw.settimeout(30)
            raw.connect(addr)
            conn = http.client.HTTPConnection(self.host, self.port)
            conn.sock = raw
            headers = {"Connection": "close"}
            if expected:
                headers["If-Match"] = '"' + expected + '"'
            conn.request("GET", path, headers=headers)
            with conn.getresponse() as response:
                if response.status == 412:
                    raise ValueError("Skill revision changed. Rediscover and review.")
                check(response.status == 200, f"Companion HTTP {response.status}")
                data = response.read(MAX_ARCHIVE + 1)
                check(len(data) <= MAX_ARCHIVE, "Companion response too large")
                if expected:
                    check(digest(data) == expected, "Unreviewed Skill archive")
                return data

    def catalog(self, rule=None):
        doc = json.loads(self.get(rule_path(rule) if rule else "/v1/skills"))
        if rule:
            validate_catalog([doc])
            check(doc["id"] == rule, "Rule identity changed")
        else:
            check(isinstance(doc, dict) and set(doc) == {"rules"}, "Invalid catalog")
            validate_catalog(doc["rules"])
        return doc

    def fetch(self, rule, name, expected, cache):
        check(
            SHA256.fullmatch(expected)
            and NAME.fullmatch(name)
            and not RESERVED.match(name)
            and len(name) <= 64,
            "Expected a Skill name and a reviewed SHA-256",
        )
        path = rule_path(rule) + "/" + name + ".zip"
        parent = cache / self.cache_key / rule / expected
        archive = parent / "package.zip"
        if archive.exists() or archive.is_symlink():
            # A cached revision must still be published by this installation.
            entries = self.catalog(rule)["skills"]
            check(
                any(e["name"] == name and e["sha256"] == expected for e in entries),
                "Skill revision changed. Rediscover and review.",
            )
            check(
                archive.is_file()
                and not archive.is_symlink()
                and archive.stat().st_size <= MAX_ARCHIVE,
                "Invalid Skill archive cache",
            )
            data = archive.read_bytes()
            check(digest(data) == expected, "Cached archive changed")
            return members(data, name), parent
        data = self.get(path, expected)
        files = members(data, name)
        parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(dir=parent) as tmp:
            staged = Path(tmp) / "package.zip"
            staged.write_bytes(data)
            staged.replace(archive)
        return files, parent


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("catalog").add_argument("--rule")
    for op in ("guide", "download"):
        child = commands.add_parser(op)
        child.add_argument("--rule", required=True)
        child.add_argument("--skill", required=True)
        child.add_argument(
            "--sha256", required=True, help="independently reviewed ZIP digest"
        )
    args = parser.parse_args()
    try:
        client = Client(os.environ["WINDOWS_AGENT_COMPANION_ORIGIN"])
        if args.command == "catalog":
            print(json.dumps(client.catalog(args.rule), ensure_ascii=False))
            return
        cache = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache")
        files, parent = client.fetch(
            args.rule, args.skill, args.sha256, cache / "windowsagent/skills"
        )
        if args.command == "guide":
            print(files["SKILL.md"].decode("utf-8"), end="")
            return
        print(materialize(files, parent, args.skill))
    except ValueError as error:
        raise SystemExit(str(error)) from None
    except (OSError, KeyError, http.client.HTTPException, zipfile.BadZipFile) as error:
        raise SystemExit(
            f"Companion download failed ({type(error).__name__})"
        ) from None


if __name__ == "__main__":
    main()
