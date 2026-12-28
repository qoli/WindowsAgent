"""Display-only XML scenes and ordered updates for an acknowledged F9 turn."""

import hashlib
import json
import re
import time
import sys
from pathlib import Path
import xml.etree.ElementTree as ET

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from windows_osd.scene import parse_xml, serialize, safe_text
from inbox import (
    DEFAULT_OSD,
    UUID,
    decode,
    get,
    for_batch,
    locked,
    matches,
    put,
    receipt,
    require,
    latest_batch,
    verify,
    ID,
)
from transport import SFTP, TransportError

MARKER = re.compile(r"<!--\s*F9OSD\s+(<overlay\b.*?</overlay>)\s*-->\s*\Z", re.S)
MESSAGES = {
    "accepted": "畫面已送到對話，正在等候讀圖。",
    "viewing": "Codex 已開啟畫面，正在判斷重點。",
    "interrupted": "本次回答未完成，請查看原對話。",
}


def presentation(text, viewed, settings=DEFAULT_OSD):
    require(
        type(text) is str and 0 < len(text) <= 6000 and type(viewed) is bool,
        "invalid_reply",
    )
    marker = MARKER.search(text)
    if marker and viewed and text.count("F9OSD") == 1:
        try:
            scene = parse_xml(marker.group(1))
            require(scene["summary"], "missing_answer_text")
            scene["tags"] = scene["tags"][: settings["maxTags"]]
            return scene, "xml"
        except (ValueError, ET.ParseError):
            pass
    # A plain answer is useful without geometry. Never display the control
    # block or a truncated XML fragment, including while a reply is streaming.
    visible = re.split(r"<|F9OSD", text, 1)[0].strip()
    visible = re.sub(r"^F9\s*[|｜]\s*", "", visible)
    visible = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", visible)
    visible = visible.replace("**", "").replace(chr(96), "").lstrip("# -*\n")
    visible = " ".join(visible.split())
    require(safe_text(visible, 6000), "no_safe_text")
    if len(visible) > 110:
        visible = visible[:109] + "…"
    return {
        "summary": visible,
        "position": settings["preferredPosition"],
        "tags": [],
    }, "text_only" if viewed else "image_unconfirmed"


def publish(channel, payload, scene, reference=None):
    xml = serialize(scene)
    payload["layoutSha256"] = hashlib.sha256(xml).hexdigest()
    channel.answer(json.dumps(payload, allow_nan=False).encode(), xml, reference)
    deadline = time.monotonic() + 4
    while time.monotonic() < deadline:
        status = decode(channel.get("status.json", 4096))
        if status["last"]["batch"] != payload["batch"]:
            return {"phase": "superseded"}
        data = status.get("osd", {})
        if (
            data.get("batch") == payload["batch"]
            and data.get("sequence") == payload["sequence"]
            and data.get("stage") == payload["stage"]
            and data.get("phase") in {"shown", "suppressed", "hidden"}
        ):
            require(
                all(
                    type(data.get(k)) is int and 0 <= data[k] <= 3
                    for k in ("marks", "requested")
                ),
                "bad_osd_status",
            )
            require(
                data["marks"] <= data["requested"] <= len(scene["tags"]),
                "bad_osd_counts",
            )
            result = {
                k: data[k] for k in ("phase", "stage", "sequence", "marks", "requested")
            }
            # Older listeners report only the total. Never infer which mark
            # survived a partial match from the ordering in the submitted XML.
            counts = ("boxes", "arrows", "referenceLabels")
            if data["phase"] == "shown" and any(k in data for k in counts):
                arrows = sum(bool(t.get("arrow")) for t in scene["tags"])
                require(
                    all(type(data.get(k)) is int and 0 <= data[k] <= 3 for k in counts)
                    and data["requested"] == len(scene["tags"])
                    and data["boxes"] <= data["requested"] - arrows
                    and data["arrows"] <= arrows
                    and data["boxes"] + data["arrows"] == data["marks"]
                    and data["referenceLabels"] <= data["requested"] - data["marks"],
                    "bad_osd_counts",
                )
                result.update({k: data[k] for k in counts})
            for key in ("x", "y"):
                if type(data.get(key)) is int and 0 <= data[key] < 16384:
                    result[key] = data[key]
            if re.fullmatch("[a-z_]{1,36}", data.get("reason", "")):
                result["reason"] = data["reason"]
            return result
        time.sleep(0.09)
    return {"phase": "unconfirmed"}


def discard_observation(root, record):
    # Only key-down frames belong in the 90-snapshot journal. A live HUD
    # reference has a much shorter lifetime and is never used by a new turn.
    folder = root / "observed"
    for ref in record.pop("observations", []):
        require(
            not folder.is_symlink() and ID.fullmatch(ref["id"]), "invalid_reference"
        )
        (folder / (ref["id"] + ".jpg")).unlink(missing_ok=True)


def reference_for(root, last, record, view):
    if view == str(root / "frames" / (last["id"] + ".jpg")):
        return True, None
    for ref in record.get("observations", []):
        require(ID.fullmatch(ref["id"]), "invalid_reference")
        if view == str(root / "observed" / (ref["id"] + ".jpg")):
            return True, ref
    return False, None


