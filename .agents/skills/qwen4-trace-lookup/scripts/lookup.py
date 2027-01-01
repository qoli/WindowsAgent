"""Read one Qwen4 Inspector reference from the local WindowsAgent journal."""
import argparse
import json
import os
import re
import sys
from pathlib import Path


def parse(text):
    parts = text.split()
    if len(parts) == 2:
        return (*parts, None, None, None, None)
    if len(parts) < 4:
        raise ValueError("expected runId start [turnId stage [#N] [invocationId]]")
    run, start, turn, stage, *tail = parts
    number = None
    if tail and tail[0].startswith("#"):
        if not re.fullmatch(r"#[1-9][0-9]*", tail[0]):
            raise ValueError("invalid stage occurrence")
        number = int(tail.pop(0)[1:])
    if len(tail) > 1:
        raise ValueError("unexpected fields after stage")
    return run, start, turn, stage.lower(), number, tail[0] if tail else None


def discover(run, start):
    base = Path(os.getenv("XDG_STATE_HOME") or Path.home() / ".local/state")
    root = base / "windowsagent"
    if not root.is_absolute() or root.is_symlink() or not root.is_dir():
        raise ValueError(f"invalid WindowsAgent state root: {root}")
    matches = []
    errors = []
    for folder, dirs, files in os.walk(root, onerror=errors.append):
        dirs[:] = [d for d in dirs if d not in {"pixels", "cache", "gocache", ".git"}]
        if not {"manifest.json", "events.jsonl"}.issubset(files):
            continue
        path = Path(folder)
        manifest, log = path / "manifest.json", path / "events.jsonl"
        if any(p.is_symlink() or not p.is_file() for p in (manifest, log)):
            continue
        try:
            m = json.loads(manifest.read_bytes())
        except (ValueError, OSError) as exc:
            errors.append(exc)
            continue
        if (isinstance(m, dict) and m.get("protocol") == "windowsagent-realtime-episode-v1"
                and m.get("runId") == run and m.get("start") == start):
            matches.append((log, m))
    if errors:
        print(f"warning: incomplete scan ({len(errors)} errors)", file=sys.stderr)
    if len(matches) != 1:
        raise ValueError(f"expected one episode under {root}, found {len(matches)}: "
                         + ", ".join(str(p) for p, _ in matches))
    return matches[0]


def events(path):
    with path.open("rb") as stream:
        for line, raw in enumerate(stream, 1):
            if not raw.endswith(b"\n"):
                print(f"warning: unfinished line {line}", file=sys.stderr)
                break
            try:
                row = json.loads(raw)
            except ValueError as exc:
                raise ValueError(f"invalid journal line {line}") from exc
            yield line, row["event"], row["data"]


def lookup(args):
    run, start, tid, stage, number, invocation = parse(args.reference)
    log, manifest = discover(run, start)
    result = dict(runId=run, start=start, journal=str(log), guideSHA256=manifest.get("guideSHA256"))
    if args.guide:
        result["guide"] = manifest["configuration"]["task"]["guide"]
    starts, inputs, turns, actions = [], {}, [], []
    previous = proof_id = None
    for line, event, d in events(log):
        if event == "turn":
            t = d["turn"]
            previous = t["id"]
            if tid is None:
                turns.append(dict(line=line, id=previous, op=t.get("op"),
                                  frame=t.get("frame", {}).get("sequence")))
            elif previous == tid:
                turns.append(t)
                result["turnLine"] = line
        elif event in ("submission", "receipt"):
            call = d.get("call", {}).get("callId")
            if tid is None or call == tid:
                actions.append(dict(line=line, event=event, callId=call,
                                    invocationId=d.get("invocationId"), state=d.get("state")))
        elif event == "discard" and (tid is None or d.get("proposal") == tid):
            actions.append(dict(line=line, event=event, callId=d.get("proposal"), reason=d.get("reason")))
        elif event == "verification.prompt":
            proof_id = d.get("id", previous)
            if stage == "proof" and tid == proof_id:
                starts.append((line, dict(d, stage="proof")))
        elif event == "verification" and tid and stage == "proof" and tid == (proof_id or previous):
            result.update(verificationLine=line, verdict=d.get("verdict"))
        elif tid and event == "inference.start" and d.get("id") == tid and stage != "proof":
            starts.append((line, d))
        elif tid and event == "inference.input" and d.get("id") == tid and d.get("stage") == stage:
            inputs[d["index"]] = (line, d["input"])
    result["actions"] = actions
    if tid is None:
        assessment = log.with_name("assessment.json")
        result["turns"] = turns
        if assessment.is_file() and not assessment.is_symlink():
            info = json.loads(assessment.read_bytes())
            result["assessment"] = {k: info.get(k) for k in ("end", "error", "receipts")}
        return result
    if invocation and not any(a.get("invocationId") == invocation for a in actions):
        raise ValueError("invocationId does not match this turn's submission or receipt")
    if len(turns) > 1:
        raise ValueError("duplicate turn ID")
    t = turns[0] if turns else {}
    branches = t.get("branches") or []
    steps = t.get("tokenBudgets") or branches
    if not steps or stage == "proof":
        steps = [d for _, d in starts]
    indexes = [i for i, step in enumerate(steps) if step["stage"] == stage]
    if not indexes or (number and number > len(indexes)):
        raise ValueError("turn, stage or occurrence not found")
    if number is None and len(indexes) > 1:
        raise ValueError(f"ambiguous {stage}, specify #1 through #{len(indexes)}")
    i = indexes[(number or 1) - 1]
    step = steps[i]
    request = {}
    if i < len(starts):
        result["startLine"], request = starts[i]
        if request["stage"] != stage:
            raise ValueError("inconsistent stage at request index")
    branch = branches[i] if stage != "proof" and i < len(branches) else {}
    if branch and branch["stage"] != stage:
        raise ValueError("inconsistent branch at request index")
    answer = branch.get("answer", {})
    result.update(turnId=tid, stage=stage, index=i, op=t.get("op"),
                  frame=branch.get("frame") or request.get("frame") or t.get("frame"),
                  generatedTokens=step.get("generatedTokens", answer.get("generatedTokens")),
                  elapsedMs=step.get("elapsedMs", branch.get("elapsedMs")),
                  truncated=step.get("truncated"), error=step.get("error"),
                  redacted=step.get("responseRedacted", False),
                  response=answer.get("text") or step.get("rejectedResponse") or step.get("partial"))
    result["inputLine"], data = inputs.get(i, (None, {}))
    result["inputTokens"] = len(data["ids"]) if "ids" in data else answer.get("promptTokens")
    if args.prompt:
        result["prompt"] = step.get("prompt", request.get("prompt"))
    if args.raw:
        result["raw"] = data.get("text")
    if args.ids:
        result["ids"] = data.get("ids")
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", help="quoted Inspector reference")
    for flag in ("prompt", "raw", "ids", "guide"):
        parser.add_argument("--" + flag, action="store_true", help="include " + flag)
    try:
        print(json.dumps(lookup(parser.parse_args()), ensure_ascii=False, indent=2))
    except (ValueError, OSError, KeyError, TypeError, AttributeError) as exc:
        parser.error(str(exc))
