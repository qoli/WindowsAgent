"""Run with python3 -m tools.realtime_action from the repository root."""

import argparse
import json
from contextlib import ExitStack
import os
from pathlib import Path
import re
import select
import signal
import sys
import time

from .runtime import Run, Stop
from .windows import Windows
from .loop import Controller
from .models import Models
from .ppocr import PPOCR


def credential(path):
    if not path:
        key = os.environ["OPENAI_API_KEY"]
    else:
        values = [
            line.partition("=")[2].strip().strip("'\"")
            for line in path.read_text().splitlines()
            if line.startswith("OPENAI_API_KEY=")
        ]
        if len(values) != 1:
            raise Stop("KEY_FILE")
        key = values[0]
    if not key or not key.isascii() or any(c.isspace() for c in key):
        raise Stop("INVALID_KEY")
    return key


def parse_step(line, turn):
    if not line:
        return None
    prefix = f"step {turn} "
    if line.startswith(prefix) and len(line) <= 1024:
        try:
            value = json.loads(line[len(prefix) :])
        except (ValueError, RecursionError) as exc:
            raise Stop("INVALID_INTERVENTION") from exc
        if isinstance(value, dict):
            return value
    raise Stop("INVALID_INTERVENTION")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--goal", required=True)
    p.add_argument(
        "--completion-check",
        help="Independent visible condition for finish verification. Without it, finish returns to the Harness.",
    )
    p.add_argument("--exe", help="Optional expected initial foreground executable")
    p.add_argument(
        "--generation",
        help="Optional expected initial Rule generation (requires --exe)",
    )
    p.add_argument("--key-file", type=Path)
    p.add_argument(
        "--capture-helper",
        required=True,
        type=Path,
        help="Path to the maintained capture_go_agent.py helper",
    )
    text = p.add_mutually_exclusive_group()
    text.add_argument(
        "--ppocr-bundle",
        type=Path,
        default=Path.home() / ".cache/windowsagent/realtime",
        help="PP-OCRv6 Small bundle on the Harness CPU (default ~/.cache/windowsagent/realtime)",
    )
    text.add_argument(
        "--no-ppocr",
        action="store_const",
        const=None,
        dest="ppocr_bundle",
        help="Do not offer click_text",
    )
    p.add_argument("--mode", choices=["preview", "review", "apply"], default="preview")
    p.add_argument(
        "--unguided",
        action="store_true",
        help="End on handoff, without a Harness step. Review may only permit or veto the selected input.",
    )
    p.add_argument(
        "--text-replans",
        type=int,
        choices=range(4),
        default=0,
        help="New proposal budget after missing text, per input",
    )
    p.add_argument("--seconds", type=int, default=180)
    p.add_argument("--turns", type=int, default=12)
    p.add_argument("--operations", type=int, default=6)
    p.add_argument("--tokens", type=int, default=100000)
    a = p.parse_args()
    if not (
        a.goal.strip()
        and len(a.goal) <= 3000
        and (
            a.generation is None
            or (a.exe and re.fullmatch(r"[a-f0-9]{64}", a.generation))
        )
        and (
            a.exe is None
            or re.fullmatch(r"[^/\\\x00-\x1f]+\.exe", a.exe, re.IGNORECASE)
        )
        and 1 <= a.seconds <= 900
        and 1 <= a.turns <= 40
        and 1 <= a.operations <= 20
        and 1 <= a.tokens <= 400000
    ):
        p.error("invalid run bounds or initial foreground constraints")
    if a.mode == "review" and not sys.stdin.isatty():
        p.error("review requires a terminal")
    run = Run(a.seconds)

    def stop_requested(*unused):
        run.cancelled = True

    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, stop_requested)

    def line():
        heartbeat = time.monotonic() + 15
        while not select.select([sys.stdin], [], [], min(0.25, run.check()))[0]:
            if time.monotonic() >= heartbeat:
                if not models.ws.ping().wait(timeout=min(4, run.check())):
                    raise Stop("REALTIME_HEARTBEAT_TIMEOUT")
                heartbeat = time.monotonic() + 15
        run.check()
        return sys.stdin.readline().strip()

    def handoff(turn):
        run.event(
            "handoff",
            view=turn,
            prompt=f"Type step {turn} <JSON> for one Harness input or Return to stop",
        )
        return parse_step(line(), turn)

    def review(turn):
        evidence = next(
            name
            for kind in ("target", "intervention", "candidates")
            if (run.path / (name := f"{kind}-{turn}.png")).is_file()
        )
        run.event(
            "review",
            file=evidence,
            prompt=f"Type allow {turn} to permit this selected input",
        )
        return line() == f"allow {turn}"

    run.event(
        "started",
        mode=a.mode,
        unguided=a.unguided,
        textReplans=a.text_replans,
        goal=a.goal,
        seconds=a.seconds,
        turns=a.turns,
        operations=a.operations,
        tokens=a.tokens,
        textTool="pp-ocr" if a.ppocr_bundle else None,
    )
    try:
        with ExitStack() as stack:
            windows = Windows(run, a.exe, a.generation, a.capture_helper)
            frame = windows.capture()
            ocr = PPOCR(run, a.ppocr_bundle) if a.ppocr_bundle else None
            models = Models(
                run,
                stack,
                credential(a.key_file),
                a.goal,
                a.tokens,
                text_enabled=ocr is not None,
                completion_check=(a.completion_check or "").strip(),
            )
            Controller(
                run,
                windows,
                models,
                a.mode,
                a.turns,
                a.operations,
                review if a.mode == "review" else None,
                handoff if a.mode == "review" and not a.unguided else None,
                ocr=ocr,
                text_replans=a.text_replans,
            ).execute(frame)
        state, code = "COMPLETED", "VERIFIED"
    except Stop as exc:
        state, code = exc.state, exc.code
    except Exception as exc:
        state, code = "FAILED", type(exc).__name__
        import traceback

        run.event(
            "error",
            kindName=code,
            location=[
                (Path(f.filename).name, f.lineno)
                for f in traceback.extract_tb(exc.__traceback__)[-4:]
            ],
        )
    run.event("terminal", state=state, code=code)
    return {
        "COMPLETED": 0,
        "PREVIEW": 0,
        "ESCALATED": 2,
        "FAILED": 1,
        "CANCELLED": 130,
    }[state]


if __name__ == "__main__":
    sys.exit(main())
