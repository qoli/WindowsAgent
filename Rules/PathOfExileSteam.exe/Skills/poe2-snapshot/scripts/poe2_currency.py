"""Hand the fixed POE2 currency slots to the visual Harness. Never infer counts."""

import hashlib
import io
import json
import os
import sys
import tempfile
from pathlib import Path

from PIL import Image

import windowsagent_client as agent
from poe2_evidence import StateError, read_input, require, utc
from poe2_rule import RULE, generation, precondition

ACTION = "poe2/currency-scan"


def capture_bytes(capture, label="CURRENCY"):
    require(
        capture["foreground"]["executable_name"] == RULE
        and capture["rule"]["status"] == "matched"
        and capture["rule"]["id"] == RULE
        and capture["profile"] == "native-png"
        and capture["include_cursor"] is False
        and (capture["width"], capture["height"]) == (2560, 1440),
        f"{label}_CAPTURE",
    )
    raw = Path(capture.get("png_path") or capture["image_path"]).read_bytes()
    require(hashlib.sha256(raw).hexdigest() == capture["sha256"], f"{label}_DIGEST")
    return raw


def read_page(capture, invoke):
    raw = capture_bytes(capture)
    reviewed = capture["rule"]
    require(reviewed.get("schemaVersion") == 7, "CURRENCY_RULE_SCHEMA")
    expected = generation(reviewed)
    report = invoke(reviewed)
    ref = report["invocationId"]
    require(
        report["actionId"] == ACTION
        and report["ruleId"] == RULE
        and generation(report.get("ruleVersion")) == expected
        and report["runtime"] == "windows-observation-v1"
        and report["state"] == "COMPLETED"
        and not report.get("errorCode"),
        "CURRENCY_INVOCATION",
        ref,
    )
    return fixed_slots(capture, raw, report["output"], ref, ACTION)


def fixed_slots(capture, raw, out, ref, action_id, *, capture_after=False):
    age = (utc(out["capturedAt"]) - utc(capture["created_at"])).total_seconds()
    if capture_after:
        age = -age
    require(
        out["schemaVersion"] == 1
        and out["source"] == "resident-wgc"
        and out["processId"] == capture["foreground"]["process_id"]
        and 0 <= age <= 10,
        "CURRENCY_EVIDENCE_MISMATCH",
        ref,
    )
    slots, crop = out["slots"], out["crop"]
    left, top = crop["left"], crop["top"]
    require(
        (crop["width"], crop["height"]) == (840, 648)
        and (out["hud"], left, top) in (("CONTROLLER", 320, 224), ("KEYBOARD", 22, 169))
        and len(slots) == len({s["name"] for s in slots}) == 37,
        "CURRENCY_MAP",
        ref,
    )
    with Image.open(io.BytesIO(raw), formats=["PNG"]) as im:
        require(im.size == (2560, 1440), "CURRENCY_DIMENSIONS", ref)
        page = im.crop((left, top, left + 840, top + 648)).convert("RGB")
    # Revalidate the same dedicated slot artwork on the independent PNG.
    for x in (62, 143, 224, 332, 422, 512, 620):
        colours = [page.getpixel((x + dx, y)) for dx in range(-12, 12) for y in range(67, 71)]
        hits = sum((b - r if x < 300 or x == 512 else r - b) >= 10 for r, _, b in colours)
        greens = [g for _, g, _ in colours]
        require(hits >= (28 if x == 512 else 60) and (x >= 300 or max(greens) - min(greens) >= 24), "CURRENCY_PAGE_CHANGED", ref)
    sheet = Image.new("RGB", page.size)
    for slot in slots:
        x, y = slot["x"], slot["y"]
        require(36 <= x <= 804 and 36 <= y <= 612, "CURRENCY_BOUNDS", ref)
        sheet.paste(page.crop((x - 36, y - 36, x + 36, y + 36)), (x - 36, y - 36))
    return sheet, {
        "actionId": action_id,
        "invocationId": ref,
        "captureId": capture["id"],
        "capturedAt": capture["created_at"],
        "layoutCheckedAt": out["capturedAt"],
        "processId": out["processId"],
        "hud": out["hud"],
        "slots": slots,
    }


def invoke(reviewed):
    url = agent.normalize_base_url(os.environ["WINDOWS_AGENT_HTTP_ORIGIN"])
    client = agent.opener()
    expected = precondition(client, url, reviewed)
    with agent.request(
        client,
        "POST",
        url + "/v1/actions/invoke",
        10,
        ACTION,
        {"actionId": ACTION, "inputs": {}, "expectedRule": expected},
    ) as response:
        require(response.status == 200, "CURRENCY_HTTP")
        return agent.read_json(response, ACTION)


if __name__ == "__main__":
    try:
        image, result = read_page(read_input(sys.stdin.buffer), invoke)
        with tempfile.NamedTemporaryFile(
            prefix="poe2-currency-", suffix=".png", delete=False
        ) as f:
            image.save(f, format="PNG")
            result["image_path"] = f.name
        print(json.dumps(result, ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (agent.ClientError, OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(f"Currency handoff failed: {error}")
