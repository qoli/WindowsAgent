"""Correlate F9 submissions and public answers without taking thread ownership."""

from hashlib import sha256
import re

from inbox import ID, UUID, acknowledge, get, locked, put, receipt, require
from osd import MARKER


def queued_record(record):
    d = record.get("direct", {})
    return (
        record["state"] == "dispatching"
        and bool(d.get("queuedId"))
        and not d.get("uncertain")
    )


def outstanding(root, target):
    """Include evicted batches. A Codex submission can outlive the 90 images."""
    for path in (root / "receipts").glob("*.json"):
        r = get(path)
        if r["state"] == "dispatching" and r["threadId"] == target:
            require(ID.fullmatch(path.stem), "invalid_receipt")
            yield path.stem, r


def update(root, bid, client, **fields):
    path = receipt(root, bid)
    with locked(root):
        r = get(path)
        require(
            r["state"] == "dispatching" and r["direct"]["clientId"] == client,
            "stale_submission",
        )
        r["direct"].update(fields)
        put(path, r)
        return r


def matches_input(content, d):
    return (
        len(content) == 1
        and content[0]["type"] == "text"
        and sha256(content[0]["text"].encode()).hexdigest() == d["digest"]
    )


def queue_match(entries, d):
    found = [v for v in entries if v["clientUserMessageId"] == d["clientId"]]
    require(len(found) < 2, "duplicate_codex_submission")
    if not found:
        return None
    item = found[0]
    require(
        isinstance(item["id"], str)
        and 0 < len(item["id"]) <= 128
        and d.get("queuedId", item["id"]) == item["id"]
        and matches_input(item["input"], d),
        "codex_queue_entry_changed",
    )
    return item["id"]


def accepted_turn(server, d):
    """Queue removal alone isn't an acknowledgement. Require the exact input."""
    for turn in server.turns():
        tid = turn["id"]
        require(UUID.fullmatch(tid), "invalid_turn")
        items = server.items(tid, tail=d["mode"] == "steer")
        for item in items:
            if item["type"] == "userMessage" and item.get("clientId") == d["clientId"]:
                require(matches_input(item["content"], d), "codex_input_changed")
                return tid
    return None


def plan(server):
    status = server.status()
    if server.mode == "queue":
        require(len(server.queued()) < 100, "queue_too_large")
        return "thread/queue/add", {}
    if status == "idle":
        return "turn/start", {}
    turns = server.turns(1)
    require(
        status == "active"
        and turns
        and turns[0]["status"] == "inProgress"
        and UUID.fullmatch(turns[0]["id"]),
        "active_turn_unconfirmed",
    )
    return "turn/steer", {"expectedTurnId": turns[0]["id"]}


def submit(server, root, request, method, params):
    """Submit exactly once, with a durable dispatching receipt already on disk."""
    bid = request["id"]
    content = [dict(type="text", text=request["prompt"], text_elements=[])]
    path = receipt(root, bid)
    with locked(root):
        r = get(path)
        d = r["direct"]
        require(
            request["threadId"] == server.thread == r["threadId"]
            and server.mode == d["mode"]
            and getattr(server, "remote_host", None) == d.get("remoteHost")
            and r["state"] == "dispatching"
            and not d.get("attempted")
            and matches_input(content, d),
            "wrong_submission",
        )
        d["attempted"] = True
        put(path, r)
    result = server.call(
        method, input=content, clientUserMessageId=d["clientId"], **params
    )
    if method == "thread/queue/add":
        qid = queue_match([result["queuedSubmission"]], d)
        require(qid, "unconfirmed_queue_entry")
        update(root, bid, d["clientId"], queuedId=qid)
        return None
    if method == "turn/steer":
        tid = result["turnId"]
        require(tid == params["expectedTurnId"], "steer_turn_changed")
    else:
        tid = result["turn"]["id"]
    acknowledge(root, bid, server.thread, tid, client=d["clientId"])
    return tid


