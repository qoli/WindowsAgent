"""Only native captures and the existing host-owned, pinned literal input adapters."""

from dataclasses import dataclass
from datetime import datetime, timezone
import hashlib
import importlib.util
import io
import json
import os
import re
from pathlib import Path, PureWindowsPath
from types import SimpleNamespace
import subprocess
import sys
import time
from urllib.parse import quote

from PIL import Image

from .keys import literal_key
from .runtime import Stop
from .view import difference

CLIENT = (
    Path(__file__).resolve().parents[2]
    / ".agents/skills/use-windows-pc/scripts/windowsagent_client.py"
)
_spec = importlib.util.spec_from_file_location("windowsagent_client", CLIENT)
api = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(api)


@dataclass(frozen=True)
class Binding:
    """A capture's exact input target, with optional Rule evidence."""

    exe: str
    pid: int
    path: str
    rule_id: str | None = None
    generation: str | None = None

    @property
    def identity(self):
        return dict(
            processId=self.pid, executableName=self.exe, executablePath=self.path
        )

    @classmethod
    def from_capture(cls, fg, rule):
        if not isinstance(fg, dict):
            raise Stop("FOREGROUND_CHANGED")
        exe, pid, path = (
            fg.get("executable_name"),
            fg.get("process_id"),
            fg.get("executable_path"),
        )
        if (
            type(pid) is not int
            or pid <= 0
            or not isinstance(exe, str)
            or not exe.lower().endswith(".exe")
            or not isinstance(path, str)
            or not PureWindowsPath(path).is_absolute()
            or PureWindowsPath(path).name.casefold() != exe.casefold()
        ):
            raise Stop("FOREGROUND_CHANGED")
        if not isinstance(rule, dict):
            raise Stop("RULE_CHANGED")
        if rule.get("status") == "unmatched":
            if any(
                k in rule
                for k in (
                    "id",
                    "generation",
                    "schemaVersion",
                    "actions",
                    "scripts",
                    "registrations",
                    "runtimes",
                )
            ):
                raise Stop("RULE_CHANGED")
            return cls(exe, pid, path)
        rid, generation = rule.get("id"), rule.get("generation")
        if (
            rule.get("status") != "matched"
            or rule.get("schemaVersion") != 7
            or not isinstance(rid, str)
            or rid.casefold() != exe.casefold()
            or not isinstance(generation, str)
            or not re.fullmatch(r"[a-f0-9]{64}", generation)
        ):
            raise Stop("RULE_CHANGED")
        return cls(exe, pid, path, rid, generation)


@dataclass
class Frame:
    image: Image.Image
    id: str
    acquired: float
    binding: Binding


