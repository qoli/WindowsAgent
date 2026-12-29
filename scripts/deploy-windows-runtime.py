#!/usr/bin/env python3
"""Apply a reviewed runtime using the installed PC transports and coordinator."""

import argparse
import hashlib
import http.client
import json
import os
import re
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
F9_HELPER = "windows-intent-deployment.ps1"
REPAIR = "repair-windows-components.ps1"
REPAIR_TARGETS = ("action-osd", "event-web", "visual-log", "watchdog")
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
    parser.add_argument("--repair-target", action="append", default=[], choices=REPAIR_TARGETS,
                        help="repair only the named component(s), repeat for each target")
    parser.add_argument("--repair-baseline", type=Path,
                        help="trusted full deployment or successful repair receipt also retained on this PC")
    parser.add_argument("--receipt-dir", type=Path, help="private local receipt directory")
    args = parser.parse_args(argv)
    if bool(args.repair_target) != bool(args.repair_baseline):
        parser.error("--repair-target and --repair-baseline must be used together")
    if len(set(args.repair_target)) != len(args.repair_target):
        parser.error("each repair target must be unique")
    if args.repair_target and (args.migrate_startup_grace or args.migrate_projection_health):
        parser.error("component repair cannot migrate configuration")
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
               "-RuntimeCatalogSha256", hashes[CATALOG], "-F9HelperSha256", digest(ROOT / "scripts" / F9_HELPER),
               "-TimeoutSeconds", args.timeout_seconds]
    if args.validate_only:
        command.append("-PreflightOnly")
    if args.migrate_startup_grace:
        command.append("-MigrateStartupGrace")
    if args.migrate_projection_health:
        command.append("-MigrateProjectionHealth")
    return command


def check_f9(report, validate):
    def pair(process, worker):
        return (all(type(report.get(key)) is int and report[key] > 0 for key in (process, worker))
                and report[process] != report[worker])

    if not isinstance(report, dict) or report.get("restore_error") is not None:
        raise RuntimeError("F9 recovery is unconfirmed. Inspect the deployment receipt before retrying.")
    first, last = report.get("first_heartbeat_ms"), report.get("last_heartbeat_ms")
    absent = report["state"] == "not_attached"
    if absent or validate:
        if (any(report[key] is not False for key in ("quit_requested", "stopped", "restored"))
                or report["pid"] is not None or report["worker_pid"] is not None
                or report["registration"] is not None or first is not None or last is not None):
            raise ValueError("unexpected F9 mutation")
        if absent and report["previous_pid"] is None and report["previous_worker_pid"] is None:
            return
        if validate and report["state"] == "planned" and pair("previous_pid", "previous_worker_pid"):
            return
        raise ValueError("invalid F9 preflight")
    if (report["state"] != "restored" or report["registration"] not in ("armed", "inactive")
            or not pair("previous_pid", "previous_worker_pid") or not pair("pid", "worker_pid")
            or type(first) is not int or type(last) is not int or first <= 0 or last - first < 10_000
            or not all(report[key] is True for key in ("quit_requested", "stopped", "restored"))):
        raise RuntimeError("F9 restart or its WGC worker was not verified")


def check_receipt(result, transaction, hashes, validate):
    if (result["schema_version"] != 1 or result["deployment_id"] != transaction
            or result["payload_sha256"] != hashes["SHA256SUMS"] or result["runtime_catalog_sha256"] != hashes[CATALOG]
            or result["validated_only"] is not validate):
        raise ValueError("receipt identity mismatch")
    if result.get("failed_phase") == "restore_f9":
        raise RuntimeError("Runtime published but F9 recovery failed. Check F9 status before taking further action.")
    companion = result.get("f9")
    if isinstance(companion, dict) and companion.get("restore_error"):
        raise RuntimeError("Runtime update and F9 recovery both failed. Inspect the receipt.")
    if result.get("failed_phase") in ("f9_preflight", "stop_f9"):
        raise RuntimeError("F9 or WGC ownership check failed before runtime shutdown. Inspect the receipt and F9 status.")
    if result["status"] == "ROLLED_BACK" and result.get("rollback_verified") is True:
        if isinstance(companion, dict) and companion.get("restored") is True:
            check_f9(companion, False)
            raise RuntimeError("Runtime rolled back. The previous installation and F9 were both restored.")
        raise RuntimeError("Runtime rolled back. The previous installation was verified.")
    if (result["status"] != ("VALIDATED" if validate else "SUCCEEDED") or result["phase"] != "complete"
            or result["published"] is not (not validate) or result["task_actions_preserved"] is not True
            or result["final_state"]["healthy"] is not True):
        raise RuntimeError("coordinator did not confirm the requested outcome")
    check_f9(result["f9"], validate)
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


