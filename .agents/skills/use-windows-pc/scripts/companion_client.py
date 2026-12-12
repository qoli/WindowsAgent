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


class Client:
    def __init__(self, directory, accepted=None):
        ready = json.loads((directory / "ready.json").read_text())
        self.secret = (directory / "secret").read_text().strip()
        self.pin = ready["certificateSha256"]
        self.bundle = (directory / "reviewed.sha256").read_text().strip()
        self.address = ready["address"]
        self.accepted = accepted
        self.connection = None
        if ready["reverse"] != (accepted is not None):
            raise SystemExit("Incorrect transport mode")

    def request(self, path, payload=None, *, bundle=False):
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
            if bundle and not hmac.compare_digest(digest(data), self.bundle):
                raise SystemExit("Unreviewed Skill bundle")
            return json.loads(data)
        finally:
            if self.accepted is None:
                conn.close()

    def discover(self):
        catalog = self.request("/v1/skills")
        if catalog["protocol"] != 1 or len(catalog["skills"]) != 1:
            raise SystemExit("Unsupported Skill catalog")
        meta = catalog["skills"][0]
        if meta["effects"] != ["account.read"] or meta["requiresForeground"]:
            raise SystemExit("Unsupported effects")
        return meta

    def load(self):
        meta = self.discover()
        if not all(
            re.fullmatch(r"[a-z0-9][a-z0-9.-]*", meta[k]) for k in ("id", "version")
        ):
            raise SystemExit("Invalid Skill identity")
        base = "/v1/skills/{id}/versions/{version}".format(**meta)
        skill = self.request(base, bundle=True)
        if any(skill.get(k) != v for k, v in meta.items()):
            raise SystemExit("Skill metadata changed")
        return base, skill

    def invoke(self, operation, payload):
        base, skill = self.load()
        if operation not in skill["operations"]:
            raise SystemExit("Undeclared operation")
        reply = self.request(base + "/operations/" + operation, payload)
        if reply["skillId"] != skill["id"] or reply["version"] != skill["version"]:
            raise SystemExit("Skill identity changed")
        return reply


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
        url = client.request("/v1/account/begin", config)["result"]["url"]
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
        return client.request(
            "/v1/account/finish", {"code": server.code, "state": state}
        )


def run(client, directory, command, operation=None, payload=None):
    if command == "catalog":
        return client.discover()
    if command == "guide":
        return client.load()[1]
    if command == "status":
        client.load()
        return client.request("/v1/account/status", {})
    if command == "login":
        client.load()
        return login(client, json.loads((directory / "app.json").read_text()))
    if command == "invoke":
        return client.invoke(operation, payload)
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
            if args[0] == "invoke":
                if len(args) != 3:
                    raise ValueError("Expected invoke <operation> <JSON>")
                args[2] = json.loads(args[2])
            elif len(args) != 1:
                raise ValueError("Unexpected arguments")
            print(
                json.dumps(run(client, directory, *args), ensure_ascii=False),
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
    args = parser.parse_args()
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
    result = run(client, directory, args.command, args.operation, payload)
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
