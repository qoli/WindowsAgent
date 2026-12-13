"""Pair with one session. No redirects, persistent account data or downloaded code."""

import argparse
import hashlib
import hmac
import http.client
import http.server
import ipaddress
import json
import os
import re
import secrets
import socket
import ssl
import sys
import time
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


def digest(data):
    return hashlib.sha256(data).hexdigest()


PROFILE = "poe2.profile@1.0.0"
IDENTITY = re.compile(r"[a-z0-9]+(?:[.-][a-z0-9]+)*")
OPERATION = re.compile(r"[a-z][a-z0-9-]+")
PIN = re.compile(r"[0-9a-f]{64}")
METADATA = {"id", "version", "description", "effects", "requiresForeground"}


def validate_review(ready, reviewed):
    """Only an independent local build can authorize a catalog or legacy bundle."""
    fields = {"bundleSha256", "catalogSha256"}.intersection(ready)
    if len(fields) != 1 or not PIN.fullmatch(reviewed):
        raise SystemExit("Invalid Skill review metadata")
    key = fields.pop()
    value = ready[key]
    if (
        not isinstance(value, str)
        or not PIN.fullmatch(value)
        or not hmac.compare_digest(reviewed, value)
    ):
        raise SystemExit("Unreviewed Skill bundle or catalog")
    return key == "catalogSha256"


def selection(meta):
    return meta["id"] + "@" + meta["version"]


def validate_catalog(doc, multi):
    if (
        not isinstance(doc, dict)
        or type(doc.get("protocol")) is not int
        or doc["protocol"] != 1
    ):
        raise SystemExit("Unsupported Skill catalog")
    fields = {"protocol", "skills", "accountSkill"} if multi else {"protocol", "skills"}
    if set(doc) != fields:
        raise SystemExit("Unexpected Skill catalog fields")
    entries = doc.get("skills")
    if not isinstance(entries, list) or not (
        2 <= len(entries) <= 16 if multi else len(entries) == 1
    ):
        raise SystemExit("Unsupported Skill catalog")
    seen = set()
    for meta in entries:
        expected = METADATA | ({"bundleSha256"} if multi else set())
        if not isinstance(meta, dict) or set(meta) != expected:
            raise SystemExit("Invalid Skill metadata")
        if (
            any(
                not isinstance(meta[k], str)
                or len(meta[k]) > 64
                or not IDENTITY.fullmatch(meta[k])
                for k in ("id", "version")
            )
            or meta["id"] in seen
        ):
            raise SystemExit("Invalid or duplicate Skill identity")
        seen.add(meta["id"])
        if (
            not isinstance(meta["description"], str)
            or not meta["description"].strip()
            or len(meta["description"].encode()) > 1024
        ):
            raise SystemExit("Invalid Skill description")
        if (
            meta["effects"] != ["account.read"]
            or meta["requiresForeground"] is not False
        ):
            raise SystemExit("Unsupported effects")
        if multi and (
            not isinstance(meta["bundleSha256"], str)
            or not PIN.fullmatch(meta["bundleSha256"])
        ):
            raise SystemExit("Invalid Skill digest")
    if multi and (
        not isinstance(doc.get("accountSkill"), str) or doc["accountSkill"] not in seen
    ):
        raise SystemExit("Invalid account Skill")
    return doc


