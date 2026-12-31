"""A short-lived Mac-owned plan per manual item, served over the existing bridge."""

from collections import OrderedDict
from dataclasses import dataclass
import json
import math
import re
from threading import Event
import time

from appraisal import (
    CHARGE_RATES,
    NUMBER,
    PREFIX,
    REDUCED_CHARGES,
    STAT,
    STRATEGY,
    Vocabulary,
    attach_effects,
    domain_of,
    plan,
    require,
    trade_stat,
)
from weights import WeightTable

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
    narrow: dict | None = None
    has_comparable: bool = False


def _modifiers(item):
    # Trade can put fractured and crafted effects inside explicitMods. Never
    # infer provenance from the array alone or from a matching numeric suffix.
    for group in (
        "explicitMods",
        "runeMods",
        "craftedMods",
        "fracturedMods",
        "desecratedMods",
        "enchantMods",
    ):
        rows = item.get(group, [])
        require(isinstance(rows, list))
        for mod in rows:
            require(isinstance(mod, dict))
            domain = mod.get("domain")
            require(domain is None or isinstance(domain, str))
            if domain not in PREFIX:
                continue
            stat = mod.get("hash")
            require(stat is None or isinstance(stat, str))
            m = STAT.fullmatch((stat or "").removeprefix("stat."))
            if not m or m[1] != domain:
                continue
            key = PREFIX[domain] + m[2]
            if domain_of(key) != domain:
                continue
            if group != "explicitMods":
                require(group == domain + "Mods")
            flags = mod.get("flags", {})
            require(isinstance(flags, dict))
            # Trade can report a fractured craft with both flags. Trust the
            # matching fractured hash and domain only. It must never serve
            # as a crafted or a normal explicit roll.
            marked = {d for d in ("crafted", "desecrated", "fractured") if flags.get(d)}
            require(
                marked <= {domain}
                or (
                    domain == "fractured"
                    and marked == {"crafted", "fractured"}
                    and flags["crafted"] is True
                    and flags["fractured"] is True
                )
            )
            description = mod.get("description")
            require(description is None or isinstance(description, str))
            yield key, description or ""


def _number(item, key, *, flat=False, reference=""):
    """Independent evidence for a strictly better substitute. Unknown stays unknown."""
    if key in ("dps", "pdps", "edps", "ar", "ev", "es"):
        n = (item.get("metrics") or {}).get(key)
        if type(n) in (int, float) and 0 < n < 1e7 and math.isfinite(n):
            return n
    if key in ("crit", "aps", "spirit"):
        label = {
            "crit": "Critical Hit Chance",
            "aps": "Attacks per Second",
            "spirit": "Spirit",
        }[key]
        values = [
            p["values"]
            for p in item.get("properties", [])
            if re.sub(r"\[(?:[^\]|]+\|)?([^\]]+)\]", r"\1", p.get("name", "")) == label
        ]
        if len(values) == 1 and len(values[0]) == 1:
            match = re.fullmatch(
                r"(\d+(?:\.\d+)?)" + ("%" if key == "crit" else ""), values[0][0]
            )
            if match:
                return float(match[1])
    if domain_of(key):
        matches = [text for k, text in _modifiers(item) if k == key]
        if len(matches) == 1:
            # The singular trade text has no digit. Only this exact stat
            # and its known singular translation prove one additional arrow.
            if key[1:] == "3885405204" and re.fullmatch(
                r"Bow (?:Attacks|\[Attack\|Attacks\]) fire an additional Arrow",
                matches[0],
            ):
                return 1
            if key == REDUCED_CHARGES:
                text = re.sub(r"\[(?:[^\]|]+\|)?([^\]]+)\]", r"\1", matches[0])
                match = re.fullmatch(r"(\d+)% reduced Charges per [uU]se", text)
                return int(match[1]) if match else None
            text = re.sub(r"\[(?:[^\]|]+\|)?([^\]]+)\]", r"\1", matches[0])
            pattern = r"[+-]?\d+(?:\.\d+)?"
            nums = re.findall(pattern, text)
            if flat and len(nums) == 2:
                # Thorns and ally damage have no leading "Adds". Only
                # admit these pairs against the exact pinned translation.
                template = re.sub(pattern, "#", text)
                if not template.startswith("Adds # to # ") and not (
                    "# to #" in reference
                    and template.casefold() == reference.casefold()
                ):
                    return None
                lo, hi = map(float, nums)
                if 0 < lo <= hi <= 50000:
                    return (lo + hi) / 2
            if (
                not flat
                and len(nums) == 1
                and not re.search(r"\b(?:less|reduced)\b", text, re.I)
            ):
                return float(nums[0])
    return None


