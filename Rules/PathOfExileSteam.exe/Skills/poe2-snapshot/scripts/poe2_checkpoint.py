"""Private, immutable-by-run snapshots. Only a complete page seal is durable."""

import hashlib
import io
import json
import os
import re
import sys
import tempfile
import time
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


def rail_gaps(old, new, previous=None):
    if len(old["rail"]) != len(new["rail"]):
        return [dict(reason="COUNT")]
    gaps = []
    for i, (a, b) in enumerate(zip(old["rail"], new["rail"]), 1):
        tint = max(abs(x - y) for x, y in zip(a["background"], b["background"]))
        left, right = (bytes.fromhex(row["contrast"]) for row in (a, b))
        ink = min(sum(x >= 64 for x in row) for row in (left, right))
        changed = [
            j
            for j, (x, y) in enumerate(zip(left, right))
            if max(x, y) >= 64 and min(x, y) < 28
        ]
        # Never let a dense label hide a change larger than eight pixels.
        limit = max(2, min(8, ink // 20))

        def edge(j):
            weak = left if left[j] < 28 else right
            return any(
                0 <= k < len(weak) and abs(k % 141 - j % 141) <= 1 and weak[k] >= 64
                for k in (j - 141, j + 141, j - 1, j + 1)
            )

        outside = [j for j in changed if not edge(j)]
        peak = max((abs(left[j] - right[j]) for j in outside), default=0)
        sparse = len(changed) <= limit and ink >= 256 and tint <= 12
        noise = False
        persistent = None
        if sparse and outside and len(changed) > 2:
            # A translucent row can cross the two contrast thresholds far
            # from any letter. Require a close whole-row match as well.
            close = sum(abs(x - y) for x, y in zip(left, right)) <= 8 * len(left)
            noise = close and peak <= 60
            if not noise and close and previous is not None:
                prior = previous["rail"][i - 1]
                before = bytes.fromhex(prior["contrast"])
                prior_changes = {
                    j
                    for j, (x, y) in enumerate(zip(left, before))
                    if max(x, y) >= 64 and min(x, y) < 28
                }
                persistent = len(prior_changes.intersection(changed))
                # Strong isolated marks must move between two independently
                # close frames. A stable new stroke remains a mismatch.
                noise = (
                    len(prior_changes) <= limit
                    and persistent <= 2
                    and max(
                        abs(x - y) for x, y in zip(a["background"], prior["background"])
                    )
                    <= 12
                    and sum(abs(x - y) for x, y in zip(left, before)) <= 8 * len(left)
                )
        if (
            tint > 72
            or ink < 12
            or len(changed) > limit
            or (len(changed) > 2 and outside and not noise)
        ):
            gaps.append(
                dict(
                    index=i,
                    tint=tint,
                    ink=ink,
                    changed=len(changed),
                    limit=limit,
                    outside=len(outside),
                    peak=peak,
                    persistent=persistent,
                )
            )
    return gaps


def matches(old, new):
    return not rail_gaps(old, new)


# Reviewed one-way transitions: gem dividers and verified return to top.
# A matching snapshot package alone cannot establish child compatibility.
GEM_GRID_V13 = "fc74be9017913744bb7c8dcb38a7970ef7c99932ee4af9b7009f28986d4efb53"
GEM_GRID_V14 = "4039212a152779224d31b99f7aefca2fbf65935f0ab20f9f2333750ede2e65e9"
SNAPSHOT_V33 = "985ace8bd3a7754c5584a5c71b17b050cbcb9e59dfabbc08c04ed0cd8d1b5cee"


GEM_SEEK = "e81677b73f6a0a3f9abe8cce62810edc5bcf3f96206c3e3e295d58f81f4919f1"
SNAPSHOT_V34 = "144f4cde47528fbf2b356ead3eaad4d14c52f9e5177577743669df55231e4e45"
GEM_MEASURED = "38818c936d62be54532a03be896ed4fd6b18a96134935df12fdc6c95636cb11d"
SNAPSHOT_V35 = "0d326918594fedfebc3f9c492bcce2bff365039c13e7b39ab43fd06f66dc400f"
GEM_RETURN = "676c0ae4a7f8ba9d72047fdb514d0bc759e1afd77cc607d7a48ca7e960c43998"
SNAPSHOT_V36 = "dfa2df85adfe43a7572c1c1ae60bde08c1411b52c4d430c2be04d3adc3f21795"
# Same snapshot v36 package, reviewed gem rail observation and diagnostics.
GEM_RAIL = "b2603c4834436249a40f05e663694ab1f22d281248613905fa708cbb8903044b"
# stash-grid v16 divider samples and inventory-grid v9 keyboard texture.
# The latter is outside snapshot. Snapshot v36 serialization is unchanged.
GEM_DIVIDERS = "70611b65475ca6b53c8226f7cf9929b2e54a0d5b5d6c18217f379c2f5f3cdf04"
# Grid v17 corroborates the thumb shoulder. Vendor label changes are outside snapshot.
GEM_BEVEL = "95598c06b57a1d8bed3254c23502d72e26d3c3d85d8df865d5e16ebcd8a6cdda"
GEM_SHOULDER = "d53468f2d731c43dca7c8a3bffb75421fac94afc5eb3fb9443fc402d32d1157f"
PACKAGES = {
    GEM_BEVEL: SNAPSHOT_V36,
    GEM_SHOULDER: SNAPSHOT_V36,
    GEM_DIVIDERS: SNAPSHOT_V36,
    GEM_RAIL: SNAPSHOT_V36,
    GEM_RETURN: SNAPSHOT_V36,
    GEM_MEASURED: SNAPSHOT_V35,
    GEM_GRID_V13: SNAPSHOT_V33,
    GEM_GRID_V14: SNAPSHOT_V33,
    GEM_SEEK: SNAPSHOT_V34,
}
INHERIT = {
    GEM_BEVEL: (GEM_SHOULDER,),
    GEM_SHOULDER: (GEM_RAIL, GEM_DIVIDERS),
    GEM_DIVIDERS: (GEM_RAIL,),
    GEM_RAIL: (GEM_GRID_V13, GEM_GRID_V14, GEM_SEEK, GEM_MEASURED, GEM_RETURN),
    GEM_RETURN: (GEM_GRID_V13, GEM_GRID_V14, GEM_SEEK, GEM_MEASURED),
    GEM_MEASURED: (GEM_GRID_V13, GEM_GRID_V14, GEM_SEEK),
    GEM_GRID_V14: (GEM_GRID_V13,),
    GEM_SEEK: (GEM_GRID_V13, GEM_GRID_V14),
}


def verify_parent(base, target):
    source = base["generation"]
    require(
        source == target or source in INHERIT.get(target, ()),
        "CHECKPOINT_VERSION_OR_SCOPE",
    )
    if source != target:
        require(
            base["ruleVersion"]
            == dict(generation=source, packageSha256=PACKAGES[source]),
            "CHECKPOINT_PACKAGE",
        )
    require(base["pages"].keys() == base["provenance"].keys(), "CHECKPOINT_SEAL")
    for key, page in base["pages"].items():
        proof = base["provenance"][key]
        require(
            (
                proof["generation"] == source
                or proof["generation"] in INHERIT.get(source, ())
            )
            and number(page["index"], 1, base["count"])
            and key == str(page["index"])
            and page["result"] == base["states"][key]
            and page["result"] in ("COMPLETE", "PARTIAL", "IMAGE", "UNSUPPORTED")
            and proof["verifiedAt"] == page["verifiedAt"]
            and utc(page["capturedAt"]) <= utc(page["verifiedAt"])
            and proof["eventId"]
            and proof["invocationId"]
            and proof["checkpoint"]
            and number(proof["sequence"], 1, 2**63 - 1)
            and proof["sha256"] == digest(page),
            "CHECKPOINT_SEAL",
        )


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
        return {
            k: v
            for k, v in self.record.items()
            if k not in ("pages", "identity", "conflicts")
        }

    def prepare(self, pid, version, tiers, budget):
        r = self.record
        r.update(pid=pid, generation=generation(version), tiers=tiers, budget=budget)
        spec = {} if self.request is None else dict(pages=self.request)
        if self.base:
            require(
                all(self.base[k] == r[k] for k in ("pid", "tiers", "budget")),
                "CHECKPOINT_VERSION_OR_SCOPE",
            )
            verify_parent(self.base, r["generation"])
            if self.base["generation"] != r["generation"]:
                r["compatibleParentGeneration"] = self.base["generation"]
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
        if "compatibleParentGeneration" in self.record:
            require(
                version.get("packageSha256") == PACKAGES[self.record["generation"]],
                "CHECKPOINT_PACKAGE",
                ref,
            )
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
        # v33 holds the rail for 3 s. The end event independently bounds
        # the chosen frame. Never retry input or a capture/source failure.
        started = time.monotonic()
        opened = utc(p["at"])
        previous = prior_frame = None
        r.update(indexOpenedAt=p["at"], selected=p["selected"], indexAttempts=[])
        if self.base:
            time.sleep(0.3)
        for _ in range(3):
            with tempfile.TemporaryDirectory(prefix="poe2-index-") as folder:
                meta = self.capture(folder)
                raw = capture_bytes(meta, "CHECKPOINT")
            stamp = utc(meta["created_at"])
            require(
                meta["foreground"]["process_id"] == r["pid"]
                and generation(meta["rule"]) == r["generation"]
                and opened <= stamp
                and (previous is None or stamp > previous),
                "CHECKPOINT_SOURCE",
            )
            previous = stamp
            with Image.open(io.BytesIO(raw), formats=["PNG"]) as image:
                candidate = dict(
                    rail=rail(image.convert("RGB"), n),
                    selected=p["selected"],
                    character=self.key,
                    capturedAt=meta["created_at"],
                )
            gaps = (
                rail_gaps(self.base["identity"], candidate, prior_frame)
                if self.base
                else []
            )
            prior_frame = candidate
            elapsed = max(time.monotonic() - started, (stamp - opened).total_seconds())
            r["indexAttempts"].append(
                dict(
                    capturedAt=meta["created_at"],
                    captureId=meta["id"],
                    elapsedMs=round(elapsed * 1000),
                    railDigest=digest(candidate["rail"]),
                    gaps=gaps,
                )
            )
            if not gaps:
                self.identity = candidate
                break
            if elapsed >= 2.0 or len(r["indexAttempts"]) == 3:
                break
            time.sleep(0.22)
        require(self.identity is not None, "CHECKPOINT_TABS")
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
            if p["field"] == "restored":
                self.restored(p, event)
            else:
                self.receive(p, event)
        elif (
            kind == "action.poe2.snapshot"
            and p["phase"] == "GEM_VIEW"
            and p["reason"].startswith("RETURN_")
        ):
            k = str(p["index"])
            proof = r["provenance"].get(k)
            if (
                proof
                and proof.get("returnStatus") == "UNVERIFIED"
                and proof["checkpoint"] == r["id"]
            ):
                proof["returnReason"] = p["reason"]
                if p["reason"] in ("RETURN_CONTENT", "RETURN_COUNT"):
                    r.setdefault("conflicts", {})[k] = dict(
                        page=r["pages"].pop(k), proof=r["provenance"].pop(k)
                    )
                    r["states"][k] = "FAILED"
                save(r)

    def restored(self, p, event):
        r = self.record
        k = str(p["index"])
        proof = r["provenance"].get(k)
        require(
            proof
            and proof.get("returnStatus") == "UNVERIFIED"
            and proof["checkpoint"] == r["id"]
            and p["part"] == 0
            and self.chunk is None
            and event["sequence"] > proof["sequence"],
            "CHECKPOINT_RETURN_ORDER",
        )
        data = p["data"]
        overflow = data["gemOverflow"]
        require(
            overflow["bottomVerifiedAt"] == proof["verifiedAt"]
            and utc(proof["verifiedAt"])
            < utc(overflow["restoredAt"])
            <= utc(overflow["recountedAt"])
            <= utc(data["verifiedAt"]),
            "CHECKPOINT_RETURN_WINDOW",
        )
        page = r["pages"][k]
        page.update(verifiedAt=data["verifiedAt"], gemOverflow=overflow)
        proof.update(
            returnStatus="VERIFIED",
            returnEventId=event["eventId"],
            returnSequence=event["sequence"],
            verifiedAt=data["verifiedAt"],
            dataSha256=proof["sha256"],
            sha256=digest(page),
        )
        save(r)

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
        pending = self.chunk.pop("returnPending", False)
        if pending:
            require(
                self.chunk["layout"] == "GEMS_VISIBLE"
                and self.chunk["result"] in ("COMPLETE", "PARTIAL")
                and number(self.chunk["reportedCount"], 1, 500)
                and (
                    self.chunk["result"] == "PARTIAL"
                    or (
                        len(self.chunk["items"]) == self.chunk["reportedCount"]
                        and not self.chunk.get("unresolved")
                    )
                ),
                "CHECKPOINT_GEM_DATA",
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
        if pending:
            r["provenance"][k]["returnStatus"] = "UNVERIFIED"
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
                and r["provenance"][str(i)].get("returnStatus") != "UNVERIFIED"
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
