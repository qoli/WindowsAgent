"""Local Codex thread provisioning. No prompt, turn or executable is sent to a thread."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import signal
import subprocess
from uuid import UUID


def thread_id(value):
    if not isinstance(value, str) or str(UUID(value)) != value or not UUID(value).int:
        raise ValueError("Expected a canonical Codex thread UUID")
    if value == os.environ.get("CODEX_THREAD_ID"):
        raise ValueError("Cannot delegate to the current conversation")
    return value


@contextmanager
def app_server():
    """One short-lived stdio connection. Do not attach to or restart the desktop."""
    process = subprocess.Popen(
        ["codex", "app-server", "--stdio"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        text=True,
        encoding="utf-8",
    )
    sequence = 0

    def expired(*_):
        raise TimeoutError("Codex App Server did not acknowledge the request")

    def send(message):
        process.stdin.write(json.dumps(message) + "\n")
        process.stdin.flush()

    def call(method, **params):
        nonlocal sequence
        sequence += 1
        signal.alarm(30)
        try:
            send({"id": sequence, "method": method, "params": params})
            for line in process.stdout:
                response = json.loads(line)
                if "method" in response:
                    if "id" in response:
                        raise ValueError(
                            "Unexpected server request while allocating a thread"
                        )
                    continue
                if response.get("id") == sequence:
                    if "error" in response:
                        error = response["error"]
                        raise ValueError(
                            f"{method} ({error.get('code')}): {error.get('message')}"
                        )
                    return response["result"]
            raise ValueError(f"Codex App Server disconnected during {method}")
        finally:
            signal.alarm(0)

    previous = signal.signal(signal.SIGALRM, expired)
    try:
        call("initialize", clientInfo={"name": "game_companion", "version": "1"})
        send({"method": "initialized"})
        yield call
    finally:
        signal.signal(signal.SIGALRM, previous)
        process.stdin.close()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
        process.stdout.close()


def check_identity(thread, uid, cwd):
    if (
        thread["id"] != uid
        or thread.get("ephemeral") is not False
        or thread.get("parentThreadId")
        or isinstance(thread.get("source"), dict)
        or Path(thread["cwd"]).resolve() != cwd
        or "archived_sessions" in Path(thread.get("path") or "").parts
    ):
        raise ValueError(
            "Expected an active, persistent root conversation in this workspace"
        )


def verify_thread(uid, cwd):
    with app_server() as call:
        thread = call("thread/read", threadId=thread_id(uid), includeTurns=False)[
            "thread"
        ]
    check_identity(thread, uid, cwd)
    return thread


def first_turn_access(uid, cwd):
    """Check what the desktop actually applied when it sent the first prompt."""
    thread = verify_thread(uid, cwd)
    home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
    path = Path(thread["path"]).resolve(strict=True)
    if (home / "sessions").resolve() not in path.parents:
        raise ValueError("No local active session for this thread")
    with path.open("rb") as source:
        meta = json.loads(source.readline())
        if meta["type"] != "session_meta" or meta["payload"]["id"] != uid:
            raise ValueError("Session identity mismatch")
        for line in source:
            if b'"turn_context"' not in line[:200]:
                continue
            event = json.loads(line)
            if event["type"] != "turn_context":
                continue
            context = event["payload"]
            if (
                context.get("approval_policy") != "never"
                or context.get("sandbox_policy", {}).get("type") != "danger-full-access"
                or Path(context["cwd"]).resolve() != cwd
            ):
                raise ValueError(
                    "First turn did not receive Full Access in this workspace"
                )
            return "Full Access"
    return "pending"


def check_access(result, cwd):
    if (
        result.get("approvalPolicy") != "never"
        or result.get("sandbox", {}).get("type") != "dangerFullAccess"
        or Path(result["cwd"]).resolve() != cwd
    ):
        raise ValueError(
            "Full Access or working directory mismatch. No task dispatched"
        )


def create_thread(cwd, title):
    with app_server() as call:
        defaults = call("config/read", cwd=str(cwd), includeLayers=False)["config"]
        if (defaults.get("sandbox_mode"), defaults.get("approval_policy")) != (
            "danger-full-access",
            "never",
        ):
            raise ValueError(
                "Codex user/project defaults are not Full Access. No settings changed"
            )
        result = call(
            "thread/start",
            cwd=str(cwd),
            ephemeral=False,
            sandbox=defaults["sandbox_mode"],
            approvalPolicy=defaults["approval_policy"],
        )
        uid = thread_id(result["thread"]["id"])
        check_access(result, cwd)
        check_identity(result["thread"], uid, cwd)
        # A name materializes the thread before it receives its first user message.
        call("thread/name/set", threadId=uid, name=title)

    # Verify persistence and effective defaults over a fresh connection, before dispatch.
    with app_server() as call:
        saved = call("thread/read", threadId=uid, includeTurns=False)["thread"]
        check_identity(saved, uid, cwd)
        resumed = call("thread/resume", threadId=uid, excludeTurns=True)
        check_identity(resumed["thread"], uid, cwd)
        check_access(resumed, cwd)
    return uid