def _effect_query(payload, effects):
    # Independent count groups are ANDed. Putting all alternatives in one
    # group would allow two life rolls to stand in for a missing resistance.
    families = {trade_stat(k): (k, p) for k, p in effects.items() if k != "res"}
    if not families:
        return
    query = payload["query"]
    (original,) = query["stats"]
    require(original["type"] == "and")
    exact, groups = [], []
    for stat in original["filters"]:
        family = families.pop(stat["id"], None)
        if not family:
            exact.append(stat)
            continue
        key, prefixes = family
        filters = [stat] + [dict(stat, id=trade_stat(p + key[1:])) for p in prefixes]
        groups.append(dict(type="count", value={"min": 1}, filters=filters))
    if exact:
        groups.insert(0, dict(type="and", filters=exact))
    require(
        not families
        and len(groups) <= 4
        and sum(len(g["filters"]) for g in groups) <= 20
    )
    query["stats"] = groups


class Comparison:
    """Executed only after both an approved plan and its matching next-round request."""

    def __init__(self, service, payload, target):
        self.service = service
        self.payload = payload
        self.target = target
        self.spread = target.item.strategy == STRATEGY
        self.values = {r.key: r.value for r in target.item.search_rolls}
        self.rolls = {r.key: r for r in target.item.search_rolls}
        step = target.steps[target.expected - 1]
        self.fields = {f["key"]: f["min"] for f in step["filters"]}
        self.reference = step.get("role") == "reference"
        self.possible_rune = step.get("possibleRune", False)
        self.effects = step.get("effects", {})
        self.special = set()
        if self.effects:
            require(
                target.item.visible_reference
                and self.effects
                == {k: v for k, v in target.item.effects if k in self.fields}
            )
            _effect_query(payload, self.effects)
        # Extra-mod annotations depend on the reference item, not just on the
        # search. Never re-use an annotation for a different reference roll.
        self.cache_key = (
            target.item.strategy,
            service.vocab.digest,
            target.request["source"],
            json.dumps(payload, sort_keys=True, separators=(",", ":")),
            # Integer minima alone collapse distinct point-damage rolls
            # such as 10–16 and 10–17, which have different ceilings.
            tuple(sorted((r.key, r.value, r.line) for r in target.item.search_rolls)),
            tuple((f["key"], f["min"]) for f in target.steps[0]["filters"]),
            target.steps[0].get("role"),
            self.reference,
            tuple(sorted(self.effects.items())),
            self.possible_rune,
        )

    def _roll_value(self, item, key, roll):
        ref = (
            self.service.vocab.index.get(roll.template, {}).get("ref", "")
            if roll.flat
            else ""
        )
        return _number(item, key, flat=roll.flat, reference=ref)

    def _resistance_total(self, item):
        # The target's total was built from distinct elemental effects. Use
        # the same rule for a listing, without adding two copies of one stat.
        from buyers import ELEMENTAL_RESISTS

        v = self.service.vocab
        observed = self.target.item
        special = set()
        values = []
        for template in ELEMENTAL_RESISTS:
            spec = v.index.get(template)
            if not spec or not spec["stat"]:
                continue
            suffix = spec["stat"].split("_")[-1]
            prefixes = v.equivalent_sources(
                template,
                observed.group,
                observed.pool,
                self.target.request["corrupted"],
            )
            hits = []
            for prefix in "x" + prefixes:
                n = _number(item, prefix + suffix)
                if n is not None and n > 0:
                    hits.append(n)
                    if prefix != "x":
                        special.add(prefix)
            if hits:
                values.append(max(hits))
        return (sum(values) if len(values) >= 2 else None), special

    def exclusion(self, item):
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
        if "ilvl" in self.fields:
            level = item.get("ilvl")
            require(type(level) is int and self.fields["ilvl"] <= level <= 100)
        extra = False
        seen = set()
        for key, text in _modifiers(item):
            seen.add(key)
            canonical = "x" + key[1:]
            before = self.values.get(
                canonical if key[0] in self.effects.get(canonical, "") else key, 0
            )
            value = re.search(r"(?<![-\d])\d+(?:\.\d+)?", text)
            if not value:
                continue
            value = float(value[0])
            levels = self.service.vocab.level_keys
            if (key in levels or canonical in levels) and value > before:
                extra = True
            if canonical == _SPEED and (
                self.target.item.group == "jewel" or self.target.item.slot == "鞋子"
            ):
                extra |= value > before
            if canonical == _CAST and before:
                extra |= value > max(1.35 * before, before + 5)
        required = {k for k in self.fields if domain_of(k)}
        special = set()
        for key, prefixes in self.effects.items():
            if key == "res":
                total, origins = self._resistance_total(item)
                if total is None or total < self.fields[key]:
                    return "otherDomain"
                special.update(origins)
                continue
            matches = {p + key[1:] for p in "x" + prefixes} & seen
            if not matches:
                continue
            # Each match must meet the minimum independently. Never add
            # several smaller rolls or infer the source from displayed text.
            numbers = {k: self._roll_value(item, k, self.rolls[key]) for k in matches}
            require(all(n is not None and n > 0 for n in numbers.values()))
            if max(numbers.values()) < self.fields[key]:
                # Trade can return a split total (e.g. 133 explicit and
                # 33 fractured for a minimum of 163). The evidence is
                # complete but no one source qualifies. Exclude this offer
                # without throwing out the other independent listings.
                require(len(numbers) > 1 and sum(numbers.values()) >= self.fields[key])
                return "otherDomain"
            special.update(k[0] for k in matches if k != key)
            required.remove(key)
        missing = required - seen
        require({k[1:] for k in missing} <= {k[1:] for k in seen})
        if missing:
            return "otherDomain"
        for key in required:
            if (
                self.target.item.group == "flask"
                or self.rolls[key].source
                or "|" in key
                or key in CHARGE_RATES
            ):
                n = self._roll_value(item, key, self.rolls[key])
                require(n is not None and n >= self.fields[key])
        if not extra:
            self.special.update(special)
        return "extra" if extra else ""

    def better(self, item):
        # Compare against the original, unrelaxed condition set, even when
        # the current round is broader. Never use unknown evidence as a cap.
        if (
            self.reference
            or self.possible_rune
            or self.special
            or len(self.fields) < len(self.target.steps[0]["filters"])
        ):
            return False
        if any(r.source and r.key not in self.fields for r in self.rolls.values()):
            return False
        improved = False
        for f in self.target.steps[0]["filters"]:
            key = f["key"]
            roll = self.rolls[key]
            original = f["min"]
            if key == "res" and key in self.effects:
                n, special = self._resistance_total(item)
                if special:
                    return False
            elif key == "res":
                from buyers import explicit_resistances

                numbers = [
                    _number(item, k)
                    for k in explicit_resistances(self.service.vocab.index)
                ]
                known = [n for n in numbers if n is not None and n > 0]
                n = sum(known) if len(known) >= 2 else None
            else:
                n = self._roll_value(item, key, roll)
                if domain_of(key):
                    # Integer trade minima may round down. Compare actual
                    # values (including both endpoints) for a ceiling.
                    raw = [float(m[1]) for m in NUMBER.finditer(roll.line)]
                    if len(raw) != (2 if roll.flat else 1):
                        return False
                    original = sum(raw) / len(raw)
            if n is None or n < original:
                return False
            improved |= n > original
        return improved

    def advance(self, entry):
        t = self.target
        t.expected += 1
        if not self.spread:
            return entry
        usable = any(
            not (o.get("otherDomain") or o.get("extra") or o.get("repeat"))
            for o in entry["offers"]
        )
        t.has_comparable |= usable
        # A large hit count alone says nothing about the sampled items.
        # A complete, entirely excluded sample still permits relaxation.
        excluded = bool(entry["offers"]) and not usable
        if self.reference and usable:
            t.steps = t.steps[: t.expected - 1]
        elif entry["total"] > 100 and not excluded:
            t.steps = t.steps[: t.expected - 1]
            if not self.reference and t.expected == 2 and t.narrow:
                t.steps.append(t.narrow)
            elif (
                not self.reference
                and t.expected == 3
                and t.steps[1].get("role") != "narrow"
            ):
                from buyers import tighten

                middle = tighten(t.item, *t.steps)
                if middle:
                    attach_effects(t.item, middle)
                    t.steps.append(middle)
        if (
            t.has_comparable
            and t.expected <= len(t.steps)
            and t.steps[t.expected - 1].get("role") == "reference"
        ):
            t.steps = t.steps[: t.expected - 1]
        result = {**entry, "strategy": STRATEGY}
        if t.expected <= len(t.steps):
            result["nextStep"] = t.steps[t.expected - 1]
        return result

    def stop(self):
        self.target.expected = 0

    def cached(self, now):
        entry = self.service.cache.get(self.cache_key)
        if entry is None:
            return None
        if not 0 <= now - entry["sampledAt"] < (300 if entry["total"] else 45):
            self.service.cache.pop(self.cache_key, None)
            return None
        return self.advance({**entry, "reused": True})

    def finish(self, result, now):
        if result.get("error") or result.get("partial") is not False:
            self.stop()
            return result
        entry = {
            **result,
            "sampledAt": result.get("sampledAt", int(now)),
            "reused": False,
        }
        if self.special:
            entry["special"] = "".join(sorted(self.special))
            # An earlier ordinary listing may have passed better() before
            # the first special source was seen. A mixed round has no cap.
            entry["offers"] = [
                {k: v for k, v in offer.items() if k != "better"}
                for offer in result["offers"]
            ]
        if self.service.use_cache:
            self.service.cache[self.cache_key] = entry
            if len(self.service.cache) > 128:
                self.service.cache.popitem(last=False)
        return self.advance(entry)


