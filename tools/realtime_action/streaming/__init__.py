"""Single-guide local vision execution. Opt in explicitly from a Harness."""

from .actor import Vision
from .episode import run_windows, verify_qwen4
from .feed import Frame, Halt, Point, Rect, Superseded, Surface, ms
from .local import load_qwen4
from .loop import Limits, assess, run
from .windows import WindowsScope, WindowsSurface

__all__ = [
    "Frame",
    "Halt",
    "Limits",
    "Point",
    "Rect",
    "Superseded",
    "Surface",
    "Vision",
    "WindowsScope",
    "WindowsSurface",
    "assess",
    "load_qwen4",
    "ms",
    "run",
    "run_windows",
    "verify_qwen4",
]