class Client:
    def __init__(self, directory, accepted=None):
        ready = json.loads((directory / "ready.json").read_text())
        self.secret = (directory / "secret").read_text().strip()
        self.pin = ready["certificateSha256"]
        self.bundle = (directory / "reviewed.sha256").read_text().strip()
        self.multi = validate_review(ready, self.bundle)
        self.address = ready["address"]
        self.accepted = accepted
        self.connection = None
        if ready["reverse"] != (accepted is not None):
            raise SystemExit("Incorrect transport mode")

    def request(self, path, payload=None, *, expected=None):
        # The trusted bootstrap pins the exact ephemeral DER leaf before we
        # send HTTP headers. No system CA or alternate certificate is accepted.
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        ctx.check_hostname = False
        ctx.verify_mode = ssl.CERT_NONE
        ctx.minimum_version = ssl.TLSVersion.TLSv1_3
        conn = self.connection or http.client.HTTPSConnection(
            self.address, timeout=25, context=ctx
        )
        try:
            if self.accepted is None:
                conn.connect()
            elif self.connection is None:
                self.accepted.settimeout(30)
                conn.sock = ctx.wrap_socket(self.accepted)
                self.connection = conn
            elif conn.sock is None:
                raise SystemExit("Session disconnected")
            if not hmac.compare_digest(digest(conn.sock.getpeercert(True)), self.pin):
                raise SystemExit("Companion certificate mismatch")
            conn.auto_open = False
            body = None if payload is None else json.dumps(payload).encode()
            conn.request(
                "GET" if body is None else "POST",
                path,
                body,
                {
                    "Authorization": "Bearer " + self.secret,
                    "Content-Type": "application/json",
                },
            )
            response = conn.getresponse()
            data = response.read(2**22 + 1)
            if len(data) > 2**22:
                raise SystemExit("Response too large")
            if response.status != 200:
                raise SystemExit(json.dumps(json.loads(data)))
            if expected is not None and not hmac.compare_digest(digest(data), expected):
                raise SystemExit("Unreviewed Skill bundle or catalog")
            return json.loads(data)
        finally:
            if self.accepted is None:
                conn.close()

    def _catalog(self):
        data = self.request("/v1/skills", expected=self.bundle if self.multi else None)
        return validate_catalog(data, self.multi)

    def discover(self):
        doc = self._catalog()
        if not self.multi:
            # Legacy sessions pin the guide bytes, not the catalog metadata.
            self._fetch(doc["skills"][0])
        return doc

    def _fetch(self, meta):
        base = "/v1/skills/{id}/versions/{version}".format(**meta)
        pin = meta["bundleSha256"] if self.multi else self.bundle
        skill = self.request(base, expected=pin)
        if not isinstance(skill, dict) or any(
            skill.get(k) != meta[k] for k in METADATA
        ):
            raise SystemExit("Skill metadata changed")
        ops = skill.get("operations")
        if (
            not isinstance(skill.get("SKILL.md"), str)
            or not skill["SKILL.md"].strip()
            or not isinstance(ops, dict)
            or not 1 <= len(ops) <= 64
        ):
            raise SystemExit("Invalid Skill bundle")
        for name, op in ops.items():
            if (
                len(name) > 64
                or not OPERATION.fullmatch(name)
                or not isinstance(op, dict)
                or not all(
                    isinstance(op.get(k), dict) for k in ("inputSchema", "outputSchema")
                )
            ):
                raise SystemExit("Invalid Skill operation")
        return base, skill

    def select(self, selector=PROFILE, *, account=False):
        doc = self._catalog()
        for meta in doc["skills"]:
            if selection(meta) == selector:
                if account and doc.get("accountSkill", meta["id"]) != meta["id"]:
                    raise SystemExit("Account Skill mismatch")
                base, skill = self._fetch(meta)
                return doc, base, skill
        raise SystemExit("SKILL_VERSION_OR_OPERATION_UNAVAILABLE")

    def load(self, selector=PROFILE):
        _, base, skill = self.select(selector)
        return base, skill

    def operation(self, path, payload, selector):
        if not isinstance(payload, dict):
            raise SystemExit("Operation requires a JSON object")
        reply = self.request(path, payload)
        if (
            not isinstance(reply, dict)
            or not isinstance(reply.get("requestId"), str)
            or not reply["requestId"]
            or not isinstance(reply.get("result"), dict)
            or (reply.get("skillId"), reply.get("version"))
            != tuple(selector.split("@"))
        ):
            raise SystemExit("Skill identity changed or invalid operation response")
        return reply

    def invoke(self, operation, payload, selector=PROFILE):
        base, skill = self.load(selector)
        if operation not in skill["operations"]:
            raise SystemExit("Undeclared operation")
        return self.operation(base + "/operations/" + operation, payload, selector)