class Planner:
    """One local, cancellable comparison at a time. No inference service."""

    def __init__(
        self, league, vocab, table, executor, build_request, log, use_cache=True
    ):
        self.league, self.vocab, self.table = league, vocab, table
        self.executor, self.build_request, self.log = executor, build_request, log
        self.use_cache = use_cache
        self.impact = None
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
            WeightTable.load(state, settings, vocab),
            executor,
            build_request,
            log,
            settings.get("priceCache") is True,
        )

    def cancel(self):
        if self.job:
            self.job[2].set()
        self.current = None

    def _impact_plan(self, req, item, deadline, cancel):
        evidence = self.impact.evaluate(req["base"], item, self.table, cancel, deadline)
        steps = plan(item, self.table, deadline, cancel, evidence)
        receipt = evidence.receipt() if evidence else None
        return steps, receipt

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
            self.log("Weights cancelled")
            return
        try:
            result = task.result()
            steps, impact = result if isinstance(result, tuple) else (result, None)
            receipt = dict(
                strategy=STRATEGY,
                weightsId=self.table.digest,
                ranking=self.table.receipt(item),
            )
            if impact:
                receipt["impact"] = impact
                self.log("POE2WAY impact " + impact["status"] + " " + impact["page"])
        except (TimeoutError, ValueError, TypeError, KeyError, OverflowError) as exc:
            self.log("Weights unavailable " + type(exc).__name__)
            channel.reply(req, {"error": "WEIGHTS"})
            return
        self.log(
            f"Weights reviewed {len(item.rolls)} rolls, {len(steps)} rounds, "
            f"{item.omitted_base_lines} base matches excluded, {round(1000 * (now - start))} ms"
        )
        if not steps:
            channel.reply(req, {**receipt, "error": "NO_MATCH"})
            return
        narrow = steps[0].pop("narrow", None)
        self.current = Review(original, item, steps, start + 23, narrow=narrow)
        channel.reply(req, {**receipt, "plan": steps})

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
                deadline = time.monotonic() + 8.5
                if (
                    req.get("impact")
                    and self.impact
                    and item.advanced
                    and not item.unique
                ):
                    task = self.executor.submit(
                        self._impact_plan, req, item, deadline, cancel
                    )
                else:
                    task = self.executor.submit(
                        plan, item, self.table, deadline, cancel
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
            bounds = {r.key: r.value for r in target.item.search_rolls}
            if (
                target.steps[req["round"] - 1].get("role") == "reference"
                and target.item.advanced
                and not target.item.unique
            ):
                bounds["ilvl"] = target.item.ilvl
            payload = self.build_request(question, bounds)
            if target.item.strategy == STRATEGY:
                payload.update(limit=10, sample="spread")
            call = Comparison(self, payload, target)
            return worker.submit(req, payload, channel, now, call)
        except (KeyError, TypeError, ValueError, OverflowError, RecursionError):
            self.current = None
            channel.reply(req, {"error": "REQUEST"})
            self.log("Weights invalid " + req["mode"])
            return True