def repair_baseline(path):
    data = path.read_bytes()
    prior = json.loads(data)
    if (prior["schema_version"] != 1 or not re.fullmatch("[0-9a-f]{32}", prior["deployment_id"])
            or prior["status"] != "SUCCEEDED" or prior["phase"] != "complete"
            or prior["published"] is not True or prior["validated_only"] is not False
            or not re.fullmatch("[0-9a-f]{64}", prior["runtime_catalog_sha256"])):
        raise ValueError("component repair requires a trusted successful deployment receipt")
    anchor = prior["deployment_id"], hashlib.sha256(data).hexdigest()
    if "baseline_id" in prior:
        if (prior["healthy"] is not True or prior["tasks_verified"] is not True
                or prior["config_preserved"] is not True or prior["defender_scan_clean"] is not True
                or not re.fullmatch("[0-9a-f]{32}", prior["baseline_id"])
                or not re.fullmatch("[0-9a-f]{64}", prior["baseline_sha256"])):
            raise ValueError("unverified previous component repair")
        return prior["baseline_id"], prior["baseline_sha256"], *anchor
    if prior["task_actions_preserved"] is not True or prior["final_state"]["healthy"] is not True:
        raise ValueError("unverified full deployment baseline")
    return anchor


def repair_args(stage, transaction, hashes, args, baseline):
    command = ["-NoProfile", "-NonInteractive", "-File", stage / REPAIR,
               "-DeploymentId", transaction, "-Targets", ",".join(sorted(args.repair_target)),
               "-BaselineId", baseline[0], "-BaselineSha256", baseline[1],
               "-RuntimeCatalogSha256", hashes[CATALOG], "-TimeoutSeconds", args.timeout_seconds]
    if len(baseline) == 4:
        command.extend(["-PreviousId", baseline[2], "-PreviousSha256", baseline[3]])
    if args.validate_only:
        command.append("-PreflightOnly")
    return command


def check_repair_receipt(result, transaction, hashes, args, baseline):
    validate = args.validate_only
    if len(baseline) == 4 and (result["previous_id"], result["previous_sha256"]) != baseline[2:]:
        raise ValueError("previous component repair identity mismatch")
    if (result["schema_version"] != 1 or result["deployment_id"] != transaction
            or result["baseline_id"] != baseline[0] or result["baseline_sha256"] != baseline[1]
            or result["runtime_catalog_sha256"] != hashes[CATALOG]
            or result["validated_only"] is not validate or result["targets"] != sorted(args.repair_target)):
        raise ValueError("component receipt identity mismatch")
    if (result["status"] != ("VALIDATED" if validate else "SUCCEEDED") or result["phase"] != "complete"
            or result["defender_scan_clean"] is not True or result["config_preserved"] is not True
            or result["published"] is not (not validate)
            or (not validate and (result["healthy"] is not True or result["tasks_verified"] is not True))):
        raise RuntimeError("component coordinator did not confirm the requested outcome")
    seen = set()
    for member in result["binaries"]:
        name = member["name"]
        if (name in seen or member["payload_sha256"] != hashes[name]
                or (not validate and member["final_sha256"] != hashes[name])):
            raise ValueError("repair artifact read-back mismatch")
        seen.add(name)
    if seen != {"windows-" + target + ".exe" for target in args.repair_target}:
        raise ValueError("unexpected repair scope")


