"""Private, immutable-by-run snapshots. Only a complete page seal is durable."""

import hashlib
import io
import json
import os
import re
import sys
import tempfile
import uuid
from pathlib import Path

from PIL import Image

import poe2_stream as stream
from poe2_currency import capture_bytes
from poe2_evidence import number, require, utc
from poe2_paths import state_root
from poe2_rule import generation


def encoded(value):
    return json.dumps(
        value,
        ensure_ascii=False,
        allow_nan=False,
        sort_keys=True,
        separators=(",", ":"),
    ).encode()


def digest(value):
    return hashlib.sha256(encoded(value)).hexdigest()


def location(key):
    require(re.fullmatch("[a-f0-9]{32}", key), "CHECKPOINT_ID")
    root = state_root() / "snapshot_checkpoints"
    require(not root.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    path = root / (key + ".json")
    require(not path.is_symlink(), "PRIVATE_PROFILE_REQUIRED")
    return path


def load(key):
    record = json.loads(location(key).read_bytes())
    require(
        record.pop("sha256") == digest(record)
        and record["id"] == key
        and record["format"] == 1,
        "CHECKPOINT_INTEGRITY",
    )
    return record


def save(record):
    path = location(record["id"])
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as tmp:
        stage = Path(tmp.name)
        try:
            tmp.write(encoded(dict(record, sha256=digest(record))))
            tmp.flush()
            os.fsync(tmp.fileno())
            tmp.close()
            stage.replace(path)
            fd = os.open(path.parent, os.O_RDONLY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        finally:
            stage.unlink(missing_ok=True)


def parse_pages(value):
    require(re.fullmatch(r"[1-9][0-9]?(,[1-9][0-9]?){0,23}", value), "CHECKPOINT_RANGE")
    pages = list(map(int, value.split(",")))
    require(len(set(pages)) == len(pages) and max(pages) <= 24, "CHECKPOINT_RANGE")
    return sorted(pages)


def character_key(panel):
    # Name and league only. Portrait, level and mutable stats are excluded.
    name = bytes(
        r > 175 and g > 145 and r - b > 25
        for r, g, b in panel.crop((300, 143, 588, 161)).getdata()
    )
    if sum(name) < 20:
        return None
    league = bytes(g > 120 for _, g, _ in panel.crop((92, 243, 342, 259)).getdata())
    return hashlib.sha256(name + league).hexdigest()


def rail(image, count):
    """Store quantized contrast against each row's own background."""
    require(image.size == (2560, 1440), "CHECKPOINT_DIMENSIONS")
    rows = []
    for i in range(count):
        y = 139 + i * 63 // 2
        crop = image.crop((923, y - 10, 1064, y + 12))
        # The same label may be tinted over a different underlying frame.
        pixels = list(crop.getdata())
        bg = [sorted(channel)[len(pixels) // 2] for channel in zip(*pixels)]
        contrast = bytes(
            min(255, max(abs(v - b) for v, b in zip(rgb, bg))) for rgb in pixels
        )
        rows.append(dict(background=bg, contrast=contrast.hex()))
    return rows


def matches(old, new):
    if len(old["rail"]) != len(new["rail"]):
        return False
    for a, b in zip(old["rail"], new["rail"]):
        if max(abs(x - y) for x, y in zip(a["background"], b["background"])) > 72:
            return False
        left, right = (bytes.fromhex(row["contrast"]) for row in (a, b))
        # Require strong strokes on both sides. Allow antialiased edges to
        # change strength, but reject missing strokes even on long labels.
        if min(sum(x >= 64 for x in row) for row in (left, right)) < 12:
            return False
        if sum(max(x, y) >= 64 and min(x, y) < 28 for x, y in zip(left, right)) > 2:
            return False
    return True


class Checkpoint:
    def __init__(self, capture, pages=None, parent=None, refresh=False):
        self.capture = capture
        self.base = load(parent) if parent else None
        self.request = pages
        self.record = dict(
            format=1,
            id=uuid.uuid4().hex,
            parent=parent,
            state="PENDING",
            pages={},
            provenance={},
            states={},
            active=None,
        )
        self.chunk = self.identity = None
        self.started = False
        if self.base:
            base = self.base
            require("identity" in base, "CHECKPOINT_NOT_READY")
            if base["state"] == "RUNNING":
                # A killed watcher cannot mark FAILED. Never race a live invocation.
                previous = stream.result("poe2/snapshot", base["invocationId"])
                require(
                    previous["state"] in stream.TERMINAL.values(), "CHECKPOINT_RUNNING"
                )
            scope = set(range(1, base["count"] + 1))
            if not refresh:
                scope -= set(map(int, base["pages"]))
                require(
                    scope or base["state"] in ("FAILED", "RUNNING"),
                    "CHECKPOINT_FINISHED",
                )
            require(pages is None or set(pages) <= scope, "CHECKPOINT_SCOPE")
            self.request = sorted(scope) if pages is None else pages

    def summary(self):
        return {k: v for k, v in self.record.items() if k not in ("pages", "identity")}

    def prepare(self, pid, version, tiers, budget):
        r = self.record
        r.update(pid=pid, generation=generation(version), tiers=tiers, budget=budget)
        spec = {} if self.request is None else dict(pages=self.request)
        if self.base:
            require(
                all(
                    self.base[k] == r[k]
                    for k in ("pid", "generation", "tiers", "budget")
                ),
                "CHECKPOINT_VERSION_OR_SCOPE",
            )
            spec["tabCount"] = self.base["count"]
            for k, page in self.base["pages"].items():
                if int(k) not in self.request and page["layout"] == "CURRENCY":
                    spec["currencyTab"] = int(k)
        r.update(request=spec, state="RUNNING")
        save(r)
        self.started = True
        print("checkpoint=" + r["id"], file=sys.stderr, flush=True)
        return spec

    def accept(self, ref, cursor, version):
        require(generation(version) == self.record["generation"], "CHECKPOINT_VERSION")
        self.record.update(invocationId=ref, cursor=cursor, ruleVersion=version)
        save(self.record)

    def character(self, panel, evidence):
        key = character_key(panel)
        require(
            evidence["generation"] == self.record["generation"]
            and evidence["invocationId"] == self.record["invocationId"]
            and (not self.base or (key and key == self.base["identity"]["character"])),
            "CHECKPOINT_CHARACTER",
        )
        self.character_at = evidence["capturedAt"]
        self.key = key

    def index(self, p):
        r = self.record
        n = p["count"]
        require(
            self.identity is None
            and number(n, 1, 24)
            and number(p["selected"], 1, n)
            and (not self.base or self.base["count"] == n)
            and utc(self.character_at) <= utc(p["characterAt"]) < utc(p["at"]),
            "CHECKPOINT_INDEX",
        )
        with tempfile.TemporaryDirectory(prefix="poe2-index-") as folder:
            meta = self.capture(folder)
            raw = capture_bytes(meta, "CHECKPOINT")
        require(
            meta["foreground"]["process_id"] == r["pid"]
            and generation(meta["rule"]) == r["generation"]
            and utc(p["at"]) <= utc(meta["created_at"]),
            "CHECKPOINT_SOURCE",
        )
        with Image.open(io.BytesIO(raw), formats=["PNG"]) as image:
            self.identity = dict(
                rail=rail(image.convert("RGB"), n),
                selected=p["selected"],
                character=self.key,
                capturedAt=meta["created_at"],
            )
        require(
            not self.base or matches(self.base["identity"], self.identity),
            "CHECKPOINT_TABS",
        )
        self.expected = set(range(1, n + 1))
        if self.request is not None:
            require(set(self.request) <= self.expected, "CHECKPOINT_RANGE")
            self.expected = set(self.request)
        r.update(count=n, characterAt=p["characterAt"])

    def ready(self, at):
        r = self.record
        require(
            self.identity
            and "identity" not in r
            and utc(self.identity["capturedAt"]) <= utc(at),
            "CHECKPOINT_INDEX_WINDOW",
        )
        r.update(identity=self.identity, indexAt=at)
        for i in range(1, r["count"] + 1):
            k = str(i)
            r["states"][k] = "PENDING"
            if self.base and i not in self.expected and k in self.base["pages"]:
                for field in ("pages", "states", "provenance"):
                    r[field][k] = self.base[field][k]
        save(r)

    def event(self, event, ref):
        r = self.record
        require(ref == r["invocationId"], "CHECKPOINT_INVOCATION")
        kind, p = event["type"], event.get("payload")
        if kind == "action.poe2.snapshot-index":
            self.index(p)
        elif kind == "action.poe2.snapshot-index-end":
            self.ready(p["at"])
        elif (
            kind == "action.poe2.snapshot"
            and p["phase"] in ("SCAN", "NAVIGATE")
            and "identity" in r
        ):
            i = p["index"] if p["phase"] == "SCAN" else p["count"]
            if i in self.expected and str(i) not in r["pages"] and i != r["active"]:
                r["active"] = i
                save(r)
        elif kind == "action.poe2.snapshot-page":
            self.receive(p, event)

    def receive(self, p, event):
        r = self.record
        i, part, field, data = p["index"], p["part"], p["field"], p["data"]
        k = str(i)
        require(
            "identity" in r
            and i in self.expected
            and i == r["active"]
            and k not in r["pages"]
            and number(part, 0, 600),
            "CHECKPOINT_PAGE",
        )
        if field == "header":
            require(
                self.chunk is None
                and part == 0
                and data["index"] == i
                and data["result"] in ("IMAGE", "COMPLETE", "PARTIAL", "UNSUPPORTED")
                and (data["layout"] == "CURRENCY") == (data["result"] == "IMAGE")
                and utc(r["indexAt"])
                <= utc(data["capturedAt"])
                <= utc(data["verifiedAt"]),
                "CHECKPOINT_HEADER",
            )
            self.chunk = data
            self.arrays = {
                f: data[f] for f in ("items", "unresolved") if data.get(f) is not None
            }
            if data.get("landingPlan") is not None:
                self.arrays["points"] = data["landingPlan"]["points"]
            require(
                all(v == [] for v in self.arrays.values())
                and (data["items"] == [] or data["result"] in ("IMAGE", "UNSUPPORTED")),
                "CHECKPOINT_ARRAYS",
            )
            self.part = 1
            return
        require(
            self.chunk and self.chunk["index"] == i and part == self.part,
            "CHECKPOINT_ORDER",
        )
        self.part += 1
        if field != "commit":
            require(
                field in self.arrays
                and isinstance(data, list)
                and 1 <= len(data) <= 8
                and all(isinstance(x, dict) for x in data),
                "CHECKPOINT_CHUNK",
            )
            self.arrays[field].extend(data)
            return
        require(
            data == {f: len(v) for f, v in self.arrays.items()}, "CHECKPOINT_COUNTS"
        )
        r["pages"][k] = self.chunk
        r["states"][k] = self.chunk["result"]
        r["provenance"][k] = dict(
            checkpoint=r["id"],
            invocationId=r["invocationId"],
            generation=r["generation"],
            verifiedAt=self.chunk["verifiedAt"],
            sha256=digest(self.chunk),
            sequence=event["sequence"],
            eventId=event["eventId"],
        )
        r["active"] = self.chunk = None
        save(r)

    def merge(self, report):
        r = self.record
        out = report["output"]
        stash = dict(out["checkpoint"])
        delivered = stash.pop("delivered")
        require(
            "identity" in r
            and self.chunk is None
            and report["invocationId"] == r["invocationId"]
            and report["ruleVersion"] == r["ruleVersion"]
            and stash["processId"] == r["pid"]
            and out["characterImage"]["verifiedAt"] == r["characterAt"]
            and stash["tabCount"] == r["count"]
            and stash["result"] == "DELIVERED"
            and sorted(delivered) == sorted(self.expected)
            and all(
                str(i) in r["pages"]
                and utc(r["pages"][str(i)]["verifiedAt"]) <= utc(stash["verifiedAt"])
                for i in delivered
            ),
            "CHECKPOINT_INCOMPLETE",
        )
        if len(r["pages"]) != r["count"]:
            return None
        tabs = [r["pages"][str(i)] for i in range(1, r["count"] + 1)]
        complete = stash["currencyImage"] is not None and all(
            t["result"] in ("IMAGE", "COMPLETE") for t in tabs
        )
        stash.update(
            tabs=tabs,
            pageProvenance=r["provenance"],
            result="COMPLETE" if complete else "PARTIAL",
        )
        return dict(
            report, output=dict(characterImage=out["characterImage"], stash=stash)
        )

    def finish(self, result=None):
        if not self.started:
            return
        r = self.record
        if result is None:
            r["state"] = "FAILED"
            if r["active"]:
                r["states"][str(r["active"])] = "FAILED"
        else:
            r["state"] = result.get("stash", {}).get("result", "PENDING")
        save(r)
