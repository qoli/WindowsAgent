"""Coordinate Windows cancellation with the only authorized Desktop sender."""

import time

from inbox import (
    ID,
    UUID,
    decode,
    for_batch,
    get,
    locked,
    put,
    receipt,
    require,
    validate,
)
from osd import discard_observation


def queue_snapshot(channel, status):
    q = decode(channel.get("queue.json", 16384))
    require(
        set(q) == {"version", "revision", "index", "states"}
        and q["version"] == 1
        and ID.fullmatch(q["revision"])
        and ID.fullmatch(q["index"])
        and type(q["states"]) is dict
        and len(q["states"]) <= 90
        and all(
            ID.fullmatch(bid)
            and state in ("waiting", "cancelled", "dispatching", "answering", "done")
            for bid, state in q["states"].items()
        ),
        "invalid_windows_queue",
    )
    if (
        q["index"] != status["last"]["revision"]
        or q["revision"] != status["queue"]["revision"]
    ):
        return None
    return q


def answer_deadline(record):
    return (
        max(
            int(record.get("sentAt", 0) * 1000),
            record.get("watch", {}).get("untilMs", 0),
        )
        + 150_000
    )


def reconnect_answer(root, p):
    """Resume read-only display tracking for the newest acknowledged turn.

    Caller holds the inbox lock. Never claim or send an already accepted
    request. An ambiguous terminal publication is left to read-back.
    """
    path = root / "inbox.json"
    if not path.exists():
        return None
    for b in reversed(validate(get(path))["batches"]):
        if not for_batch(b, p) or b["state"] != "ready":
            continue
        file = receipt(root, b["id"])
        if not file.exists():
            continue
        r = get(file)
        require(r["threadId"] == p["threadId"], "receipt_target_mismatch")
        if r["state"] == "cancelled":
            continue
        if r["state"] != "sent" or "osd" in r:
            return None
        require(UUID.fullmatch(r["turnId"]), "invalid_turn")
        until = answer_deadline(r)
        if until <= time.time_ns() // 1_000_000:
            return None
        return {
            "id": b["id"],
            "turnId": r["turnId"],
            "lastImage": str(root / "frames" / (b["frames"][-1]["id"] + ".jpg")),
            "until": until,
        }
    return None


def reconcile(root, p, channel, q):
    """The Mac owns turn receipts. Windows alone cancels unclaimed markers."""
    with locked(root):
        index = validate(get(root / "inbox.json"))
        if index["revision"] != q["index"]:
            return
        for b in index["batches"]:
            if b["state"] not in ("ready", "open") or not for_batch(b, p):
                continue
            bid = b["id"]
            state = q["states"].get(bid)
            require(state, "missing_queue_state")
            path = receipt(root, bid)
            r = get(path) if path.exists() else None
            if r:
                require(r["threadId"] == p["threadId"], "receipt_target_mismatch")
            if state == "cancelled":
                if r and r["state"] == "dispatching" and "direct" in r:
                    if not r["direct"].get("cancelRequested"):
                        r["direct"]["cancelRequested"] = True
                        put(path, r)
                if (
                    r
                    and r["state"] == "sent"
                    and r.get("direct", {}).get("queuedId")
                    and not r["direct"].get("cancelTooLate")
                ):
                    # The Desktop consumer and the Windows tray are independent.
                    # An already started turn cannot be withdrawn by a file rename.
                    r["direct"]["cancelTooLate"] = True
                    if "osd" not in r:
                        discard_observation(root, r)
                        r["osd"] = {"phase": "superseded"}
                    put(path, r)
                if not r:
                    put(
                        path,
                        {
                            "threadId": p["threadId"],
                            "state": "cancelled",
                            "at": time.time(),
                        },
                    )
                continue
            if state == "done":
                require(r and r["state"] == "sent", "missing_delivery_receipt")
                continue
            if state == "waiting" and r and r.get("reserved"):
                # The rename already won. Its projection may lag one timer tick.
                continue
            target = "waiting"
            if r:
                if r["state"] == "sent":
                    # A dead Desktop turn cannot own the queue indefinitely.
                    # Let a live publisher finish before retiring its receipt.
                    if (
                        "osd" not in r or r["osd"]["phase"] == "publishing"
                    ) and time.time_ns() // 1_000_000 > answer_deadline(r) + 60_000:
                        discard_observation(root, r)
                        r["osd"] = {"phase": "unconfirmed", "reason": "answer_expired"}
                        put(path, r)
                    target = (
                        "done"
                        if "osd" in r and r["osd"]["phase"] != "publishing"
                        else "answering"
                    )
                elif r["state"] == "dispatching":
                    target = "dispatching"
                elif r["state"] == "cancelled":
                    target = "cancelled"
                else:
                    raise ValueError("invalid_delivery_state")
            # An orphan reserve without a local receipt can only occur
            # before claim() handed a prompt to Desktop. Never retry a send.
            require(
                not (
                    state == "answering" and target != "done" and target != "answering"
                ),
                "missing_delivery_receipt",
            )
            if target != state:
                channel.transition(bid, state, target)
                q["states"][bid] = target
