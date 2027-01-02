# Realtime Action Inspector

Start the viewer before or during a run. No episode selection is required.

```sh
go run ./cmd/qwen4-inspector
```

**Live** opens the newest active task automatically. When idle it shows
the last known record and waits for the next announcement. Service mode
and launches without arguments automatically index valid episode journals
under the private WindowsAgent state root at startup and every ten minutes.
Every ten seconds the viewer also checks today's UTC journal directory and open journals.
The Episode menu receives at most ten recent summaries. **歷史紀錄** searches
by name, producer, date (YYYY-MM-DD), task or journal ID in pages of 25.
Selecting a result loads its details and event stream. Guide comparison
fetches only the comparison manifest and metadata.
This includes tests, synthetic runs and episodes completed while the viewer
was offline. [Journal retention](../realtime-action/README.md#journal-retention)
is independent of Live. A stored journal with journal.json and events.jsonl
can be opened before the manifest exists. Legacy directories still require
a recognized manifest and regular events.jsonl. Missing paths are removed
from selection without renumbering other entries.
No frames are copied. Service configuration entries remain available.
Explicit command-line directories limit historical discovery to those paths.
Selecting a stage pins it in Live. Selecting an older turn opens Replay.
Click Live to resume following.

Rebuild each runner or experiment binary for Live auto-attach.
The shared Go Journal publishes only the durable directory to a private file under
`${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/Core/state/realtime-active/`.
Runner and viewer must share this state root. A heartbeat every two seconds
expires after eight seconds if the runner crashes. Normal shutdown removes
the file. Discovery errors are reported separately from episode execution.
The viewer checks presence every 750 ms and follows journal rows over SSE.
Old runners without announcements can still appear in historical replay.

The viewer listens on 0.0.0.0 with an ephemeral TCP port. On an iPhone
on the same Wi-Fi, open the printed URL for the Mac's LAN IPv4 address.
The random path grants read access to private screenshots, prompts and Thinking text, which may contain sensitive screen or input content.
Keep it private. Use trusted networks only, as HTTP is unencrypted. Stop the inspector with Ctrl+C. This has no effect on the runner.
The viewer creates no additional store and has no control endpoints.

- **Replay** follows new journal events over SSE. Select a turn or stage
  to stop following, then use 回到最新 to resume. Playback advances one
  frame every 1.7 seconds. Times are journal offsets. The unmarked source
  frame is displayed with the configured vision dimensions and an optional
  proposal marker. Receipts confirm delivery only. Proof is a separate frame.
- **Guide** reads the configuration snapshot from the manifest, verifies
  SHA-256 over the original guide string, and compares goal, guide, stage
  prompts and visible condition across episodes. Select a turn and request
  to inspect or copy its recorded prompt. Raw opens the matching worker input
  when recorded. Neither view regenerates missing prompts from current code.
- **Performance** summarizes recorded inference requests. A missing
  assessment leaves the stream open and cannot establish liveness.

In [direct mode](../realtime-action/README.md#direct-mode), a ready turn
shows Stability then ACT. Each `point` appears under the ACT response
with its 0–999 coordinates and native pixel position. Conversion adds
no inference row or token usage. Mixed drags retain their endpoint labels.

Inference Trace lists each recorded locator call in `turn.locations` in request
order (newest first in Live), including detector failures. The runner emits
`locator.start` and `locator.result` with a turn ID and zero-based endpoint
index. Older runs show the same tools at turn completion. A VLM locator and
its model request share one row. The elapsed time covers the whole locator
call. Text and object detectors have no generated token count. Copies of
step IDs use the occurrence of that tool in the turn, starting at one.

For a [per-tool profile](../realtime-action/README.md#per-tool-inference),
Live and Replay show the selected step's model, vision dimensions, effort
and token limit. Guide lists all resolved tools. Older episodes retain the
global vision size. Local Qwen4 defaults to `off` and accepts `low`. Live and Replay display the
prompt and response for Observe, Decide, ACT and each Locate request. The Inspector can still
show `inference.thinking` events recorded in historical episodes.

Rebuild the [Go runner](../realtime-action/README.md) for trace version 2.
The manifest also identifies the episode source path. Each inference.start
records the prompt and requested limit before Ask. The completed turn stores
the same prompt in tokenBudgets even on truncation. Verification.prompt
records the independent verification text returned by the inference path.
These are the text prompts before tokenizer framing. Progress records share
the next durable journal sync. The first request includes the pinned frame metadata
and refers to an already saved PNG. Subsequent requests carry the previous
validated response. Live displays these in newest-first order until the
final turn replaces the in-progress entry. Older runners expose prompts
while running but only publish the frame and answers at turn completion. Old runs without prompts are displayed without reconstruction.

New runners sync an `inference.response` row before frame checks in the
runner, action parsing or localization. Live, Replay and trace lookup use
the turn ID, zero-based request index and stage to match it. This row owns
the decoded response even if the turn is discarded or never completed.
A truncated request can contain a decoded prefix. Possible literal keyboard
payloads are withheld with `responseRedacted` and `redactionReason`.
Older journals still use branch answers, rejected responses and partials.

Open **Raw · 上下文** in the Prompt panel to inspect one request while
Live continues. The native runner emits `inference.input` after writing
the language worker request. Turn ID, zero-based request index and stage
link it to the same step in Live and Replay. Raw decodes every token,
including control tokens and image placeholders. The compact view folds
image pads. Token IDs include cached prefixes. Parameters show image keys
in order, the requested checkpoint boundary, output limit and sampling.
Binary image features are excluded. Older recordings expose only the
stored prompt and never reconstruct a missing token sequence.

Treat the entire output directory as private. Prompts include screen text,
instructions and history. The private journal preserves invalid DECIDE responses
separately from accepted commands. Responses containing a TEXT command
are redacted on rejection. Accepted TEXT commands show only a character
count. Older journals may retain only the discard reason and token count. Truncated read and locate text is shown only when decodable.

## Report an issue

New episodes show the task name, 首輪 or HANDOFF count, and local start time.
Other continuations show the episode number and reason. Guide initially compares
against the parent when available. Expand Journal for the producer, task ID,
parent journal ID and both counters. Older journals retain their labels.

Use **複製本輪 ID** (formerly **複製任務 ID**) for the stable journal ID. **複製此步 ID** adds
`/turn/stage` plus an optional occurrence, for example `/3/locate/2`.
The [lookup skill](../../.agents/skills/qwen4-trace-lookup/SKILL.md)
resolves this directly and retrieves the matching original call and receipt.

For older recordings, **複製任務 ID** copies the recording run ID
and exact manifest start time. To report a particular inference, select
its turn and stage, then tap **複製此步 ID**. The reference includes
the turn ID, stage and matching invocation ID if available. Proof uses
the preceding DONE turn. **複製此步 ID** also captures an in-flight request.

Look up the run ID and start time in manifest.json, then match the turn ID
against events.jsonl. The reference contains no viewer URL or prompt.
If clipboard access is unavailable, long-press the selected text to copy.

## Action latency

Live shows the latest confirmed dispatch with its turn number, including
during subsequent waits. Replay shows timings for the selected action.
Performance lists each dispatch and the mean of available values per metric.

- **Screen-to-Action** measures from receipt of the model's source frame
  (`turn.data.pullStartedAt` plus `pullMs`) to `input.sending.at` on the
  Harness clock. This includes inference and guard preparation. The later
  guard frame is not the source of the decision.
- **Action-to-Action** subtracts successive `input.sending.elapsedMs` values
  within one episode, including any intervening waits or retries.

Only matching submissions by callId count. These are dispatch estimates,
not Windows delivery times or observed effects. The first interval, missing
timestamps and negative differences are excluded from averages.

Select Stability to inspect the four full-screen inputs in time order.
Their labels show source sequence numbers. Open a thumbnail to see the
recorded PNG. Repeated images retain their individual sequence numbers.

Select any inference row to open its Prompt and Response panels immediately
below it. Select it again to collapse. Repeated stages use their occurrence
number within the turn, including in copied references. Missing response
text is marked explicitly. A parsed GRID request in an older recording
is shown separately from the model's original answer.

Select a `locate-object` step in Live or Replay to inspect that endpoint on
the original frame. Mint outlines show container candidates with scores.
The solid outline marks the container selected by Go, recorded as the
zero-based `result.selectedContainer` index even on an object miss.
Old recordings without a position or index use the first highest score
above 0.30. Amber outlines
show all object detections, including those outside the container. Only a
successful recorded point receives a crosshair. A failed endpoint retains
its candidates even when the runner discarded the drag.

### 定位測試 · locate-object

Open 定位測試 next to 歷史紀錄. The dialog takes a Journal step ID
(`jr_YYYYMMDD_HEX/turn/locate-object/ordinal`) from the selected trace or
the Step ID field. 載入原圖 loads that recorded PNG and the original object
request when available. Edit the JSON and choose 執行定位 to run local
SAM3 and Grounding DINO plus the runner's Go resolver on that frame.
DINO, SAM3 and crosshair checkboxes only change the overlay. Results stay
in the dialog, without modifying the journal or dispatching any input.

For command-line testing run `go run ./cmd/qwen4-inspector -locator-root "$PWD"`
from the trusted checkout after installing the managed locator environments
and local model caches. For a macOS app bundle, package
`tools/realtime_action/{__init__.py,locator.py}` under Contents/Resources
with the same directory structure and an empty tools/__init__.py before
signing. Anyone with the private URL can run local detection on a recorded
frame. One request runs at a time, with a two-minute timeout and worker
shutdown after 90 idle seconds. No image upload or arbitrary path is accepted.