def login(client, config):
    class Callback(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass  # A callback request contains a one-time code.

        def do_GET(self):
            target = urlsplit(self.path)
            params = parse_qs(target.query)
            if target.path != "/callback" or params.get("state") != [state]:
                self.send_error(400, "Invalid authorization callback")
                return
            if "error" in params or len(params.get("code", [])) != 1:
                self.server.denied = True
                self.send_error(400, "Authorization unsuccessful")
                return
            self.server.code = params["code"][0]
            self.send_response(200)
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            self.wfile.write(
                b"Callback received. Check the Companion client for authorization status."
            )

    with http.server.HTTPServer(("127.0.0.1", config["port"]), Callback) as server:
        server.code = None
        server.denied = False
        url = client.operation("/v1/account/begin", config, PROFILE)["result"]["url"]
        target = urlsplit(url)
        params = parse_qs(target.query)
        if (
            target.netloc != "www.pathofexile.com"
            or target.scheme != "https"
            or target.path != "/oauth/authorize"
            or params["scope"] != ["account:characters"]
            or params["client_id"] != [config["clientId"]]
            or params["code_challenge_method"] != ["S256"]
            or params["redirect_uri"] != [f"http://127.0.0.1:{config['port']}/callback"]
        ):
            raise SystemExit("Unexpected OAuth request")
        (state,) = params["state"]
        print(url, file=sys.stderr, flush=True)
        deadline = time.monotonic() + 290
        while not server.code and time.monotonic() < deadline:
            server.timeout = 2
            server.handle_request()
            if server.denied:
                raise SystemExit("GGG authorization denied")
        if not server.code:
            raise SystemExit("Callback timeout")
        return client.operation(
            "/v1/account/finish", {"code": server.code, "state": state}, PROFILE
        )


def run(client, directory, command, operation=None, payload=None, selector=PROFILE):
    if selector != PROFILE and command not in ("guide", "invoke"):
        raise SystemExit("Explicit Skill selection requires guide or invoke")
    if command == "catalog":
        return client.discover()
    if command == "guide":
        return client.load(selector)[1]
    if command == "status":
        client.select(PROFILE, account=True)
        return client.operation("/v1/account/status", {}, PROFILE)
    if command == "login":
        client.select(PROFILE, account=True)
        return login(client, json.loads((directory / "app.json").read_text()))
    if command == "invoke":
        return client.invoke(operation, payload, selector)
    raise SystemExit("Expected catalog, guide, status, login, invoke or quit")


def session(directory, bind):
    address = ipaddress.IPv4Address(bind)
    if not any(
        address in ipaddress.ip_network(block)
        for block in (
            "127.0.0.0/8",
            "10.0.0.0/8",
            "172.16.0.0/12",
            "192.168.0.0/16",
            "100.64.0.0/10",
        )
    ):
        raise SystemExit("Expected a private IPv4 receiver address")
    if (directory / "ready.json").exists():
        raise SystemExit("Use a new session directory without stale metadata")
    with socket.create_server((bind, 0), family=socket.AF_INET) as server:
        server.settimeout(120)
        print(f"Waiting on {bind}:{server.getsockname()[1]}", flush=True)
        accepted, _ = server.accept()
    with accepted:
        deadline = time.monotonic() + 6
        while not (directory / "ready.json").exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        if not (directory / "ready.json").exists():
            raise SystemExit("Timeout waiting for trusted pairing metadata")
        client = Client(directory, accepted)
        try:
            print(json.dumps(client.discover()), flush=True)
            commands(client, directory)
        finally:
            if client.connection:
                client.connection.close()


def commands(client, directory):
    for line in sys.stdin:
        if line.strip() == "quit":
            return
        try:
            args = line.strip().split(maxsplit=2)
            if not args:
                continue
            selector = PROFILE
            if args[0] in ("guide", "invoke") and len(args) > 1 and "@" in args[1]:
                selector = args[1]
                args = [args[0]] + (args[2].split(maxsplit=1) if len(args) == 3 else [])
            if args[0] == "invoke":
                if len(args) != 3:
                    raise ValueError("Expected invoke [id@version] <operation> <JSON>")
                args[2] = json.loads(args[2])
            elif len(args) != 1:
                raise ValueError("Unexpected arguments")
            print(
                json.dumps(
                    run(client, directory, *args, selector=selector), ensure_ascii=False
                ),
                flush=True,
            )
        except (SystemExit, ValueError) as e:
            print(str(e), file=sys.stderr, flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("directory", type=Path)
    parser.add_argument(
        "command",
        choices=["session", "init", "catalog", "guide", "status", "login", "invoke"],
    )
    parser.add_argument("operation", nargs="?")
    parser.add_argument("--skill", metavar="ID@VERSION")
    args = parser.parse_args()
    if args.skill is not None and (
        not args.skill or args.command not in ("guide", "invoke")
    ):
        parser.error("--skill requires guide or invoke")
    if (
        args.command == "invoke"
        and not args.operation
        or args.command not in ("invoke", "session")
        and args.operation is not None
    ):
        parser.error(
            "expected an operation for invoke or a receiver address for session"
        )
    directory = args.directory
    if args.command == "init":
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        secret = secrets.token_hex(32)
        with open(
            directory / "secret", "x", opener=lambda p, f: os.open(p, f, 0o600)
        ) as file:
            file.write(secret)
        print(digest(secret.encode()))
        return
    if args.command == "session":
        return session(directory, args.operation or "127.0.0.1")
    client = Client(directory)
    payload = json.load(sys.stdin) if args.command == "invoke" else None
    result = run(
        client, directory, args.command, args.operation, payload, args.skill or PROFILE
    )
    print(json.dumps(result, ensure_ascii=False))


def entrypoint():
    try:
        main()
    except (OSError, http.client.HTTPException) as error:
        raise SystemExit(
            f"Companion connection or file failure ({type(error).__name__})"
        ) from None


if __name__ == "__main__":
    entrypoint()
