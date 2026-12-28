"""Run one local Qwen4 episode on an authorized Windows foreground."""

from __future__ import annotations

import argparse
import json
import os
import sys
import uuid
from pathlib import Path

from .episode import run_windows, verification_prompt
from .local import load_qwen4
from .loop import Limits
from .windows import WindowsScope


def parse_args(argv):
    parser = argparse.ArgumentParser(
        prog="python -m tools.realtime_action.streaming",
        description=__doc__,
        allow_abbrev=False,
    )
    parser.add_argument(
        "--model", type=Path, required=True, help="local Qwen4 MLX directory"
    )
    parser.add_argument(
        "--size",
        type=int,
        nargs=2,
        default=(960, 544),
        metavar=("WIDTH", "HEIGHT"),
        help="MLX input in multiples of 32 (default 960 544)",
    )
    parser.add_argument(
        "--capture-helper",
        type=Path,
        required=True,
        help="maintained capture_go_agent.py",
    )
    parser.add_argument(
        "--output", type=Path, help="new private episode directory outside the checkout"
    )
    parser.add_argument(
        "--exe", required=True, help="required starting foreground executable"
    )
    parser.add_argument(
        "--allow-foreground",
        action="append",
        default=[],
        metavar="EXE",
        help="additional authorized executable, repeat once per program",
    )
    parser.add_argument("--pid", type=int, help="require this initial foreground PID")
    parser.add_argument("--generation", help="require this matched Rule generation")
    parser.add_argument(
        "--guide", type=Path, required=True, help="UTF-8 file with the fixed guide"
    )
    parser.add_argument(
        "--completion-check", required=True, help="separate visible condition for Qwen4"
    )
    parser.add_argument(
        "--apply", action="store_true", help="enable explicitly scoped pointer input"
    )
    parser.add_argument(
        "--allow",
        nargs="+",
        choices=["CLICK", "RIGHT"],
        help="allowed button operations in apply mode",
    )
    area = parser.add_mutually_exclusive_group()
    area.add_argument(
        "--region",
        nargs=4,
        type=int,
        metavar=("LEFT", "TOP", "RIGHT", "BOTTOM"),
        help="native input bounds, right and bottom exclusive",
    )
    area.add_argument(
        "--full-screen",
        action="store_true",
        help="permit points anywhere on the primary monitor",
    )
    parser.add_argument(
        "--motion-region",
        nargs=4,
        type=int,
        metavar=("LEFT", "TOP", "RIGHT", "BOTTOM"),
        help="tolerate small decorative motion isolated outside the input rectangle",
    )
    parser.add_argument(
        "--actions",
        type=int,
        default=0,
        help="input budget, 1–20 with --apply (default %(default)s)",
    )
    parser.add_argument(
        "--decisions",
        type=int,
        default=18,
        help="decision budget, up to 40 (default %(default)s)",
    )
    parser.add_argument(
        "--repeat",
        type=int,
        default=2,
        help="consecutive nearby attempts of the same kind (default %(default)s)",
    )
    parser.add_argument(
        "--seconds",
        type=float,
        default=100,
        help="time budget including verification, up to 900 (default %(default)s)",
    )
    parser.add_argument(
        "--max-age-ms",
        type=float,
        default=1700,
        help="maximum frame age, up to 5000 ms (default %(default)s)",
    )
    a = parser.parse_args(argv)
    if a.apply:
        if not a.allow or not 1 <= a.actions <= 20 or not (a.region or a.full_screen):
            parser.error(
                "--apply requires --allow, --actions 1..20 and --region or --full-screen"
            )
    elif a.allow or a.actions or a.region or a.full_screen or a.motion_region:
        parser.error("input scope requires --apply")
    if a.decisions > 40 or a.seconds > 900 or a.max_age_ms > 5000:
        parser.error("maximum 40 decisions, 900 seconds and 5000 ms frame age")
    try:
        a.scope = WindowsScope(
            a.exe,
            a.generation,
            tuple(a.allow or ()),
            tuple(a.region) if a.region else None,
            pid=a.pid,
            additional_foregrounds=tuple(a.allow_foreground),
            motion_region=tuple(a.motion_region) if a.motion_region else None,
        )
        a.limits = Limits(a.decisions, a.actions, a.seconds, a.repeat, a.max_age_ms)
        a.text = a.guide.expanduser().read_text(encoding="utf-8")
        question, _, plan = a.text.partition("\n")
        if not question.strip() or not plan.strip() or "<|" in a.text or "|>" in a.text:
            raise ValueError("expected a visual question followed by a fixed guide")
        verification_prompt(a.completion_check)
        a.capture_helper = a.capture_helper.expanduser().resolve(strict=True)
        if not a.capture_helper.is_file():
            raise ValueError("capture helper must be a file")
        if a.output is None:
            a.output = (
                Path.home() / ".local/state/windowsagent/realtime" / uuid.uuid4().hex
            )
        a.output = a.output.expanduser().resolve()
        if a.output.exists() or a.output.is_relative_to(
            Path(__file__).resolve().parents[3]
        ):
            raise ValueError(
                "select a new private output directory outside the checkout"
            )
    except (OSError, ValueError) as exc:
        parser.error(str(exc))
    return a


def main(argv=None):
    a = parse_args(argv)
    try:
        if not os.environ.get("WINDOWS_AGENT_HTTP_ORIGIN"):
            raise ValueError("source use-windows-pc/scripts/resolve-pc.sh first")
        print(f"Episode directory: {a.output}", file=sys.stderr, flush=True)
        vision, provenance = load_qwen4(a.model, tuple(a.size))
        result = run_windows(
            a.output,
            a.capture_helper,
            a.scope,
            vision,
            a.text,
            a.completion_check,
            a.limits,
            provenance=provenance,
        )
    except (Exception, KeyboardInterrupt) as exc:
        print(
            json.dumps(dict(accepted=False, reason=str(exc) or type(exc).__name__)),
            file=sys.stderr,
        )
        return 3
    print(json.dumps(dict(result, output=str(a.output)), ensure_ascii=False))
    if result["accepted"]:
        return 0
    return (
        3
        if result["end"] in ("error", "halt") or result.get("stage") == "verification"
        else 2
    )


if __name__ == "__main__":
    sys.exit(main())
