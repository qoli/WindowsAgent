"""A short-lived Mac-owned plan per manual item, served over the existing bridge."""

from collections import OrderedDict
from dataclasses import dataclass
import json
import re
from threading import Event
import time

from appraisal import STRATEGY, Vocabulary, plan, require
from qwen_client import Qwen, ModelUnavailable

MODES = ("appraise", "appraise-round")
_ID = re.compile("[0-9a-f]{32}")
_SPEED = "x2250533757"
_CAST = "x2891184298"


def _valid_id(value):
    return isinstance(value, str) and _ID.fullmatch(value) is not None


@dataclass
class Review:
    request: dict
    item: object
    steps: list
    until: float
    expected: int = 1


class Comparison:
    """Executed only after both an approved plan and its matching next-round request."""

    def __init__(self, service, payload, target):
        self.service = service
        self.payload = payload
        self.target = target
        self.values = {r.key: r.value for r in target.item.rolls}
        self.fields = {f["key"] for f in target.steps[target.expected - 1]["filters"]}
        # Extra-mod annotations depend on the reference item, not just on the
        # search. Never re-use an annotation for a different reference roll.
        self.cache_key = (
            STRATEGY,
            service.vocab.digest,
            target.request["source"],
            json.dumps(payload, sort_keys=True, separators=(",", ":")),
            tuple(sorted(self.values.items())),
        )

    def extra(self, item):
        """Filter known material differences before seller/listing data is discarded."""
        req = self.target.request
        require(isinstance(item, dict) and item.get("baseType") == req["base"])
        require(
            item.get("identified") is True
            and item.get("corrupted", False) is req["corrupted"]
        )
        require(str(item.get("rarity", "")).lower() == req["rarity"])
        if req["rarity"] == "unique":
            require(item.get("name") == req["name"])
        explicit = item.get("explicitMods", [])
        require(isinstance(explicit, list))
        extra = False
        seen = set()
        for mod in explicit:
            require(isinstance(mod, dict))
            if mod.get("domain") != "explicit":
                continue
            m = re.fullmatch(
                r"(?:stat\.)?explicit\.stat_([0-9]{1,10})", mod.get("hash") or ""
            )
            if not m:
                continue
            key = "x" + m[1]
            seen.add(key)
            value = re.search(r"(?<![-\d])\d+(?:\.\d+)?", mod.get("description") or "")
            if not value:
                continue
            value = float(value[0])
            before = self.values.get(key, 0)
            if key in self.service.vocab.level_keys and value > before:
                extra = True
            if key == _SPEED and (
                self.target.item.group == "jewel" or self.target.item.slot == "鞋子"
            ):
                extra |= value > before
            if key == _CAST and before:
                extra |= value > max(1.35 * before, before + 5)
        # Missing or misclassified stat provenance is not evidence of a match.
        require(all(not k.startswith("x") or k in seen for k in self.fields))
        return extra

    def stop(self):
        self.target.expected = 0

    def cached(self, now):
        entry = self.service.cache.get(self.cache_key)
        if entry is None:
            return None
        if not 0 <= now - entry["sampledAt"] < (300 if entry["total"] else 45):
            self.service.cache.pop(self.cache_key, None)
            return None
        self.target.expected += 1
        return {**entry, "reused": True}

    def finish(self, result, now):
        if result.get("error") or result.get("partial") is not False:
            self.stop()
            return result
        self.target.expected += 1
        entry = {**result, "sampledAt": int(now), "reused": False}
        if self.service.use_cache:
            self.service.cache[self.cache_key] = entry
            if len(self.service.cache) > 128:
                self.service.cache.popitem(last=False)
        return entry


class Planner:
    """Single-flight Qwen4 planning. The SFTP reader and OCR never wait for inference."""

    def __init__(
        self, league, vocab, model, executor, build_request, log, use_cache=True
    ):
        self.league, self.vocab, self.model = league, vocab, model
        self.executor, self.build_request, self.log = executor, build_request, log
        self.use_cache = use_cache
        self.cache = OrderedDict()
        self.job = None
        self.current = None

    @classmethod
    def from_settings(
        cls, state, settings, bases, variants, executor, build_request, log
    ):
        if settings.get("smartPricing") is not True:
            return None
        vocab = Vocabulary.load(state, settings, bases, variants)
        return cls(
            settings["league"],
            vocab,
            Qwen(settings["qwenPort"]),
            executor,
            build_request,
            log,
            settings.get("priceCache") is True,
        )

    def cancel(self):
        if self.job:
            self.job[2].set()
        self.current = None

    def poll(self, req, channel, now):
        if self.current:
            orig = self.current.request
            if now > self.current.until or (
                req is not None
                and req != orig
                and not (
                    isinstance(req, dict)
                    and req.get("mode") == "appraise-round"
                    and req.get("planId") == orig["id"]
                )
            ):
                self.current = None
        if not self.job:
            return
        original, item, cancelled, task, start = self.job
        if req != original or now - start > 9:
            cancelled.set()
        if not task.done():
            return
        self.job = None
        if cancelled.is_set():
            self.log("Qwen4 cancelled")
            return
        try:
            steps = task.result()
        except (
            ModelUnavailable,
            ValueError,
            TypeError,
            KeyError,
            OverflowError,
        ) as exc:
            self.log(
                "Qwen4 unavailable " + type(exc).__name__ + " " + str(exc)[:60]
                if isinstance(exc, ModelUnavailable)
                else "Qwen4 invalid result"
            )
            channel.reply(req, {"error": "MODEL"})
            return
        self.log(
            f"Qwen4 reviewed {len(item.rolls)} rolls, {len(steps)} rounds, {round(1000 * (now - start))} ms"
        )
        if not steps:
            channel.reply(req, {"error": "NO_MATCH"})
            return
        self.current = Review(original, item, steps, start + 23)
        channel.reply(req, {"plan": steps})

    def dispatch(self, req, worker, channel, now):
        if not _valid_id(req.get("id")) or req.get("league") != self.league:
            return False
        try:
            require(type(req["at"]) is int and -4 <= now - req["at"] < 10)
            if req["mode"] == "appraise":
                if self.job:
                    return False
                self.current = None
                item = self.vocab.read(req)
                cancel = Event()
                task = self.executor.submit(
                    plan, item, self.model, time.monotonic() + 8.5, cancel
                )
                self.job = (req, item, cancel, task, now)
                return True
            target = self.current
            require(
                set(req) == {"mode", "id", "at", "league", "planId", "round"}
                and req["mode"] == "appraise-round"
            )
            require(
                target
                and now <= target.until
                and target.request["id"] == req["planId"]
                and req["id"] != req["planId"]
            )
            require(
                type(req["round"]) is int
                and 1 <= req["round"] <= len(target.steps)
                and req["round"] == target.expected
            )
            original = target.request
            question = {
                k: original[k]
                for k in ("league", "base", "name", "rarity", "corrupted")
                if k in original
            }
            question.update(
                id=req["id"],
                at=req["at"],
                unidentified=False,
                filters=target.steps[req["round"] - 1]["filters"],
            )
            payload = self.build_request(
                question, {r.key: r.value for r in target.item.rolls}
            )
            call = Comparison(self, payload, target)
            return worker.submit(req, payload, channel, now, call)
        except (KeyError, TypeError, ValueError, OverflowError, RecursionError):
            self.current = None
            channel.reply(req, {"error": "REQUEST"})
            self.log("Qwen4 invalid " + req["mode"])
            return True
