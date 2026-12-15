# Realtime Action

This experimental Python tool runs on the supervising Harness. It uses an
existing WindowsAgent installation, a matched Rule v7 and the host's native
pointer and key adapters. It adds no HTTP routes, Rule packages or background
services. Live game navigation with this revision still needs acceptance.

## One goal, one selection per turn

1. The Harness supplies the task, allowed scope and an observable completion
   condition in `--goal`. The first message carries this goal once.
2. A single text-only `gpt-realtime-2.1` WebSocket session sees the latest
   capture with a numbered grid. It calls `propose` with the view ID, an
   observation and up to five candidate tools. No audio is sent.
3. `POST /v1/decisions` with `gpt-6-luna` receives the goal, recent steps,
   observation, current marked image and the candidate list. It can return
   one candidate ID or `ESCALATE`. It cannot change arguments or invent a
   point. Escalation returns control to the Harness without executing a tool.
4. A selected `click_text` starts local PP-OCR on the specified part of the
   unmarked native frame. The Harness requires a unique exact label. It
   checks the same area on a fresh capture before dispatch. The originally
   resolved point must still be near the new center. Box overlap must be
   at least 0.75 IoU and luminance correlation within the original label
   must be at least 0.90. Global scene changes still veto input. No automatic search
   expansion, fuzzy matches, guessed clicks or retries occur.
5. After input, the Harness takes a new full capture and returns the observed
   change and the frame to the same session. Completion requires a selected
   `finish` and a separate visual check of a fresh full frame. A completed
   input invocation alone proves only that the host executed the input.

For example, a proposal for a label in the lower part of a screen might be

```json
{
  "view": 4,
  "observation": "The travel label is visible near a second label.",
  "candidates": [
    {"tool":"click_text","target":"Open travel options","text":"傳送點","poi":[7,9,9,11]},
    {"tool":"inspect","target":"Read nearby labels","poi":[7,8,10,11]}
  ]
}
```

### Screen coordinates

- A POI uses **[left column, top row, right column, bottom row]**. Cells
  run from 1 to 12 on both axes. Both ends are inclusive. The smallest
  region is one cell. Cell IDs remain tied to the primary screen even
  after an `inspect`. A region outside the current view is invalid.
- On a native W×H capture the horizontal pixel interval is
  `[floor((left-1)×W/12), floor(right×W/12))`. Rows follow the same
  formula. At 2560×1440, the example spans x=1280…1919 and y=960…1319.
  The text detector and recognizer see this native crop without annotations.
  The Harness adds the crop offset once. Resizing the model view keeps the
  aspect ratio and adds no padding.
- `inspect` and `overview` change the visible region without Windows input.
  Gold rectangles mark text search areas. Cyan rectangles show proposed
  inspections. Magenta rings show exact proposed pointer points.
- For icons, `click` and `hover` take x and y in 0…1000 relative to the
  **current view**. Endpoints map to the first and last native pixels.
  A separate Decisions predicate checks these points and any allowed key
  presses. Only explicitly enabled keys are available. `wait` obtains a
  fresh frame after one second.
- The CPU detector preserves aspect ratio, limits small crops to 2×
  enlargement and caps the input at 1280×1536. Recognition uses the
  pinned w480 graph. The exact string, punctuation, case and script must
  match. Clipped, duplicate and low confidence labels cause escalation.
  This path is designed for horizontal UI labels. Confidence thresholds
  are heuristics and visual ambiguity remains possible.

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

Use the maintained capture helper to confirm foreground identity. Read the
matched workspace guidance and check the live catalog. Set `EXE` and
`GENERATION` from that evidence. Set `CAPTURE_HELPER` to the trusted
`capture_go_agent.py` path and `PPOCR_BUNDLE` to the prepared folder.
Set `OPENAI_API_KEY` in the private Harness environment, or use
`--key-file` with an external file containing a single `OPENAI_API_KEY=`
entry. Never put credentials or private endpoints in this repository.

```bash
source .agents/skills/use-windows-pc/scripts/resolve-pc.sh
python3 -m tools.realtime_action \
  --exe "$EXE" --generation "$GENERATION" \
  --capture-helper "$CAPTURE_HELPER" --ppocr-bundle "$PPOCR_BUNDLE" \
  --goal "Open the travel panel. Finish when its map is visible. Avoid other controls." \
  --mode preview
```

**Preview still sends images and text to OpenAI and incurs API usage.**
Use only with authorized content. The primary monitor may include other
windows. Provide exclusive control for live input. Permission and game
rules for the task still apply. The tool checks foreground identity, Rule
generation, pointer state, capture integrity, display dimensions and scene
changes. These checks cannot eliminate races with the user or another
process. The host adapters enforce the supplied foreground identity. They
do not hold an exclusive lease across the entire session.

| Mode | Behavior |
| --- | --- |
| `preview` | Default. Stops before the first desktop input. Read-only inspections can precede it. |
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
in `campaign_map`, including the original capture time. Coordinates in this
context are full-screen fractions from 0 through 1000. The local JSON retains
native pixels. Other applications and zoomed views do not get the context.

No lookup starts a scan, even for `CACHE_MISS`. Only a proposed and selected
`map_refresh` can start one within this loop. It consumes an operation,
requires approval in review, and is blocked in preview. It moves the pointer
without travelling. After the scan the next full view reads the updated
chapter. Cached data and refresh completion cannot establish arrival.

## Offline checks

```bash
PPOCR_BUNDLE="$PPOCR_BUNDLE" python3 -m unittest discover -s tools/realtime_action -t tools
```

The tests use fake model responses and synthetic captures. Setting a bundle
enables actual pinned CPU inference. They never contact OpenAI or a Windows
desktop. Run `ruff check tools/realtime_action` and
`ruff format --check tools/realtime_action` for style checks.