def deploy(args):
    payload = args.dir.resolve(strict=True)
    catalog = json.loads(run(["go", "run", "./cmd/windows-runtime", "verify", "--dir", payload]))
    hashes = {item["name"]: item["sha256"] for item in catalog["artifacts"]}
    for metadata in (CATALOG, "SHA256SUMS"):
        hashes[metadata] = digest(payload / metadata)
    baseline = repair_baseline(args.repair_baseline) if args.repair_target else None
    coordinator = REPAIR if baseline else COORDINATOR
    if baseline:
        hashes = {name: hashes[name] for name in [CATALOG, *("windows-" + t + ".exe" for t in args.repair_target)]}
    origin = pc_origin()
    health = read_pc(origin, "/healthz")
    if health.get("status") != "ok" or health.get("service") != "windows-capture-agent":
        raise RuntimeError("Capture is unhealthy; use local recovery")
    before = rule_state(origin)
    transaction = uuid.uuid4().hex
    stage = remote_stage(execute(origin, "run", r"C:\Windows\System32\cmd.exe",
                                 ["/d", "/c", "set TEMP"]), transaction)
    remote = "/" + stage.as_posix()
    directory = args.receipt_dir or ROOT / ".build" / "binary-deployments"
    local = directory.resolve() / (transaction + ".json")
    local.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    print(f"Deployment {transaction} · receipt {local}", file=sys.stderr, flush=True)
    files = {name: payload / name for name in hashes}
    scripts = [coordinator] if baseline else [coordinator, F9_HELPER]
    files.update({name: ROOT / "scripts" / name for name in scripts})
    with tempfile.TemporaryDirectory() as temp:
        upload = [f"mkdir {quoted(remote)}"]
        upload += [f"put {quoted(path)} {quoted(remote + '/' + name)}" for name, path in files.items()]
        upload += [f"get {quoted(remote + '/' + name)} {quoted(Path(temp) / name)}" for name in scripts]
        sftp(upload)
        for name in scripts:
            if digest(Path(temp) / name) != digest(files[name]):
                raise ValueError(f"unexpected deployment script: {name}")
    if before != rule_state(origin) or pc_origin() != origin:
        raise RuntimeError("PC or active Rule selection changed while staging")
    command = (repair_args(stage, transaction, hashes, args, baseline) if baseline
               else preflight_args(stage, transaction, hashes, args))
    try:
        execute(origin, "start", POWERSHELL, command)
    except (subprocess.SubprocessError, ValueError, RuntimeError, KeyError):
        print("Launch unconfirmed. Reading the same transaction without replay.", file=sys.stderr)
    result = retrieve(remote, local)
    if baseline:
        check_repair_receipt(result, transaction, hashes, args, baseline)
    else:
        check_receipt(result, transaction, hashes, args.validate_only)
    active = read_pc(origin, "/healthz")
    expected = health["version"] if args.validate_only or baseline else catalog["version"]
    if (active["status"] != "ok" or active.get("service") != "windows-capture-agent"
            or active["version"] != expected or rule_state(origin) != before):
        raise RuntimeError("runtime or Rule selection differs after deployment")
    sftp(cleanup_commands(remote, files, result))
    summary = {"deploymentId": transaction, "status": result["status"], "version": expected,
               "ruleCount": len(before), "receipt": str(local)}
    if baseline:
        summary.update(repairTargets=result["targets"], candidateVersion=catalog["version"],
                       restoredTasks=result["restored_tasks"], signature=result["defender_signature"])
    else:
        summary["f9"] = result["f9"]["state"]
    print(json.dumps(summary))


if __name__ == "__main__":
    os.umask(0o077)
    try:
        deploy(arguments(sys.argv[1:]))
    except (OSError, KeyError, ValueError, RuntimeError, subprocess.SubprocessError, http.client.HTTPException) as error:
        sys.exit(f"Deployment incomplete. Preserve the transaction and inspect its receipt. {error}")
