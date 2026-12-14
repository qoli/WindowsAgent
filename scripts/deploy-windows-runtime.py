#!/usr/bin/env python3
"""Apply a reviewed runtime using the installed PC transports and coordinator."""

import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path, PureWindowsPath
import subprocess
import sys
import tempfile
import time
import urllib.parse
import uuid

ROOT = Path(__file__).resolve().parents[1]
CLIENT = ROOT / ".agents" / "skills" / "use-windows-pc" / "scripts"
COORDINATOR = "deploy-windows-binaries.ps1"
CATALOG = "windowsagent-release.json"
RECEIPT = "deployment-receipt.json"
POWERSHELL = r"C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe"


def arguments(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dir", type=Path, required=True, help="directory from windows-runtime build")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--validate-only", action="store_true", help="stage and preflight without stopping services")
    mode.add_argument("--apply", action="store_true", help="authorize the stop, update and restart transaction")
    parser.add_argument("--timeout-seconds", type=int, default=45)
    parser.add_argument("--migrate-startup-grace", action="store_true")
    parser.add_argument("--migrate-projection-health", action="store_true")
    args = parser.parse_args(argv)
    if not 5 <= args.timeout_seconds <= 300:
        parser.error("--timeout-seconds requires an integer from 5 through 300")
    return args


def run(command, timeout=180, **kwargs):
    return subprocess.run(command, cwd=ROOT, timeout=timeout, check=True, text=True,
                          stdout=subprocess.PIPE, **kwargs).stdout


def pc_origin():
    return run(["bash", "-c", 'set -eu; source "$1"; printf %s "$WINDOWS_AGENT_HTTP_ORIGIN"',
                "resolve", CLIENT / "resolve-pc.sh"])


def read_pc(origin, path):
    url = urllib.parse.urlsplit(origin)
    if url.scheme != "http" or url.port != 8787 or not url.hostname:
        raise ValueError("invalid PC configuration")
    connection = http.client.HTTPConnection(url.hostname, url.port, timeout=15)
    try:
        connection.request("GET", path)
        response = connection.getresponse()
        if response.status != 200:
            raise RuntimeError(f"{path} returned HTTP {response.status}")
        data = response.read((16 << 20) + 1)
        if len(data) > 16 << 20:
            raise ValueError("oversized PC response")
        return json.loads(data)
    finally:
        connection.close()


def rule_state(origin):
    selected = {}
    for rule in read_pc(origin, "/v1/rules")["rules"]:
        key = rule["ruleId"]
        if key in selected or not rule["generation"] or rule["activeInvocations"] != []:
            raise RuntimeError("ambiguous Rule selection or active invocation")
        selected[key] = rule["generation"]
    return selected


def execute(origin, operation, executable, args):
    command = [sys.executable, CLIENT / "windowsagent_client.py", "--url", origin, "exec",
               operation, "--executable", executable, "--window", "hidden"]
    result = json.loads(run(command + ["--arg=" + str(a) for a in args], timeout=45))
    if result.get("state") != "COMPLETED":
        raise RuntimeError("Windows Execution did not complete")
    return result["output"]


def quoted(path):
    text = str(path)
    if not text or any(c in text for c in '"\\\r\n*?[]{}') or any(ord(c) < 32 for c in text):
        raise ValueError("unsafe SFTP path")
    return f'"{text}"'


def remote_stage(output, transaction):
    lines = output["stdout"]["text"].splitlines()
    values = [line[5:] for line in lines if line.upper().startswith("TEMP=")]
    if output.get("exitCode") != 0 or len(values) != 1:
        raise ValueError("cannot identify interactive TEMP directory")
    parent = PureWindowsPath(values[0])
    if (not parent.is_absolute() or len(parent.drive) != 2 or not parent.drive[0].isalpha()
            or ".." in parent.parts or ":" in values[0][2:] or len(parent.parts) < 2):
        raise ValueError("unexpected Windows TEMP")
    path = parent / ("windowsagent-runtime-" + transaction)
    quoted(path.as_posix())
    return path


def sftp(lines, timeout=300, **kwargs):
    return run([CLIENT / "sftp.sh", "-q", "-b", "-"], input="\n".join(lines) + "\n",
               timeout=timeout, **kwargs)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def preflight_args(stage, transaction, hashes, args):
    command = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", stage / COORDINATOR,
               "-PayloadRoot", stage, "-DeploymentId", transaction, "-PayloadSha256", hashes["SHA256SUMS"],
               "-RuntimeCatalogSha256", hashes[CATALOG], "-TimeoutSeconds", args.timeout_seconds]
    if args.validate_only:
        command.append("-PreflightOnly")
    if args.migrate_startup_grace:
        command.append("-MigrateStartupGrace")
    if args.migrate_projection_health:
        command.append("-MigrateProjectionHealth")
    return command