def deliver(root, p, bid, turn, reply, authorized, connect=SFTP):
    path = receipt(root, bid)
    stage = reply.get("stage", "final")
    require(
        stage in ("accepted", "viewing", "partial", "final", "interrupted"), "bad_stage"
    )
    if reply.get("skip") in (
        "timeout",
        "no_answer",
        "interrupted",
        "unconfirmed",
        "redirected",
    ):
        stage = "interrupted"
    terminal = stage in ("final", "interrupted")
    with locked(root):
        r = get(path)
        require(
            r["state"] == "sent"
            and r["threadId"] == p["threadId"]
            and UUID.fullmatch(turn)
            and r["turnId"] == turn
            and "osd" not in r,
            "wrong_answer_turn",
        )
        latest = latest_batch(root)
        seq = r.get("sequence", 1) + 1
        require(seq <= 8192, "too_many_updates")
        if (
            reply.get("skip") == "redirected"
            or not latest
            or latest["id"] != bid
            or not matches(latest, p)
        ):
            if terminal:
                discard_observation(root, r)
                put(path, {**r, "osd": {"phase": "superseded"}})
            return {"phase": "superseded"}
        p = for_batch(latest, p)
        r["sequence"] = seq
        if terminal:
            r["osd"] = {"phase": "publishing"}
        put(path, r)
    try:
        settings = p.get("osd", DEFAULT_OSD)
        f = latest["frames"][-1]
        viewed, ref = reference_for(root, f, r, reply.get("view"))
        reference = None
        if stage in MESSAGES:
            mode = "status"
            scene = {
                "position": settings["preferredPosition"],
                "summary": MESSAGES[stage],
                "tags": [],
            }
        else:
            scene, mode = presentation(reply["text"], viewed, settings)
            if not terminal and mode == "xml":
                stage = "live"
            elif not terminal and "position" in r:
                scene["position"] = r["position"]
        if ref and scene["tags"]:
            expected = root / "observed" / (ref["id"] + ".jpg")
            with locked(root):
                require(not expected.is_symlink(), "invalid_reference")
                reference = expected.read_bytes()
            verify(ref, reference)
        with connect(p["folder"], root) as channel:
            if not authorized():
                outcome = {"phase": "paused"}
            else:
                payload = {
                    "version": 1,
                    "batch": bid,
                    "route": p["route"],
                    "image": f["id"],
                    "atMs": int(time.time() * 1000),
                    "stage": stage,
                    "sequence": seq,
                }
                if reference:
                    payload["reference"] = ref
                until = r.get("watch", {}).get("untilMs", 0)
                if until > payload["atMs"]:
                    payload["watchUntilMs"] = until
                outcome = publish(channel, payload, scene, reference)
                outcome["format"] = mode
    except TransportError as exc:
        code = str(exc)
        outcome = {
            "phase": "transport_failed",
            "reason": code if re.fullmatch("[a-z_]{1,48}", code) else "sftp_error",
        }
    except OSError as exc:
        outcome = {"phase": "transport_failed", "reason": type(exc).__name__}
    except (ValueError, KeyError, TypeError, ET.ParseError, RecursionError):
        outcome = {"phase": "invalid_answer"}
    with locked(root):
        record = get(path)
        if record.get("sequence") == seq:
            if outcome.get("format") == "xml":
                record["position"] = scene["position"]
            if (
                not terminal
                and stage in ("partial", "live")
                and outcome["phase"] == "shown"
            ):
                record["streamed"] = record.get("streamed", 0) + 1
            record["osd" if terminal else "progress"] = outcome
            record["updates"] = [
                *record.get("updates", []),
                {"stage": stage, "sequence": seq, **outcome},
            ][-12:]
            if terminal:
                discard_observation(root, record)
            put(path, record)
    return outcome


def queued(root, p, channel, active, bid=None, *, codex_waiting=False):
    with locked(root):
        b = latest_batch(root)
        if not b:
            return {"phase": "no_batch"}
        path = receipt(root, b["id"])
        if codex_waiting:
            if not path.exists() or not get(path).get("direct", {}).get("queuedId"):
                return {"phase": "superseded"}
        if (
            not matches(b, p)
            or (bid is not None and b["id"] != bid)
            or (not codex_waiting and path.exists())
            or time.time() - b["frames"][-1]["pressedMs"] / 1000 > 60
        ):
            return {"phase": "superseded"}
    p = for_batch(b, p)
    message = (
        "Mac 已收到畫面，準備傳送到目前對話。"
        if active
        else "Mac 已收到畫面，請在 Codex 開啟 F9 路由。"
    )
    if codex_waiting:
        message = "已排入 Codex，等待目標對話取件。長按 F9 可取消等待。"
    payload = {
        "version": 1,
        "route": p["route"],
        "batch": b["id"],
        "image": b["frames"][-1]["id"],
        "atMs": int(time.time() * 1000),
        "stage": "queued",
        "sequence": 1,
    }
    scene = {
        "summary": message,
        "position": p.get("osd", DEFAULT_OSD)["preferredPosition"],
        "tags": [],
    }
    return publish(channel, payload, scene)
