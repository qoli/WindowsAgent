"""Use only the named Rule's Harness tools. No live request on a lookup."""

from pathlib import Path
import sys

from .runtime import Stop

ROOT = Path(__file__).resolve().parents[2]


def for_executable(exe):
    if exe != "PathOfExileSteam.exe":
        return None
    for path in (
        ROOT / "Rules" / exe / "Tools",
        ROOT / ".agents/skills/use-windows-pc/scripts",
    ):
        if str(path) not in sys.path:
            sys.path.insert(0, str(path))
    import poe2_map

    return Campaign(poe2_map)


class Campaign:
    def __init__(self, provider):
        self.provider = provider

    def context(self, frame, generation):
        chapter = self.provider.visible_chapter(frame.image)
        if chapter is None:
            return None
        try:
            cached = self.provider.discover(chapter)
        except self.provider.StateError as exc:
            raise Stop(str(exc), "ESCALATED") from exc
        if cached["source"] == "CACHE_MISS":
            return cached
        w, h = cached["resolution"]
        return dict(
            chapter=chapter,
            source="CACHE",
            capturedAt=cached["capturedAt"],
            sameGeneration=cached["generation"] == generation,
            coordinates="full-screen 0..1000, historical only",
            areas=[
                dict(
                    name=p["name"],
                    access=p["availability"],
                    icon=p["icon"],
                    x=round(p["x"] * 1000 / (w - 1)),
                    y=round(p["y"] * 1000 / (h - 1)),
                )
                for p in cached["waypoints"]
            ],
        )

    def refresh(self, windows, chapter):
        windows.installation()
        windows.idle()
        before = windows.capture()
        if self.provider.visible_chapter(before.image) != chapter:
            raise Stop("MAP_CHAPTER_CHANGED", "ESCALATED")
        try:
            result = self.provider.refresh(
                chapter, windows.last_capture, check=windows.run.check
            )
        except self.provider.StateError as exc:
            raise Stop(str(exc), "ESCALATED") from exc
        # The stream's verified final park is an expected pointer movement.
        windows.cursor = (150, 118)
        windows.idle()
        after = windows.capture()
        if self.provider.visible_chapter(after.image) != chapter:
            raise Stop("MAP_CHAPTER_CHANGED", "ESCALATED")
        windows.run.event(
            "map.refreshed",
            chapter=chapter,
            invocation=result["invocationId"],
            capturedAt=result["capturedAt"],
            summary=result["summary"],
        )
        return after
