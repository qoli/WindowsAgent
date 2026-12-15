"""Bounded, one selected tool per turn. The Harness owns goals and escalation."""

from .models import ESCAPE, POINTS
from .runtime import Stop
from .view import SCREEN, View, difference, mark_point, label_similarity


class Controller:
    def __init__(
        self,
        run,
        windows,
        models,
        mode,
        turns,
        operations,
        review=None,
        handoff=None,
        ocr=None,
        text_replans=0,
        campaign=None,
    ):
        self.run, self.windows, self.models = run, windows, models
        self.text_replans = text_replans
        self.campaign = campaign
        self.mode, self.turns, self.operations = mode, turns, operations
        self.review, self.handoff, self.ocr = review, handoff, ocr

    def text_target(self, frame, candidate, turn):
        if self.ocr is None:
            raise Stop("PPOCR_NOT_ENABLED")
        match = self.ocr.resolve(frame, candidate, turn, "selected")
        roi = View.region(frame.image.size, candidate["poi"])
        detail = roi.render(frame.image)
        mark_point(detail, roi.project(match.center, detail.size), "X")
        detail.save(self.run.path / f"target-{turn}.png")

        def still_visible(fresh):
            live = self.ocr.resolve(fresh, candidate, turn, "preflight")
            # Never retarget on a newer frame. The already selected point must
            # remain close to the center of the very same visible text.
            x, y = match.center
            u, v = live.center
            if abs(x - u) > min(4, live.box.width // 4) or abs(y - v) > min(
                4, live.box.height // 4
            ):
                raise Stop("TEXT_MOVED", "ESCALATED")
            overlap, correlation = label_similarity(
                frame.image, fresh.image, match.box, live.box
            )
            self.run.event(
                "ocr.alignment",
                view=turn,
                before=frame.id,
                current=fresh.id,
                overlap=round(overlap, 5),
                correlation=round(correlation, 5),
            )
            if overlap < 0.75 or correlation < 0.90:
                raise Stop("TEXT_CHANGED", "ESCALATED")

        return match.center, still_visible

    def execute(self, frame):
        full = View.region(frame.image.size, SCREEN)
        cells = SCREEN
        feedback = None
        history = []
        n = 0
        misses = 0
        text_misses = set()
        missed_poi = None
        guidance = ""
        if self.mode != "preview":
            self.windows.idle()
        for turn in range(1, self.turns + 1):
            self.run.check()
            view = View.region(frame.image.size, cells)
            image = view.render(frame.image)
            context = dict(
                guidance=guidance,
                visible_cells=cells,
                last_steps=history[-4:],
            )
            if self.campaign and view == full:
                saved = self.campaign.context(frame, self.windows.generation)
                if saved is not None:
                    context["campaign_map"] = saved
                    self.run.event(
                        "map.lookup",
                        view=turn,
                        chapter=saved["chapter"],
                        source=saved["source"],
                        capturedAt=saved.get("capturedAt"),
                    )
            if missed_poi:
                context["missed_poi"] = missed_poi
                missed_poi = None
            self.run.event(
                "view",
                view=turn,
                capture=frame.id,
                cells=cells,
                native=view.bounds(),
                sent=image.size,
            )
            options, observation = self.models.propose(image, turn, context, feedback)
            choice = self.models.select(
                image, turn, options, dict(context, observation=observation)
            )
            self.run.check()
            if choice == ESCAPE:
                if not self.handoff or not (guidance := self.handoff(turn)):
                    raise Stop("MODEL_HANDOFF", "ESCALATED")
                feedback = dict(
                    result="Returned to Harness. New full view. No input.",
                    guidance=guidance,
                )
                history.append(feedback)
                frame = self.windows.capture()
                cells = SCREEN
                continue
            if choice not in options:
                raise Stop("UNKNOWN_CHOICE")
            c = options[choice]
            tool = c["tool"]
            point = view.point(c["x"], c["y"]) if tool in POINTS else None
            feedback = dict(selected=c, observation=observation)
            self.run.event(
                "selected", view=turn, choice=choice, nativePoint=point, candidate=c
            )
            if tool == "inspect":
                cells = tuple(c["poi"])
                feedback["result"] = (
                    "Read-only detail. Absolute cell IDs retained. No input."
                )
            elif tool == "overview":
                cells = SCREEN
                feedback["result"] = "Full view. No input."
            elif tool == "wait":
                self.run.pause(1)
                frame = self.windows.capture()
                feedback["result"] = "Waited for a new frame."
            elif tool == "map_refresh":
                if not self.campaign or "campaign_map" not in context:
                    raise Stop("MAP_NOT_VISIBLE", "ESCALATED")
                if self.mode == "preview":
                    raise Stop("NO_INPUT", "PREVIEW")
                if n >= self.operations:
                    raise Stop("OPERATION_LIMIT", "ESCALATED")
                if self.review and not self.review(turn):
                    raise Stop("REVIEW_DECLINED", "ESCALATED")
                self.run.check()
                n += 1
                frame = self.campaign.refresh(
                    self.windows, context["campaign_map"]["chapter"]
                )
                feedback["result"] = "Updated this chapter's map evidence. No travel."
            elif tool == "finish":
                if n == 0 or view != full:
                    raise Stop("MISSING_PROOF", "ESCALATED")
                fresh = self.windows.capture()
                scores = self.models.verify(full.render(fresh.image), c, context)
                self.run.check()
                if min(scores.values()) < 0.9:
                    raise Stop("UNVERIFIED_GOAL", "ESCALATED")
                self.run.event("verified", capture=fresh.id, claim=c["target"])
                return
            else:
                if n >= self.operations:
                    raise Stop("OPERATION_LIMIT", "ESCALATED")
                check_text = None
                if tool == "click_text":
                    attempt = (c["text"], tuple(c["poi"]))
                    if attempt in text_misses:
                        raise Stop("REPEATED_TEXT_MISS", "ESCALATED")
                    try:
                        point, check_text = self.text_target(frame, c, turn)
                    except Stop as exc:
                        if (
                            exc.code not in ("TEXT_NOT_FOUND", "TEXT_CLIPPED")
                            or len(text_misses) >= self.text_replans
                        ):
                            raise
                        text_misses.add(attempt)
                        missed_poi = c["poi"]
                        feedback.update(
                            result="No input. PP-OCR did not confirm the whole exact label in the marked gold rectangle. Reassess from the image using cell addresses. No coordinate bypass.",
                            code=exc.code,
                        )
                        self.run.event(
                            "replan",
                            view=turn,
                            reason=exc.code,
                            attempt=len(text_misses),
                        )
                        history.append(feedback)
                        continue
                    tool = "click"
                else:
                    if text_misses and tool == "click":
                        raise Stop("UNRESOLVED_TEXT", "ESCALATED")
                    scores = self.models.verify(image, c, context, point)
                    self.run.check()
                    if min(scores.values()) < 0.85:
                        misses += 1
                        if misses >= 3:
                            raise Stop("UNVERIFIED_INPUT", "ESCALATED")
                        feedback["result"] = (
                            "Vetoed: unverified target or scope. No input. Inspect before another attempt."
                        )
                        history.append(feedback)
                        continue
                if self.mode == "preview":
                    raise Stop("NO_INPUT", "PREVIEW")
                if self.review and not self.review(turn):
                    raise Stop("REVIEW_DECLINED", "ESCALATED")
                self.run.check()
                n += 1
                self.windows.dispatch(frame, tool, point, c.get("key"), check_text)
                self.run.pause(0.9 if tool == "click" else 0.45)
                after = self.windows.capture()
                feedback["result"] = (
                    "Input dispatched only. Verify effect on new full frame."
                )
                feedback["sceneChange"] = difference(frame.image, after.image)
                cells, frame = SCREEN, after
                text_misses.clear()
            history.append(feedback)
        raise Stop("TURN_LIMIT", "ESCALATED")