def cancel_pending(server, root, bid, d, reason):
    # Verify all three of the queue ID, client ID and content immediately before
    # deleting. A user edit or a missing item is never authorization to delete.
    qid = queue_match(server.queued(), d)
    if not qid:
        return False
    result = server.call("thread/queue/delete", queuedSubmissionId=qid)
    if result.get("deleted") is not True:
        return False
    path = receipt(root, bid)
    with locked(root):
        r = get(path)
        require(
            r["threadId"] == server.thread
            and r["state"] == "dispatching"
            and r["direct"]["clientId"] == d["clientId"],
            "stale_submission",
        )
        r["direct"]["cancelledBy"] = reason
        put(path, {**r, "state": "cancelled", "reserved": False})
    return True


def boundary(i):
    return i["type"] == "userMessage" or (
        i["type"] == "functionCallOutput"
        and i.get("namespace") == "codex_app"
        and i.get("name") == "send_message_to_thread"
    )


class Answer:
    """Only publish text following this batch's final image in the matched turn."""

    def __init__(self, bid, turn, last_image, *, mixed=False, direct=None):
        self.bid = bid
        self.turn = turn
        self.last_image = last_image
        self.mixed = mixed
        self.direct = direct
        self.view = None
        self.last_item = None
        self.previous = None

    def poll(self, server):
        turn = next((t for t in server.turns() if t["id"] == self.turn), None)
        if not turn:
            return None
        status = turn["status"]
        # Readers outside the owner process see interrupted + no end time
        # while an active Desktop turn is still writing public items.
        if status in ("failed", "cancelled") or (
            status == "interrupted" and turn.get("completedAt") is not None
        ):
            return {"skip": "interrupted"}
        return self.extract(server.items(self.turn, tail=True), status == "completed")

    def extract(self, items, done):
        index = next(
            (
                n
                for n, i in enumerate(items)
                if i["type"] == "imageView" and i.get("path") == self.last_image
            ),
            None,
        )
        first = self.view is None
        if index is None:
            # A long Visual Log turn can move the original view out of the
            # read window. Continue only with a provably overlapping page.
            overlap = next(
                (
                    n
                    for n, i in enumerate(items)
                    if self.last_item and i.get("id") == self.last_item
                ),
                None,
            )
            if first or overlap is None:
                return {"skip": "no_answer"} if done else None
            index = overlap
            view = self.view
        else:
            prior = [i for i in items[:index] if boundary(i)]
            if self.direct and prior:
                user = prior[-1]
                if user.get("clientId") != self.direct["clientId"] or not matches_input(
                    user.get("content", []), self.direct
                ):
                    return {"skip": "redirected"}
            self.mixed |= len(prior) > 1
            view = self.last_image
        message = None
        for item in items[index + 1 :]:
            if boundary(item):
                return {"skip": "redirected"}
            if item["type"] == "imageView":
                view = item.get("path") or ""
            if item["type"] != "agentMessage":
                continue
            text = (item.get("text") or "").strip()
            if not text:
                continue
            if item.get("phase") == "commentary":
                if re.match(r"^F9完畢\s*[|｜]", text) and MARKER.search(text):
                    return {"stage": "final", "text": text, "view": view}
                if re.match(r"^F9\s*[|｜]", text):
                    if "<" in text and not text.endswith("-->"):
                        text = text.split("<", 1)[0].strip()
                    if text:
                        message = {
                            "stage": "partial",
                            "text": text[:6000],
                            "view": view,
                        }
            elif item.get("phase") == "final_answer" and done:
                xml = MARKER.search(text)
                if self.mixed and not xml:
                    continue
                return {
                    "stage": "final",
                    "text": xml[0] if xml else text[:6000],
                    "view": view,
                }
        self.view = view
        self.last_item = items[-1].get("id")
        if done:
            return {"skip": "no_answer"}
        if message and message != self.previous:
            self.previous = message
            return message
        return {"stage": "viewing"} if first else None
