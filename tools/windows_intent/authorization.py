"""Notify the user of one Windows-owned request. No local server or browser."""

import ipaddress
import json
import os
from pathlib import PureWindowsPath
import re
import secrets
import socket
import time
from urllib.parse import parse_qsl, urlencode, urlsplit

from channel import REMOTE, UUID, decode, require
from windows_companion.connection import SFTP, pc


class AuthorizationChannel(SFTP):
    directories = REMOTE
    files = re.compile(r"F9/auth-[0-9a-f]{32}\.json")

    def begin(self, request):
        require(re.fullmatch("[0-9a-f]{32}", request), "invalid_request")
        self.prefix = "F9/auth-" + request

    def wait_for_file(self):
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            entries = self._send(f'@ls -1 "{self.directory}/F9"')
            if self.prefix.split("/")[-1].encode() + b".json" in {
                line.rsplit(b"/", 1)[-1] for line in entries.splitlines()
            }:
                return
            time.sleep(0.3)
        raise ValueError("remote_authorization_start_unconfirmed")

    def notice(self, request, action):
        data = decode(self.get(self.prefix + ".json", 8192))
        require(
            data.get("id") == request and data.get("action") == action,
            "wrong_authorization_notice",
        )
        return data

    def finish(self):
        self._send(f'@rm "{self.directory}/{self.prefix}.json"')


def lan_target():
    """Pin the optional HTTP page to the configured PC's private interface."""
    origin = urlsplit(os.environ["WINDOWS_AGENT_HTTP_ORIGIN"])
    host = origin.hostname
    require(host and origin.scheme == "http", "invalid_remote_lan_address")
    host = host.removesuffix(".")
    networks = (
        "10.0.0.0/8",
        "172.16.0.0/12",
        "192.168.0.0/16",
        "100.64.0.0/10",
        "fc00::/7",
    )
    for entry in socket.getaddrinfo(host, origin.port, type=socket.SOCK_STREAM):
        ip = ipaddress.ip_address(entry[4][0])
        if any(ip in ipaddress.ip_network(network) for network in networks):
            return host, str(ip)
    raise ValueError("invalid_remote_lan_address")


def page_url(lan_host, port):
    require(
        lan_host and type(port) is int and 1024 <= port <= 65535,
        "invalid_authorization_notice",
    )
    host = f"[{lan_host}]" if ":" in lan_host else lan_host
    return f"http://{host}:{port}/f9"


def public_notice(data, now, lan_host=None):
    """Rebuild the exact URL before presenting it. Never echo private fields."""
    invalid = "invalid_authorization_notice"
    limit = 960 if data.get("action") == "connect-remote" else 360
    require(
        type(data.get("expiresAt")) is int and now < data["expiresAt"] <= now + limit,
        invalid,
    )
    if data.get("action") in ("pair-remote", "bind-remote", "connect-remote"):
        require(
            set(data)
            == {"id", "action", "status", "pastePort", "expiresAt", "reviewId"}
            and data["status"] == "review_required"
            and type(data["reviewId"]) is str
            and re.fullmatch("[A-Za-z0-9_-]{22}", data["reviewId"]),
            invalid,
        )
        page = page_url(lan_host, data["pastePort"])
        return {
            "action": data["action"],
            "status": data["status"],
            "expiresAt": data["expiresAt"],
            "reviewUrl": page + "/" + data["reviewId"],
        }
    keys = {"id", "action", "status", "authorizationUrl", "expiresAt"}
    if lan_host:
        keys.add("pastePort")
    require(set(data) == keys, invalid)
    link = data["authorizationUrl"]
    action = data["action"]
    require(
        data["status"] == "authorization_required"
        and action in ("setup-remote", "enroll-remote")
        and type(link) is str
        and len(link) < 2048,
        invalid,
    )
    params = dict(
        parse_qsl(urlsplit(link).query, strict_parsing=True, max_num_fields=12)
    )
    public = {}
    for key in ("state", "code_challenge"):
        value = params.get(key, "")
        require(re.fullmatch("[A-Za-z0-9_-]{43}", value), invalid)
        public[key] = value
    redirect = params.get("redirect_uri")
    require(
        redirect
        in (
            "http://127.0.0.1:1455/auth/callback",
            "http://127.0.0.1:1457/auth/callback",
        ),
        invalid,
    )
    public.update(
        client_id="app_EMoamEEZ73f0CkXaXp7hrann",
        originator="WindowsAgent",
        response_type="code",
        redirect_uri=redirect,
        code_challenge_method="S256",
    )
    if action == "enroll-remote":
        public.update(
            scope="codex.remote_control.enroll", reauth="remote_control", max_age="0"
        )
    else:
        public["scope"] = (
            "openid profile email offline_access api.connectors.read api.connectors.invoke"
        )
    require(
        link
        == "https://auth.openai.com/oauth/authorize?"
        + urlencode(sorted(public.items())),
        invalid,
    )
    notice = {k: data[k] for k in ("status", "action", "authorizationUrl", "expiresAt")}
    if lan_host:
        notice["pasteUrl"] = page_url(lan_host, data["pastePort"])
    return notice


def exchange(channel, request, action, lan_host=None):
    deadline = time.monotonic() + (1020 if action == "connect-remote" else 420)
    announced = False
    while time.monotonic() < deadline:
        data = channel.notice(request, action)
        status = data["status"]
        if status in ("failed", "completed"):
            channel.finish()
            if status == "failed":
                code = data["error"]
                require(
                    re.fullmatch("[a-z0-9_]{1,64}", code),
                    "invalid_authorization_result",
                )
                raise ValueError(code)
            state = data["controller"]
            require(
                (announced or action == "check-remote")
                and state in ("login", "pending", "enrolled")
                and (action == "setup-remote" or state == "enrolled"),
                "invalid_authorization_result",
            )
            print(
                json.dumps({"action": action, "status": status, "controller": state}),
                flush=True,
            )
            return
        if action == "check-remote":
            require(status == "starting", "unexpected_authorization_state")
        require(
            status in ("starting", "authorization_required", "review_required"),
            "unexpected_authorization_state",
        )
        if status != "starting" and not announced:
            print(json.dumps(public_notice(data, time.time(), lan_host)), flush=True)
            announced = True
        time.sleep(1)
    raise ValueError("remote_authorization_unconfirmed")


def authorize(folder, private, app, action, *, lan=False, thread=None):
    require(
        action in ("setup-remote", "enroll-remote")
        or (action == "check-remote" and not lan)
        or (lan and action in ("pair-remote", "bind-remote", "connect-remote")),
        "invalid_authorization_action",
    )
    require(
        (
            action in ("bind-remote", "connect-remote", "check-remote")
            and type(thread) is str
            and UUID.fullmatch(thread)
        )
        or (
            action not in ("bind-remote", "connect-remote", "check-remote")
            and thread is None
        ),
        "invalid_remote_thread",
    )
    request = secrets.token_hex(16)
    target = lan_target() if lan else None
    command = f"--{action}={request}"
    if thread:
        command += "," + thread
    if target:
        command += f",{target[0]},{target[1]}"
    with AuthorizationChannel(folder, private) as channel:
        channel.begin(request)
        pc(
            "exec",
            "start",
            "--executable",
            str(PureWindowsPath(folder[1:]) / app),
            "--window",
            "hidden",
            f"--arg={command}",
            quiet=True,
        )
        channel.wait_for_file()
        exchange(channel, request, action, target[0] if target else None)
