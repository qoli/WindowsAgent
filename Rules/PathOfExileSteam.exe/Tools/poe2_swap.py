"""Submit a single preflighted PoE2 stash move stream, or read its history."""

import hashlib
import json
import os
from http.client import HTTPException

import poe2_stream as stream
import windowsagent_client as agent
from poe2_evidence import StateError, number, require, utc
from poe2_paths import state_root
from poe2_ui import bind_capture, check_catalog

ACTION = "poe2/stash-swap"
PHASES = ("CHECK", "PICK_PENDING", "HELD", "PLACE_PENDING", "VERIFIED")
HAND = ("UNKNOWN", "UNKNOWN", "HELD", "UNKNOWN", "EMPTY")


def receipt(page):
    # A particular observation may be spent at most once, even with new commands.
    identity = [page[k] for k in ("generation", "invocationId", "tabIndex")]
    key = hashlib.sha256(json.dumps(identity).encode()).hexdigest()
    root = state_root() / "stash-swaps"
    require(not root.is_symlink(), "SWAP_PRIVATE_DIR")
    return root / (key + ".jsonl")


def append(journal, data):
    if journal is not None:
        journal.write(json.dumps(data, separators=(",", ":")) + "\n")
        journal.flush()
        os.fsync(journal.fileno())


class Progress:
    def __init__(self, plan, grids, journal=None):
        self.plan, self.grids, self.journal = plan, grids, journal
        self.last = plan["page"]["verifiedAt"]
        self.phases = 0
        self.summary = dict(
            planId=plan["planId"],
            completed=0,
            hand="UNKNOWN",
            pending=None,
            terminal=None,
        )

    def accepted(self, ref, cursor, version):
        self.summary.update(
            invocationId=ref, initialCursor=cursor, cursor=cursor, ruleVersion=version
        )
        append(self.journal, self.summary)
        require(
            version["generation"] == self.plan["page"]["generation"],
            "SWAP_GENERATION",
            ref,
        )

    def event(self, event, ref):
        s = self.summary
        require(
            ref == s["invocationId"]
            and s["terminal"] is None
            and number(event["sequence"], s["cursor"] + 1, 2**63 - 1),
            "SWAP_SEQUENCE",
            ref,
        )
        kind = event["type"]
        if kind == "action.poe2.stash-swap":
            i, k = divmod(self.phases, len(PHASES))
            p = event["payload"]
            done = i + (k == len(PHASES) - 1)
            require(
                i < len(self.plan["steps"])
                and number(p["step"], i + 1, i + 1)
                and p["phase"] == PHASES[k]
                and number(p["completed"], done, done)
                and p["cursor"] == HAND[k]
                and number(p["tabIndex"], 1, 24)
                and p["tabIndex"] == self.plan["page"]["tabIndex"]
                and p["move"] == self.plan["steps"][i]
                and all(
                    type(v) is int
                    for key, v in p["move"].items()
                    if key != "fingerprint"
                )
                and p["occupancy"] == self.grids[done]
                and utc(p["capturedAt"]) >= utc(self.last)
                and utc(p["capturedAt"]) > utc(self.plan["page"]["verifiedAt"]),
                "SWAP_PHASE",
                ref,
            )
            self.last = p["capturedAt"]
            self.phases += 1
            s.update(
                completed=done,
                phase=PHASES[k],
                hand=HAND[k],
                pending=None if k in (0, 4) else p,
                observedAt=self.last,
            )
            append(self.journal, dict(sequence=event["sequence"], payload=p))
        elif kind in stream.TERMINAL:
            s["terminal"] = stream.TERMINAL[kind]
            append(
                self.journal, dict(sequence=event["sequence"], terminal=s["terminal"])
            )
        s["cursor"] = event["sequence"]

    def finish(self, report):
        s, page = self.summary, self.plan["page"]
        ref = s["invocationId"]
        require(
            report["invocationId"] == ref
            and report["ruleVersion"] == s["ruleVersion"]
            and report["state"] == s["terminal"],
            "SWAP_TERMINAL",
            ref,
        )
        if report["state"] == "COMPLETED":
            data = report["output"]
            require(
                data["result"] == "VERIFIED"
                and number(data["processId"])
                and data["processId"] == page["processId"]
                and number(data["tabIndex"], 1, 24)
                and data["tabIndex"] == page["tabIndex"]
                and number(data["completed"], 1, 20)
                and data["completed"] == s["completed"] == len(self.plan["steps"])
                and self.phases == len(self.plan["steps"]) * len(PHASES)
                and data["occupancy"] == self.plan["after"]
                and data["verifiedAt"] == self.last,
                "SWAP_RESULT",
                ref,
            )
        return dict(report, progress=s)