class Windows:
    def __init__(self, run, exe, generation, helper):
        self.run = run
        self.initial_exe, self.initial_generation = exe, generation
        self.origin = api.normalize_base_url(os.environ["WINDOWS_AGENT_HTTP_ORIGIN"])
        self.client = api.opener()
        self.helper = helper
        self.binding = self.size = self.cursor = None
        self.rules_seen = {}
        self.seen = set()

    def get(self, path):
        with api.request(
            self.client,
            "GET",
            self.origin + path,
            min(4, self.run.check()),
            "discovery",
        ) as response:
            return api.read_json(response, "discovery")

    def installation(self, binding=None):
        binding = binding or self.binding
        if binding.rule_id is None:
            return
        d = self.get("/v1/rules/" + quote(binding.rule_id, safe="") + "/status")
        if (
            d["ruleId"] != binding.rule_id
            or d["generation"] != binding.generation
            or d["schemaVersion"] != 7
            or d["supportsExpectedRule"] is not True
        ):
            raise Stop("RULE_CHANGED")
        if d["activeInvocations"]:
            raise Stop("RULE_BUSY")

    def capture(self, *, next_turn=False, native_png=False, check_binding=None):
        t = time.monotonic()
        timeout = min(8, self.run.check())
        cmd = [
            sys.executable,
            str(self.helper),
            "--json",
            "--no-auto-restart",
            "--agent-url",
            self.origin,
            "--output-dir",
            str(self.run.path),
            "--profile",
            "native-png" if native_png else "native-jpeg",
        ]
        if native_png:
            cmd.append("--no-cursor")
        env = dict(os.environ)
        env.pop("OPENAI_API_KEY", None)
        p = subprocess.run(cmd, capture_output=True, env=env, timeout=timeout)
        if p.returncode:
            print(p.stderr.decode(errors="replace"), file=sys.stderr)
            raise Stop("CAPTURE_HELPER_FAILED")
        return self.accept(
            json.loads(p.stdout),
            t,
            next_turn=next_turn,
            native_png=native_png,
            check_binding=check_binding,
        )

    def accept(self, d, t, *, next_turn=False, native_png=False, check_binding=None):
        self.run.check()
        r = d.get("rule")
        target = Binding.from_capture(d.get("foreground"), r)
        name = target.exe.casefold()
        rule_version = (target.rule_id, target.generation)
        if self.binding is None:
            if self.initial_exe and name != self.initial_exe.casefold():
                raise Stop("FOREGROUND_CHANGED")
            if self.initial_generation and target.generation != self.initial_generation:
                raise Stop("RULE_CHANGED")
        elif not next_turn and target.identity != self.binding.identity:
            raise Stop("FOREGROUND_CHANGED")
        if check_binding is not None:
            check_binding(target)
        if name in self.rules_seen and self.rules_seen[name] != rule_version:
            raise Stop("RULE_CHANGED")
        profile = "native-png" if native_png else "native-jpeg"
        if native_png and (
            d.get("format") != "png" or d.get("include_cursor") is not False
        ):
            raise Stop("INVALID_CAPTURE")
        if (
            d["profile"] != profile
            or not isinstance(d["id"], str)
            or not d["id"]
            or d["id"] in self.seen
        ):
            raise Stop("INVALID_CAPTURE")
        self.seen.add(d["id"])
        raw = d["created_at"]
        if not raw.endswith("Z"):
            raise Stop("INVALID_CAPTURE_TIME")
        base, _, fraction = raw[:-1].partition(".")
        when = datetime.fromisoformat(base + "." + (fraction + "000000")[:6] + "+00:00")
        age = (datetime.now(timezone.utc) - when).total_seconds()
        if not -2 <= age <= 5:
            raise Stop("STALE_CAPTURE")
        file = Path(d["image_path"])
        source = file.resolve()
        if source.parent != self.run.path or file.is_symlink():
            raise Stop("CAPTURE_INTEGRITY")
        data = source.read_bytes()
        if hashlib.sha256(data).hexdigest() != d["sha256"]:
            raise Stop("CAPTURE_INTEGRITY")
        with Image.open(io.BytesIO(data)) as im:
            if native_png and (im.format != "PNG" or d.get("bytes") != len(data)):
                raise Stop("CAPTURE_INTEGRITY")
            if im.size != (d["width"], d["height"]) or (
                self.size and self.size != im.size
            ):
                raise Stop("DISPLAY_CHANGED")
            image = im.convert("RGB")
        if target != self.binding:
            count = 0
            if target.rule_id:
                self.installation(target)
                actions = r.get("actions")
                url = actions.get("url") if isinstance(actions, dict) else None
                if url != "/v3/rules/" + quote(target.rule_id, safe="") + "/actions":
                    raise Stop("CATALOG_ROUTE")
                cat = self.get(url)
                if (
                    cat["ruleId"] != target.rule_id
                    or cat["generation"] != target.generation
                ):
                    raise Stop("CATALOG_CHANGED")
                count = len(cat["actions"])
            self.run.event(
                "bound",
                exe=target.exe,
                rule=r["status"],
                generation=target.generation,
                dimensions=image.size,
                actions=count,
            )
            self.rules_seen[name] = rule_version
            # Keep one object per uninterrupted foreground, even on A → B → A.
            self.binding, self.size = target, image.size
        self.run.event(
            "capture",
            capture=d["id"],
            created=d["created_at"],
            file=source.name,
            sha256=d["sha256"],
        )
        self.last_capture = d
        return Frame(image, d["id"], t, self.binding)

    def elements(self, frame):
        with api.request(
            self.client,
            "POST",
            self.origin + "/v1/captures/" + quote(frame.id, safe="") + "/ui-elements",
            min(22, self.run.check()),
            "screenparser",
        ) as response:
            return api.read_json(response, "screenparser")

    def submit(self, kind, payload):
        # Submit once. An uncertain write never authorizes another input.
        path = f"/v1/{kind}-inputs/invoke"
        with api.request(
            self.client,
            "POST",
            self.origin + path,
            min(4, self.run.check(1)),
            "invoke",
            payload,
        ) as response:
            if response.status != 202:
                raise Stop("INPUT_NOT_ACCEPTED")
            accepted = api.read_json(response, "invoke")
            ident = accepted["invocationId"]
            location = f"/v1/action-invocations/{ident}"
            if (
                not re.fullmatch(r"act_[A-Za-z0-9_-]+", ident)
                or response.headers.get("Location") != location
            ):
                raise Stop("INPUT_LOCATION")
        self.run.event(
            "input.accepted",
            invocation=ident,
            kindName=kind,
            watch=accepted.get("watch"),
        )
        deadline = time.monotonic() + 6
        try:
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise Stop("INPUT_TIMEOUT")
                with api.request(
                    self.client,
                    "GET",
                    self.origin + location,
                    min(remaining, self.run.check()),
                    "input status",
                ) as response:
                    status = api.read_json(response, "input status")
                if status["invocationId"] != ident:
                    raise Stop("INPUT_IDENTITY")
                state = status["state"]
                if state in api.TERMINAL_STATES:
                    break
                if state not in ("RUNNING", "CANCELLING"):
                    raise Stop("INPUT_STATE")
                self.run.pause(0.05)
        except (Exception, KeyboardInterrupt):
            if accepted.get("stop") == dict(method="POST", url=location + "/stop"):
                try:
                    with api.request(
                        self.client,
                        "POST",
                        self.origin + location + "/stop",
                        2,
                        "input stop",
                    ) as response:
                        self.run.event(
                            "input.stop_requested",
                            invocation=ident,
                            status=response.status,
                        )
                except Exception as exc:
                    self.run.event(
                        "input.stop_failed", invocation=ident, reason=type(exc).__name__
                    )
            raise
        if state != "COMPLETED":
            self.run.event(
                "input.rejected",
                invocation=ident,
                state=state,
                code=status.get("errorCode"),
                stage=status.get("errorStage"),
                watch=status.get("watch"),
            )
            raise Stop("INPUT_" + state)
        return status

    def invoke(self, op, point=None, *, key=None):
        return self.invoke_result(op, point, key=key)["output"]

    def invoke_result(self, op, point=None, *, key=None):
        """Keep the invocation and watch cursor with the validated output."""
        args = dict(
            expected_process_id=self.binding.pid,
            expected_executable_name=self.binding.exe,
            expected_executable_path=self.binding.path,
            hold_ms=60,
        )
        if op == "press" and point is None:
            kind = "key"
            payload = api.direct_key_payload(
                SimpleNamespace(**args, key_operation=op, key=literal_key(key))
            )
        elif op in ("state", "click", "right-click") and key is None:
            kind = "pointer"
            x, y = point or (None, None)
            payload = api.direct_pointer_payload(
                SimpleNamespace(**args, pointer_operation=op, x=x, y=y)
            )
        else:
            raise Stop("INVALID_INPUT_OPERATION")
        self.run.check(1)
        result = self.submit(kind, payload)
        self.run.event(
            "input.result",
            operation=op,
            invocation=result["invocationId"],
            action=result["actionId"],
            runtime=result["runtime"],
            state=result["state"],
            backend=result["output"]["backend"],
            watch=result.get("watch"),
        )
        o = result["output"]
        if (
            result["actionId"] != "windows/direct-" + kind + "-input"
            or result["runtime"] != "windows-" + kind + "-action-v1"
            or result["state"] != "COMPLETED"
            or o["schemaVersion"] != 1
            or o["operation"] != op
            or o["foreground"] != self.binding.identity
        ):
            raise Stop("INPUT_IDENTITY")
        if kind == "key":
            if o["key"] != payload["key"] or o["holdMs"] != payload["holdMs"]:
                raise Stop("INPUT_KEY")
            return result
        if (
            o["coordinateSpace"] != "native-primary-screen"
            or (o["screenWidth"], o["screenHeight"]) != self.size
        ):
            raise Stop("INPUT_DISPLAY")
        if point and (o["screenX"], o["screenY"]) != point:
            raise Stop("INPUT_POINT")
        return result

    def check_observed(self, output):
        obs = output["observed"]
        if any(obs[k] is not False for k in ("leftDown", "rightDown", "middleDown")):
            raise Stop("BUTTON_DOWN", "ESCALATED")
        pos = obs["x"], obs["y"]
        if pos != (output["screenX"], output["screenY"]) or not all(
            type(n) is int and 0 <= n < bound for n, bound in zip(pos, self.size)
        ):
            raise Stop("INPUT_POINT")
        return pos

    def idle(self):
        state = self.invoke("state")
        if state["backend"] != "getcursorpos-getasynckeystate":
            raise Stop("INPUT_BACKEND")
        pos = self.check_observed(state)
        if self.cursor is not None and pos != self.cursor:
            raise Stop("CURSOR_MOVED", "ESCALATED")
        self.cursor = pos

    def _revalidate(self, frame, tool, point=None):
        if frame.binding is not self.binding:
            raise Stop("FOREGROUND_CHANGED")
        self.installation()
        self.idle()
        fresh = self.capture()
        scene = difference(frame.image, fresh.image)
        local = (
            difference(frame.image, fresh.image, point) if point is not None else None
        )
        self.run.event(
            "revalidate",
            before=frame.id,
            current=fresh.id,
            scene=scene,
            local=local,
            targetCheck={
                "click_element": "screenparser-box",
                "click_text": "ppocr-alignment",
                "map_select": "map-alignment",
                "press_key": "scene",
            }[tool],
        )
        if (
            scene > 10
            or (tool == "map_select" and local > 18)
            or time.monotonic() - fresh.acquired > 2
        ):
            raise Stop("STALE_PROPOSAL", "ESCALATED")
        return fresh

    def press_key(self, frame, key):
        self._revalidate(frame, "press_key")
        self.invoke("press", key=key)

    def dispatch(self, frame, tool, point, preflight):
        if tool not in ("click_element", "click_text", "map_select") or not callable(
            preflight
        ):
            raise Stop("INVALID_INPUT_TOOL")
        fresh = self._revalidate(frame, tool, point)
        preflight(fresh)
        if time.monotonic() - fresh.acquired > 2:
            raise Stop("STALE_PROPOSAL", "ESCALATED")
        self.run.check(1)
        self.invoke("click", point)
        self.cursor = point
