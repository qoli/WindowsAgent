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
        return dict(
            chapter=chapter,
            source="CACHE",
            capturedAt=cached["capturedAt"],
            sameGeneration=cached["generation"] == generation,
            coordinates="native screen pixels, historical only",
            areas=[
                dict(
                    name=p["name"],
                    access=p["availability"],
                    interactable=p["availability"] == "AVAILABLE",
                    icon=p["icon"],
                    x=p["x"],
                    y=p["y"],
                )
                for p in cached["waypoints"]
            ],
        )

    def resolve(self, index, target):
        """Resolve one name in the exact local snapshot offered to the selector."""
        if index["source"] != "CACHE":
            raise Stop("MAP_CACHE_MISS", "ESCALATED")
        if not index["sameGeneration"]:
            raise Stop("MAP_GENERATION_CHANGED", "ESCALATED")
        matches = [area for area in index["areas"] if area["name"] == target]
        if not target.strip() or len(matches) != 1:
            raise Stop("MAP_NAME_NOT_UNIQUE", "ESCALATED")
        area = matches[0]
        if not area["interactable"] or area["access"] != "AVAILABLE":
            raise Stop("MAP_NOT_INTERACTABLE", "ESCALATED")
        return area["x"], area["y"]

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