def submit(request, preview, progress, path):
    page = preview["page"]
    require(
        request["confirmation"] == "MOVE_WITHIN_STASH"
        and request["modifier"] in ("CTRL", "WIN_AS_CTRL"),
        "SWAP_APPROVAL",
    )
    args = {k: page[k] for k in ("tabIndex", "tabCount", "layout")}
    capture = request["capture"]
    args.update(
        confirmation=request["confirmation"],
        modifier=request["modifier"],
        occupancy=preview["before"],
        steps=preview["steps"],
        reviewedAt=capture["created_at"],
    )
    action, inputs, rule, created = bind_capture(ACTION, args, capture)
    require(
        inputs["expectedProcessId"] == page["processId"]
        and rule["generation"] == page["generation"]
        and created > utc(page["verifiedAt"]),
        "SWAP_CAPTURE_CHANGED",
    )
    require(not path.exists(), "SWAP_EVIDENCE_SPENT")
    check_catalog(action, rule, created)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError as exc:
        raise StateError("SWAP_EVIDENCE_SPENT") from exc
    with os.fdopen(fd, "w") as journal:
        progress.journal = journal
        append(
            journal,
            dict(
                planId=preview["planId"],
                page=page,
                steps=preview["steps"],
                reviewedAt=inputs["reviewedAt"],
            ),
        )
        folder = os.open(path.parent, os.O_RDONLY)
        try:
            os.fsync(folder)
        finally:
            os.close(folder)
        report = stream.invoke(
            action,
            inputs,
            reviewed_rule=rule,
            on_accepted=progress.accepted,
            on_event=progress.event,
        )
        return progress.finish(report)


def recover(preview, progress, path):
    # Only the original acceptance is needed. A torn final progress write is harmless.
    require(path.is_file() and not path.is_symlink(), "SWAP_NO_JOURNAL")
    with path.open("rb") as journal:
        saved = json.loads(journal.readline())
        line = journal.readline()
        require(line.endswith(b"\n"), "SWAP_NO_ACCEPTANCE")
        accepted = json.loads(line)
    require(
        saved["planId"] == preview["planId"] == accepted["planId"]
        and saved["page"] == preview["page"]
        and saved["steps"] == preview["steps"],
        "SWAP_JOURNAL_CHANGED",
    )
    ref, cursor, version = (
        accepted[k] for k in ("invocationId", "initialCursor", "ruleVersion")
    )
    progress.accepted(ref, cursor, version)
    report = stream.read_history(ACTION, ref, cursor, version, progress.event)
    return progress.finish(report)


def execute(mode, request, preview, grids):
    progress = Progress(preview, grids)
    path = receipt(preview["page"])
    try:
        if mode == "recover":
            return recover(preview, progress, path)
        require(mode == "apply", "SWAP_MODE")
        return submit(request, preview, progress, path)
    except (
        StateError,
        agent.ClientError,
        HTTPException,
        OSError,
        ValueError,
        KeyError,
        TypeError,
        KeyboardInterrupt,
    ) as exc:
        problem = exc if isinstance(exc, StateError) else StateError("SWAP_INTERRUPTED")
        if problem is not exc:
            problem.detail["message"] = str(exc)
        problem.detail["progress"] = progress.summary
        raise problem
