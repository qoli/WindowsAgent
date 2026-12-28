# Realtime Action

This experimental Python tool runs on the supervising Harness. It uses an
existing WindowsAgent installation and the host's native pointer and key
adapters. A fresh capture with a valid foreground and `rule.status=unmatched`
can use the common tools. A matching Rule v7 can add application tools.
Live game navigation with this revision still needs acceptance.

For the opt-in, local **one guide / one action per observation** loop, see
[Streaming execution](streaming/README.md). Run
`python -m tools.realtime_action.streaming --help` for the Windows surface,
local Qwen4 MLX model and independent post-stop verification. The streaming
command defaults to zero input. The command below retains its
existing ordered-step behavior and model selection.

## One goal, ordered steps

The Harness supplies scope and completion evidence once. A single
`gpt-realtime-2.1` session sees unmarked frames and returns ordered steps via
`propose` (an empty list hands off). No audio is sent. Realtime can request
`activate(target, poi)`, `press_key`, `wait`, `finish` and the scoped `map_select`.

[Resolver](resolver.py) matches a unique confident label within the POI search region of the original
capture. Otherwise it combines OCR labels and ScreenParser detections from
that same frame. Only Decisions sees indexed screenshots, candidate crops
and immutable IDs. The API chooses an element or ESCALATE. The candidate
count is independent of how many intents the model produced.

Validate all steps against the remaining operation budget before dispatch.
Resolve, review and recheck each step on its own view. Capture after each
input. If the foreground or overall scene changes, discard the remainder
and return the new screen and progress to the same session. An intervention
also discards the remainder. Errors and vetoes stop execution.
Use `wait` or `finish` alone. Map travel or refresh must come last.
Each reply consumes one turn, even when it contains multiple operations. The Harness owns scope. Decisions sees the target, images and choices for
resolution. For `finish`, it receives only a fresh image and the visible condition
from `--completion-check`. Without that condition, finish hands off to the Harness.
Neither call receives `--goal` or history. See the [design](../../docs/design/realtime-action.md).

## Foreground changes

The goal stays in its own message. After an input, a wait or a Harness
intervention, a fresh capture may identify a different foreground process. The
Harness removes the old screen messages, clears recent steps,
and derives the offered tools from the new foreground and view. It keeps
the same session, goal and remaining budgets. Only a matching Rule and a
recognized campaign map enable `map_select`.

During input preflight, map refresh and completion verification, the foreground
must still match the captured PID, executable name and path. A change stops
the operation. Returning to an earlier application requires a new proposal.
For each matched executable, the Harness checks the installed Rule and live
catalog when binding. A change in Rule status or generation for a previously
seen executable ends the run.