def check_receipt(result, transaction, hashes, validate):
    if (result["schema_version"] != 1 or result["deployment_id"] != transaction
            or result["payload_sha256"] != hashes["SHA256SUMS"] or result["runtime_catalog_sha256"] != hashes[CATALOG]
            or result["validated_only"] is not validate):
        raise ValueError("receipt identity mismatch")
    if (result["status"] != ("VALIDATED" if validate else "SUCCEEDED") or result["phase"] != "complete"
            or result["published"] is not (not validate) or result["task_actions_preserved"] is not True
            or result["final_state"]["healthy"] is not True):
        raise RuntimeError("coordinator did not confirm the requested outcome")
    observed = {}
    for member in result["binaries"]:
        if member["name"] in observed or (not validate and member["final_sha256"] != member["payload_sha256"]):
            raise ValueError("invalid binary read-back")
        observed[member["name"]] = member["payload_sha256"]
    if observed != hashes:
        raise ValueError("receipt differs from the reviewed build")


def retrieve(remote, local, timeout=1200):
    # Only retry a read. SFTP itself can be down during this transaction.
    deadline = time.monotonic() + timeout
    while True:
        try:
            sftp([f"get {quoted(remote + '/' + RECEIPT)} {quoted(local)}"], timeout=20, stderr=subprocess.PIPE)
            return json.loads(local.read_bytes())
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
            if time.monotonic() >= deadline:
                raise RuntimeError("receipt unavailable; inspect the PC before another submission") from error
            time.sleep(3)


def cleanup_commands(remote, files, result):
    names = [*files, RECEIPT]
    if result["config_proposed"] is True:
        names.append("proposed-watchdog-config.json")
    commands = [f"rm {quoted(remote + '/' + name)}" for name in names]
    return [*commands, f"rmdir {quoted(remote)}"]


def deploy(args):
    payload = args.dir.resolve(strict=True)
    catalog = json.loads(run(["go", "run", "./cmd/windows-runtime", "verify", "--dir", payload]))
    hashes = {item["name"]: item["sha256"] for item in catalog["artifacts"]}
    for metadata in (CATALOG, "SHA256SUMS"):
        hashes[metadata] = digest(payload / metadata)
    origin = pc_origin()
    health = read_pc(origin, "/healthz")
    if health.get("status") != "ok" or health.get("service") != "windows-capture-agent":
        raise RuntimeError("Capture is unhealthy; use local recovery")
    before = rule_state(origin)
    transaction = uuid.uuid4().hex
    stage = remote_stage(execute(origin, "run", r"C:\Windows\System32\cmd.exe",
                                 ["/d", "/c", "set TEMP"]), transaction)
    remote = "/" + stage.as_posix()
    local = ROOT / ".build" / "binary-deployments" / (transaction + ".json")
    local.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    print(f"Deployment {transaction} · receipt {local}", file=sys.stderr, flush=True)
    files = {name: payload / name for name in hashes}
    files[COORDINATOR] = ROOT / "scripts" / COORDINATOR
    with tempfile.TemporaryDirectory() as temp:
        readback = Path(temp) / COORDINATOR
        upload = [f"mkdir {quoted(remote)}"]
        upload += [f"put {quoted(path)} {quoted(remote + '/' + name)}" for name, path in files.items()]
        upload.append(f"get {quoted(remote + '/' + COORDINATOR)} {quoted(readback)}")
        sftp(upload)
        if digest(readback) != digest(files[COORDINATOR]):
            raise ValueError("unexpected deployment coordinator")
    if before != rule_state(origin) or pc_origin() != origin:
        raise RuntimeError("PC or active Rule selection changed while staging")
    try:
        execute(origin, "start", POWERSHELL, preflight_args(stage, transaction, hashes, args))
    except (subprocess.SubprocessError, ValueError, RuntimeError, KeyError):
        print("Launch unconfirmed. Reading the same transaction without replay.", file=sys.stderr)
    result = retrieve(remote, local)
    check_receipt(result, transaction, hashes, args.validate_only)
    active = read_pc(origin, "/healthz")
    expected = health["version"] if args.validate_only else catalog["version"]
    if (active["status"] != "ok" or active.get("service") != "windows-capture-agent"
            or active["version"] != expected or rule_state(origin) != before):
        raise RuntimeError("runtime or Rule selection differs after deployment")
    sftp(cleanup_commands(remote, files, result))
    print(json.dumps({"deploymentId": transaction, "status": result["status"], "version": expected,
                      "ruleCount": len(before), "receipt": str(local)}))


if __name__ == "__main__":
    os.umask(0o077)
    try:
        deploy(arguments(sys.argv[1:]))
    except (OSError, KeyError, ValueError, RuntimeError, subprocess.SubprocessError, http.client.HTTPException) as error:
        sys.exit(f"Deployment incomplete. Preserve the transaction and inspect its receipt. {error}")
