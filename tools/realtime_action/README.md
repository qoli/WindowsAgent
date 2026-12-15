# Realtime Action

This experimental Python tool runs on the supervising Harness. It uses an
existing WindowsAgent installation and the host's native pointer and key
adapters. A fresh capture with a valid foreground and `rule.status=unmatched`
can use the common tools. A matching Rule v7 can add application tools.
Live game navigation with this revision still needs acceptance.

## One goal, one selection per turn

1. The Harness supplies the task, allowed scope and an observable completion
   condition in `--goal`. The first message carries this goal once.
2. A single `gpt-realtime-2.1` WebSocket session sees the latest
   unmarked screen capture. It calls `propose` with the view ID, an
   observation and up to five candidates from `press_key`, `click_text`, `click_element`,
   `map_select`, `wait` and `finish`. Realtime keeps only useful alternatives.
   An empty list returns control immediately. No audio is sent.
3. A single candidate proceeds to the normal checks without a selection
   request. For multiple candidates, `POST /v1/decisions` with
   `gpt-6-luna` receives the goal, recent steps,
   observation, current unmarked image and the candidate list. It can return
   one candidate ID or `ESCALATE`. It cannot change arguments or invent a
   point. Escalation returns control to the Harness without executing a tool.
4. A selected `click_text` starts local PP-OCR on the specified part of the
   unmarked native frame. The Harness scores complete labels and requires a clear winner. It
   checks the same area on a fresh capture before dispatch. The originally
   resolved point must still be near the new center. Box overlap must be
   at least 0.75 IoU and luminance correlation within the original label
   must be at least 0.90. Global scene changes still veto input. On `TEXT_CLIPPED`, PP-OCR expands each touched edge by one virtual cell
   and reads the same image again, at most twice per stage. The full match
   must contain the original center. Preflight starts with the resolved crop.
   Expansion never triggers another proposal or repeats an input.
   A selected `map_select` resolves a unique area name using the current
   chapter's cache. The Harness owns pointer placement.
5. After input, the Harness takes a new full capture and returns the observed
   change and the frame to the same session. Completion requires a selected
   `finish` and a separate visual check of a fresh full frame. A completed
   input invocation alone proves only that the host executed the input.

## Foreground changes

The goal stays in its own message. After an input, a wait or new Harness
guidance, a fresh capture may identify a different foreground process. The
Harness removes the old screen messages, clears recent steps and OCR misses,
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
chords, sequences and custom durations. After rechecking foreground identity
and scene freshness it requests one 60 ms press through the WindowsAgent
key adapter, checks the returned key and captures the result.

During a transition, `{"tool":"wait","target":"Loading in progress"}` pauses
for one second and takes a fresh full capture for the same session. It uses
one turn and no input operations. The deadline and turn limit still apply.
Waiting alone cannot establish completion.
If the first frame after a travel input still shows the map, `travel_status`
reports the requested destination and the pending arrival check to both
models. It does not force a selection.

For example, a proposal for a label in the lower part of a screen might be

```json
{
  "view": 4,
  "observation": "The travel label is visible near a second label.",
  "candidates": [
    {"tool":"click_text","target":"Open travel options","text":"傳送點","poi":[8,10]}
  ]
}
```

### Screen coordinates

- A POI is **one cell [column, row]** on a virtual 12×12 grid covering the full primary screen. Both
  indices run from 1 to 12, starting at the top left. `click_text` and `click_element`
  accept a POI. The model estimates the cell containing the target center.
  Four-number rectangles are rejected.
- For example, `{"tool":"click_element","type":"Image","poi":[6,7],"target":"Select thumbnail"}`
  requests the unique Image centered in that cell. Only the selected proposal triggers
  ScreenParser. Confidence below 0.5, multiple matches, no match or a changed
  box region on the fresh capture stops input. The type describes appearance.
  It does not establish interactivity or the outcome of a click.
- PP-OCR includes one ring of neighboring cells in the OCR crop to keep
  text crossing grid lines intact. The crop stops at the screen edges.
  On a native W×H capture, column c gives the horizontal pixel interval
  `[floor(max(0,c-2)×W/12), floor(min(12,c+1)×W/12))`. Rows follow the same
  formula. At 2560×1440, the example spans x=1280…1919 and y=960…1319.
  The text detector and recognizer see this native crop without annotations.
  The Harness adds the crop offset once. Resizing the model view keeps the
  aspect ratio and adds no padding.
- On `TEXT_NOT_FOUND`, PP-OCR adds two rings of cells on the same capture,
  then searches the full screen if needed. Stop at the first confident unique
  match. Ambiguity and low confidence still block input. Clipping repairs have
  a separate budget. Preflight starts with the successful search region.
- Only local review images mark text search regions. The Harness marks a resolved
  native target for review after selection. The proposal schema rejects
  pointer coordinates, key sequences and view manipulation.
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
  Duplicate winners, ambiguous results and unresolved clipping stop the click.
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
unchanged. The models load only after selection of a text action. To omit
the text capability explicitly, install `requirements.txt` and supply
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
| `review` | Requires a terminal. Inspect the named evidence file. Type `allow N` for that one selected input on view N. At a Decisions handoff use `guide <context>` to continue with a fresh full view, or Return to end. |
| `apply` | Executes selected, checked inputs within the supplied limits. Escalation ends the run. |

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