For `press_key`, choose one logical key from the supported subset of
[W3C KeyboardEvent.key](https://www.w3.org/TR/uievents-key/). The schema
publishes the case-sensitive values from [keys.py](keys.py). Use `Meta` for
Windows, `Control` for Ctrl, `Alt`, `Shift`, `Escape`, `ArrowDown` and a literal
space (`" "`). Physical codes such as `AltLeft`, WindowsAgent names such as
`Key_Win` and legacy aliases such as `esc` fail validation. The Harness owns
any PC-specific remapping. A letter requests a single press. Both `a` and
`A` press `Key_A` without adding Shift. The active keyboard layout, input method
and modifier state determine the resulting text. The Harness rejects unsupported keys,
chords, multiple keys in one field and custom durations. After rechecking foreground identity
and scene freshness it requests one 60 ms press through the WindowsAgent
key adapter, checks the returned key and captures the result.

During a transition, `{"tool":"wait","target":"Loading in progress"}` pauses
for one second and takes a fresh full capture for the same session. It uses
one turn and no input operations. The deadline and turn limit still apply.
Waiting alone cannot establish completion.
If the first frame after a travel input still shows the map, `travel_status`
reports the requested destination and the pending arrival check to Realtime.

For example, a proposal for a label in the lower part of a screen might be

```json
{
  "view": 4,
  "observation": "The travel label is visible near a second label.",
  "steps": [
    {"tool":"activate","target":"傳送點","poi":[6,7]}
  ]
}
```

### Target resolution

- For plain labels copy the full text. For an icon or duplicate label give
  visual details, grouping and relative order. Only `activate` takes a required `poi`.
  Estimate a single `[column, row]` from [1,1] to [12,12] on an invisible
  full-screen grid. The model never chooses a pixel or a rectangle.
- PP-OCR searches 3×3 cells, then adds two rings on a miss. Clipping repairs
  remain local. A fresh check verifies the resolved label before input.
  ScreenParser still processes the full capture, but the Resolver offers
  only boxes centered in the search region. Never click the POI itself.
- For ambiguous descriptions, selectable visual boxes require a detection
  score of at least 0.5. Similar peers at or above 0.3 may contribute only
  to relative order. Decisions sees at most 40 IDs and can decline. A reported
  choice confidence below 0.6 causes handoff. Treat these as experimental
  thresholds. Verify the actual selected box again before dispatch.
- The CPU detector preserves aspect ratio, limits small crops to 2×
  enlargement and caps the input at 1280×1536. Recognition uses the
  pinned w480 graph. This path is designed for horizontal UI labels.
- Normalize Unicode NFC, case and spacing. Compare whole labels by normalized
  Levenshtein similarity. Allow minor separators before spaces and one edit
  per alphabetic word of at least eight characters (longer spelling), keeping
  the first character. Preserve numeric tokens and short words.
- Require similarity ≥ 0.87, recognition ≥ 0.85 and detection ≥ 0.55.
  The heuristic score weights these signals at 60%, 30% and 10% respectively.
  Require a score ≥ 0.88 and a lead ≥ 0.05 over the next eligible text match.
  Duplicate winners require disambiguation. Unresolved clipping stops the click.
  The fresh capture must reproduce the selected OCR string exactly and pass
  the existing geometry and pixel checks. Scores are uncalibrated.

## Run from the checkout root

Use Python 3.11 or newer on the Harness and a private environment outside
the checkout. Install `tools/realtime_action/requirements-ppocr.txt`.
The [existing model preparer](../../README.md) supplies the three required
files in its width-480 bundle.

- `ppocrv6-small-det.onnx`
- `ppocrv6-small-rec-w480.onnx`
- `ppocrv6-small-characters.json`

Set `--ppocr-bundle` to that folder. The default is
`~/.cache/windowsagent/realtime`. All three hashes are pinned in
[ppocr.py](ppocr.py). This is a dedicated CPU-only ONNX Runtime session on
the Harness, with provider fallback disabled. Windows DirectML profiles are
unchanged. The models load only on first activation. To omit
local text recognition explicitly, install `requirements.txt` and supply
`--no-ppocr`.

Use the maintained capture helper to confirm foreground identity. For a
matched Rule, read the workspace guidance and check the live catalog.
Optionally pass `--exe "$EXE"` and, for a matched Rule, `--generation "$GENERATION"`
to check the initial capture only. Set `CAPTURE_HELPER` to the trusted
`capture_go_agent.py` path and `PPOCR_BUNDLE` to the prepared folder.
Set `OPENAI_API_KEY` in the private Harness environment, or use
`--key-file` with an external file containing a single `OPENAI_API_KEY=`
entry. Never put credentials or private endpoints in this repository.

```bash
source .agents/skills/use-windows-pc/scripts/resolve-pc.sh
python3 -m tools.realtime_action \
  --capture-helper "$CAPTURE_HELPER" --ppocr-bundle "$PPOCR_BUNDLE" \
  --goal "Show the system display settings. Finish when the current resolution is visible. Leave all settings unchanged." \
  --completion-check "The current resolution is visible in Display settings." \
  --mode preview
```

**Preview still sends images and text to OpenAI and incurs API usage.**
Use only with authorized content. Captures include the primary monitor,
including newly focused applications. Provide exclusive control for live input. Permission and game
rules for the task still apply. The tool checks foreground identity, Rule
generation, pointer state, capture integrity, display dimensions and scene
changes. These checks cannot eliminate races with the user or another
process. The host adapters enforce the supplied foreground identity. They
do not hold an exclusive lease across the entire session.

| Mode | Behavior |
| --- | --- |
| `preview` | Default. Stops before the first desktop input or map refresh. |
| `review` | Requires a terminal. Inspect the named evidence file. Type `allow N` for that one selected input on view N. A handoff offers one Harness step unless `--unguided` is set. |
| `apply` | Executes selected, checked inputs within the supplied limits. Escalation ends the run. |

### One Harness step

In interactive review, Decisions ESCALATE (including low confidence) and
an empty Realtime proposal suspend input. Inspect `intervention.request`,
the private screenshot and, when present, `indexed-N.png` and
`elements-N.png`. Return stops the run. To intervene, submit one line for
the current view. These are alternative examples for view 4.

```text
step 4 {"tool":"press_key","key":"Tab"}
step 4 {"tool":"element","id":"E2"}
step 4 {"tool":"click_text","text":"Continue","poi":[6,7]}
```

Only the IDs listed in this request are valid. The text option requires
PP-OCR and uses the standalone label search policy. Inspect the resulting
review evidence and enter `allow 4` only for the intended input. The same
preflight checks apply. A failed check stops the run. After dispatch the
same session receives feedback and a fresh screen. No new goal or hints
are sent. The intervention consumes one operation and the current turn.
A fourth request ends with `INTERVENTION_LIMIT`. The limit applies across
foreground changes. A resolver failure before Decisions, a failed finish
check or a transport error does not authorize a step.

Older callers must replace `candidates` with ordered `steps` and remove
`--text-replans`. The Resolver handles label misses within its bounded search.
Review uses a unique view ID per step, so consecutive model calls may skip IDs.

Control the budget with `--turns`, `--operations`, `--seconds` and
`--tokens`. Token usage is checked after each model response. Send SIGINT
or create `STOP` in the run folder to cancel. A submitted input may already
have executed. The Harness polls the same invocation and requests its
advertised stop operation on interruption. It never resubmits an input.

Private records live in `~/.local/state/windowsagent/realtime/<run>/`.
Keep them private and remove them when they are no longer needed. Each
`events.jsonl` records the capture identity, native crop, sent dimensions,
model calls, choices, OCR resolution, preflight and host invocation evidence.
Model timings measure Harness wall time including network. OCR timings are
local and include model loading on first use. The final event reports
`COMPLETED` or `PREVIEW` (exit 0), `ESCALATED` (2), `FAILED` (1) or
`CANCELLED` (130). Read the event to distinguish a preview from a verified
goal.

## Campaign map context

For PathOfExileSteam.exe the Harness recognizes the visible chapter on
the existing full frame. Both Realtime and Decisions receive that chapter's
[local planning data](../../Rules/PathOfExileSteam.exe/Tools/README.md#campaign-map-discovery)
in `campaign_map`, including the original capture time. Each area has an
`interactable` boolean. Only `AVAILABLE` destinations have `true`, meaning
the last scan confirmed direct travel. Names normally appear only in
tooltips. The map index provides identity even when the name is hidden.

A travel candidate has the form
`{"tool":"map_select","target":"<exact area name>","map_refresh":false}`.
The default for `map_refresh` is false. The Harness uses the original native
pixels from that snapshot. Missing, ambiguous, unavailable or stale-generation
targets return control. A fresh capture must still show the same chapter,
the same cache must be in effect and scene and local pixel checks must pass.

No lookup starts a scan, even for `CACHE_MISS`. A selected `map_select` with
`map_refresh=true` uses `target` for the explicit reason to rescan. It consumes
one operation, requires approval in review and is blocked in preview. The scan
moves the pointer without travelling. The next turn receives the updated
chapter for a new selection. Neither cached data nor refresh proves arrival.

## Offline checks

```bash
PPOCR_BUNDLE="$PPOCR_BUNDLE" python3 -m unittest discover -s tools/realtime_action -t tools
```

The tests use fake model responses and synthetic captures. Setting a bundle
enables actual pinned CPU inference. They never contact OpenAI or a Windows
desktop. Run `ruff check tools/realtime_action` and
`ruff format --check tools/realtime_action` for style checks.
