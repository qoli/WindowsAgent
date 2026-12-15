"""Bounded, one selected tool per turn. The Harness owns goals and escalation."""

from . import elements, resolver
from .campaign import for_executable
from .keys import literal_key
from .models import ESCAPE
from .runtime import Stop
from .view import CELLS, View, difference, mark_point, label_similarity, check_poi


MAX_INTERVENTIONS = 3


def validate_step(step, offered):
    """Private Harness grammar. Reject extra fields and stale element IDs."""
    if isinstance(step, dict):
        tool = step.get("tool")
        if tool == "press_key" and set(step) == {"tool", "key"}:
            literal_key(step["key"])
            return
        if tool == "element" and set(step) == {"tool", "id"}:
            if isinstance(step["id"], str) and step["id"] in offered:
                return
        if tool == "click_text" and set(step) == {"tool", "text", "poi"}:
            check_poi(step["poi"])
            text = step["text"]
            if isinstance(text, str) and text.strip() and len(text) <= 200:
                return
    raise Stop("INVALID_INTERVENTION")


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
        campaign_factory=for_executable,
    ):
        self.run, self.windows, self.models = run, windows, models
        self.text_replans = text_replans
        self.campaign_factory = campaign_factory
        self.mode, self.turns, self.operations = mode, turns, operations
        self.review, self.handoff, self.ocr = review, handoff, ocr

    def text_target(self, frame, candidate, turn, *, match=None):
        if self.ocr is None:
            raise Stop("PPOCR_NOT_ENABLED")
        match = match or self.ocr.resolve(frame, candidate, turn, "selected")
        roi = match.region or View.ocr_region(frame.image.size, candidate["poi"])
        detail = roi.render(frame.image)
        mark_point(detail, roi.project(match.center, detail.size), "X")
        detail.save(self.run.path / f"target-{turn}.png")

        def still_visible(fresh):
            live = self.ocr.resolve(fresh, candidate, turn, "preflight", region=roi)
            if live.text != match.text:
                raise Stop("TEXT_CHANGED", "ESCALATED")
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

    def intervene(self, turn, frame, reason, offered, attempt, used):
        self.run.check()
        if self.mode != "review" or not self.handoff or not self.review:
            raise Stop(reason, "ESCALATED")
        if attempt > MAX_INTERVENTIONS:
            raise Stop("INTERVENTION_LIMIT", "ESCALATED")
        if used >= self.operations:
            raise Stop("OPERATION_LIMIT", "ESCALATED")
        evidence = f"intervention-{turn}.png"
        frame.image.save(self.run.path / evidence)
        self.run.event(
            "intervention.request",
            view=turn,
            capture=frame.id,
            file=evidence,
            reason=reason,
            attempt=attempt,
            elements=list(offered),
        )
        step = self.handoff(turn)
        self.run.check()
        if step is None:
            raise Stop("INTERVENTION_DECLINED", "ESCALATED")
        validate_step(step, offered)
        self.run.event("intervention.selected", view=turn, candidate=step)
        return step

    def execute(self, frame):
        full = View.full(frame.image.size)
        feedback = None
        history = []
        n = 0
        text_misses = set()
        interventions = 0
        binding = None
        campaign = None
        if self.mode != "preview":
            self.windows.idle()
        for turn in range(1, self.turns + 1):
            self.run.check()
            changed = binding is not None and frame.binding is not binding
            if frame.binding is not binding:
                binding = frame.binding
                campaign = (
                    self.campaign_factory(binding.rule_id) if binding.rule_id else None
                )
            if changed:
                history.clear()
                text_misses.clear()
                if feedback.get("actor") == "Harness":
                    feedback = dict(
                        actor="Harness",
                        result=feedback["result"],
                        operation=feedback["selected"]["tool"],
                        foreground_changed=True,
                    )
                else:
                    feedback = dict(result=feedback["result"], foreground_changed=True)
            image = full.render(frame.image)
            context = dict(last_steps=history[-4:])
            context["foreground"] = dict(
                executable=binding.exe, changed=changed, rule=binding.rule_id
            )
            if campaign:
                saved = campaign.context(frame, binding.generation)
                if saved is not None:
                    context["campaign_map"] = saved
                    if feedback and feedback.get("travel_dispatched"):
                        context["travel_status"] = {
                            "destination": feedback["selected"]["target"],
                            "input_dispatched": True,
                            "map_still_visible": True,
                            "arrival_confirmed": False,
                        }
                    self.run.event(
                        "map.lookup",
                        view=turn,
                        chapter=saved["chapter"],
                        source=saved["source"],
                        capturedAt=saved.get("capturedAt"),
                    )
            self.run.event(
                "view",
                view=turn,
                capture=frame.id,
                native=full.bounds(),
                sent=image.size,
            )
            options, observation = self.models.propose(image, turn, context, feedback)
            choice = self.models.select(
                image, turn, options, dict(context, observation=observation)
            )
            self.run.check()
            reason = None
            item = None
            offered = {}
            if choice == ESCAPE:
                reason = "MODEL_HANDOFF"
            else:
                if choice not in options:
                    raise Stop("UNKNOWN_CHOICE")
                c = options[choice]
                self.run.event("selected", view=turn, choice=choice, candidate=c)
                if c["tool"] == "activate":
                    if n >= self.operations:
                        raise Stop("OPERATION_LIMIT", "ESCALATED")
                    item, offered = resolver.resolve(self, frame, c, turn, image)
                    if item is None:
                        reason = "ELEMENT_UNRESOLVED"
            if reason:
                interventions += 1
                c = self.intervene(turn, frame, reason, offered, interventions, n)
                if c["tool"] == "element":
                    item = offered[c["id"]]
            tool = c["tool"]
            feedback = dict(selected=c, observation=observation)
            if reason:
                feedback["actor"] = "Harness"
                if tool == "click_text":
                    feedback["selected"] = dict(tool="activate", target=c["text"])
                elif tool == "element":
                    feedback["selected"] = dict(
                        tool="activate",
                        kind=item.kind,
                        label=item.line.text if item.line else "",
                    )
            if tool == "wait":
                self.run.pause(1)
                frame = self.windows.capture(next_turn=True)
                feedback["result"] = "Waited one second. Fresh full screen. No input."
                history.append(feedback)
                continue
            if tool == "finish":
                if n == 0:
                    raise Stop("MISSING_PROOF", "ESCALATED")
                fresh = self.windows.capture()
                scores = self.models.verify(full.render(fresh.image), c, context)
                self.run.check()
                if min(scores.values()) < 0.9:
                    raise Stop("UNVERIFIED_GOAL", "ESCALATED")
                self.run.event("verified", capture=fresh.id, claim=c["target"])
                return
            if n >= self.operations:
                raise Stop("OPERATION_LIMIT", "ESCALATED")
            if tool == "press_key":
                key = c["key"]
            elif tool == "map_select":
                if not campaign or "campaign_map" not in context:
                    raise Stop("MAP_NOT_VISIBLE", "ESCALATED")
                index = context["campaign_map"]
                if c.get("map_refresh", False):
                    self.authorize(turn)
                    n += 1
                    frame = campaign.refresh(self.windows, index["chapter"])
                    feedback["result"] = (
                        "Updated this chapter's map evidence. No travel."
                    )
                    history.append(feedback)
                    continue
                point = campaign.resolve(index, c["target"])
                self.run.event(
                    "map.resolved",
                    view=turn,
                    chapter=index["chapter"],
                    name=c["target"],
                    nativePoint=point,
                    capturedAt=index["capturedAt"],
                )
                marked = image.copy()
                mark_point(marked, full.project(point, marked.size), "X")
                marked.save(self.run.path / f"target-{turn}.png")

                def preflight(fresh, expected=index):
                    if campaign.context(fresh, binding.generation) != expected:
                        raise Stop("MAP_CHANGED", "ESCALATED")

            elif tool in ("activate", "element"):
                if item is None:
                    raise Stop("INVALID_CANDIDATE")
                point = item.center
                if item.line:
                    tool = "click_text"
                    poi = [
                        v * CELLS // size + 1
                        for v, size in zip(point, frame.image.size)
                    ]
                    label = dict(text=item.line.text, poi=poi)
                    point, preflight = self.text_target(
                        frame, label, turn, match=item.line
                    )
                else:
                    tool = "click_element"
                    preflight = elements.guard(frame, point, item.box.bounds())
                    marked = image.copy()
                    mark_point(marked, full.project(point, marked.size), "X")
                    marked.save(self.run.path / f"target-{turn}.png")
                self.run.event(
                    "resolver.bound",
                    view=turn,
                    capture=frame.id,
                    nativePoint=point,
                    kindName=item.kind,
                    score=item.score,
                )
            elif tool == "click_element":
                report = self.windows.elements(frame)
                point, box, confidence, preflight = elements.resolve(frame, c, report)
                self.run.event(
                    "element.selected",
                    view=turn,
                    capture=frame.id,
                    request=report["requestId"],
                    box=box,
                    confidence=confidence,
                    nativePoint=point,
                )
                marked = image.copy()
                mark_point(marked, full.project(point, marked.size), "X")
                marked.save(self.run.path / f"target-{turn}.png")
            elif tool == "click_text":
                attempt = (c["text"], tuple(c["poi"]))
                if attempt in text_misses:
                    raise Stop("REPEATED_TEXT_MISS", "ESCALATED")
                try:
                    point, preflight = self.text_target(frame, c, turn)
                except Stop as exc:
                    if (
                        reason
                        or exc.code != "TEXT_NOT_FOUND"
                        or len(text_misses) >= self.text_replans
                    ):
                        raise
                    text_misses.add(attempt)
                    feedback.update(
                        result="No input. PP-OCR did not find the label even on the full screen. Recheck the visible label.",
                        code=exc.code,
                    )
                    self.run.event(
                        "replan", view=turn, reason=exc.code, attempt=len(text_misses)
                    )
                    history.append(feedback)
                    continue
            else:
                raise Stop("INVALID_CANDIDATE")
            self.authorize(turn)
            n += 1
            if tool == "press_key":
                self.windows.press_key(frame, key)
            else:
                self.windows.dispatch(frame, tool, point, preflight)
            self.run.pause(0.9)
            after = self.windows.capture(next_turn=True)
            feedback["result"] = (
                "Input dispatched only. Verify effect on new full frame."
            )
            if reason:
                feedback["result"] = (
                    "Harness dispatched one input. Check the new screen against the original goal."
                )
                self.run.event(
                    "intervention.result",
                    view=turn,
                    before=frame.id,
                    current=after.id,
                    operation=tool,
                    result="dispatched",
                )
            if tool == "map_select":
                feedback["travel_dispatched"] = True
            feedback["sceneChange"] = difference(frame.image, after.image)
            frame = after
            text_misses.clear()
            history.append(feedback)
        raise Stop("TURN_LIMIT", "ESCALATED")

    def authorize(self, turn):
        if self.mode == "preview":
            raise Stop("NO_INPUT", "PREVIEW")
        if self.review and not self.review(turn):
            raise Stop("REVIEW_DECLINED", "ESCALATED")
        self.run.check()
