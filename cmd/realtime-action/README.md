# Run one Realtime Action episode

`realtime-action` is the Go Harness entry point for
[Realtime Action](../../docs/design/realtime-action.md).
Local Qwen4 Streaming is the default. A trusted launcher can configure
inference [per tool](#per-tool-inference). The episode document holds the
task, enabled locators, input grants and limits. WindowsAgent supplies
Windows frames and literal input. An independent [local device](device-protocol.md)
can supply frames and pointer input over a Unix socket.

A turn starts with four frames. Stability can wait or let the model
proceed on the fourth frame. The default `staged` mode runs Observe then
Decide. [Direct mode](#direct-mode) runs ACT once. Each pointer endpoint
uses the tool selected by the decision model on that same frame.
After input, the next turn needs fresh frames. A clean exit can mean
either **model completion or handoff**. [Check the outcome](#read-the-result)
against fresh evidence after exit.

## Prepare

1. Use the [guide authoring contract](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
   Keep the original goal separate from the guide. Authorization to write a
   guide does not grant access to a live desktop. Show the first guide
   and wait for explicit approval before starting a live episode.
2. For local inference, select the Qwen4 checkpoint and a private Strata profile with GPU vision.
   Build from the repository root with
   `go build -o .build/qwen4/realtime-action ./cmd/realtime-action`.
3. Save an immutable UTF-8 JSON document outside the checkout. Set
   `EPISODE` to its absolute path. This read-only example uses a test panel.

```json
{
  "task": {
    "goal": "Recognize the initial test panel without input.",
    "observePrompt": "Read the single word in the colored rectangle.\nInclude the rectangle color.",
    "guide": "Read only. If the word is START on a blue rectangle, DONE. Otherwise HANDOFF. Never click.",
    "condition": "The central rectangle is blue and reads START."
  },
  "scope": {},
  "limits": {
    "decisions": 6, "actions": 0, "seconds": 60, "maxAgeMs": 1700
  }
}
```

Only `task.goal`, `task.guide` and `task.condition` are required.
In staged mode include `task.observePrompt` for the JSON decision format used below.
This example grants no input unless launched with `--enable-input`.

```json
{"task":{"goal":"Open the menu","observePrompt":"Suggest how to open the menu, or identify evidence that it is open.","guide":"Open the menu if closed. Confirm the result.","condition":"The menu is visible."}}
```

### Per-stage task prompts

Each active stage can receive its own fixed, multiline text in the episode
`task`. These fields are separate from inference profiles in `tools`.
Omit unused fields. Empty, whitespace-only and null values are invalid.
Only the named stage receives the supplied text. The runtime keeps its
frame selection, built-in output instructions and input permissions.

```json
{
  "task": {
    "goal": "Move the blue tile to the matching slot.",
    "stabilityPrompt": "Watch the tile edges during sliding. Ignore the blinking clock.",
    "observePrompt": "Suggest a move from the blue tile to an open slot.\nInclude a landmark for each.",
    "decidePrompt": "Check the tile and slot shapes against the image before choosing a pair.",
    "locatePrompt": "Use the solid outline of the described object. Ignore its shadow.",
    "guide": "Drag the blue tile into the matching empty slot. Confirm the result on a new frame.",
    "condition": "The matching slot contains the blue tile."
  }
}
```

| Stage | What the model receives |
| --- | --- |
| Stability | Four ordered images, the full guide, optional `stabilityPrompt`, then the built-in readiness question. |
| Observe | The fourth image and `Goal: {goal}\n\n{observePrompt}`. Put the visual question and desired answer format here. Observe has no guide, condition, history or receipts in this mode. |
| Decide | The fourth image, enabled locator choices, goal, guide, condition, optional `decidePrompt`, retained history, feedback when available and the multiline Observe answer. |
| ACT | In direct mode, the fourth image, available actions and locators, goal, guide, condition, optional `actPrompt`, retained history and feedback. |
| Locate | The fourth image and one endpoint at a time. Decide or ACT supplies complete detector requests. Optional `locatePrompt` guides VLM coordinate requests. |

**In staged mode, omitting `observePrompt` changes two stages.** Observe uses the trimmed
first line of the guide as its question. Decide uses the [legacy command
grammar](#legacy-decisions) and supplies detector arguments inline. In that
mode only VLM coordinate requests use `locatePrompt`.

Use exact episode field names. Omit unused optional fields. The loader
rejects duplicate keys, unknown fields, nulls and blank prompts.

## Inference profiles

Keep inference settings in a separate private JSON file. Pass its path
with `--config`. At the top level explicit command-line options take precedence
over matching file fields, followed by built-in defaults. Use exact field names.
Each effective tool needs `api` and `model`. A file can supply just tool
profiles when each one resolves independently. No profile is needed for the existing
local flags. Changing the file affects the next launch only. The selected
`api` determines both request encoding and response parsing. The runner
never guesses a protocol from the model name, URL or a failed request.

See the [繁體中文參數表](inference-config.zh-Hant.md) for a comparison by
backend. The binary lists each JSON field, type, group, CLI flag, supported APIs and usage
without opening a profile, reading credentials or running an episode.

```sh
.build/qwen4/realtime-action --list-config
.build/qwen4/realtime-action --list-config --api qwen4 | jq -r '.[] | [.field,.flag,.usage] | @tsv'
```

| Setting | CLI | Meaning |
| --- | --- | --- |
| `mode` | `--mode` | Root only. `staged` (default) or `direct`. Independent of `reasoning.mode`. |
| `api` | `--api` | `qwen4` (default), `openai-realtime` (WebSocket), `openai-responses` (HTTPS), or `openai-chat-completions` (Chat Completions) |
| `model` | `--model` | Absolute local checkpoint directory or remote model ID |
| `reasoningEffort` | `--reasoning-effort` | Local Qwen4 accepts `off` (default) or `low`. Realtime and Responses require a value. Omit for Chat Completions to leave the provider default intact. |
| `width`, `height` | `--width`, `--height` | Base full frame, default 960 × 544. Local Qwen4 Stability defaults to 512 × 288. Input dispatch still uses native coordinates. |
| `strataProfile` | `--strata-profile` | Required local Qwen4 profile. Requires its `vision` block. |
| `imageDetail` | `--image-detail` | Remote image detail, `high` by default. All remote APIs allow `low`, `auto` and `high`. Responses also accepts `original` where supported. |
| `maxOutputTokens` | `--max-output-tokens` | Per-request output budget including reasoning, default 1500. Realtime accepts 1–4096. Qwen4 must fit the prompt and images in context. |
| `timeoutMs` | `--timeout-ms` | Positive per-request deadline in milliseconds. Defaults to 90000 remotely and the episode deadline locally. The episode deadline always applies. |
| `apiKeyEnv` | `--api-key-env` | Variable name only. The official endpoints default to `OPENAI_API_KEY`. |
| `envFile` | `--env-file` | Absolute path to a private env file. When specified, only that file supplies the named key. |
| `endpoint` | `--endpoint` | Optional full compatible `wss` or `https` URL including path. Omit credentials, query parameters and fragments. Use a dedicated key for custom endpoints. Chat Completions can also use a trusted private HTTP endpoint as described below. |
| `apiKeyFile` | `--api-key-file` | Chat Completions only. Absolute path to an existing single-line key file. Mutually exclusive with `apiKeyEnv` and `envFile`. |
| `expectedResponseModel` | `--expected-response-model` | Chat Completions only. Exact model ID the gateway must report when it resolves an alias. |
| `maxTokensField` | `--max-tokens-field` | Chat Completions only. Send the budget as `max_completion_tokens` (default) or `max_tokens`. |
| `tools` | `--tools` | JSON field patches per tool. Add `--replace-tools` to clear the file's tool table first. |

### Direct mode

Use a local Qwen4 base or reference a local profile for Stability and any
enabled VLM worker. Only `tools.act` can use a remote API in this mode.
ACT can also run locally. Each `READY` turn makes one ACT request.
Stability `WAIT` skips it. ACT uses JSON even when the episode has no
`observePrompt`. The runner omits Observe and Decide and their dedicated
guidance. Put any instructions they previously supplied into the shared
guide or `task.actPrompt` as appropriate.

```json
{
  "mode": "direct",
  "tools": {
    "stability": { "profile": "inference-qwen4.json", "reasoningEffort": "off", "width": 512, "height": 288 },
    "act": {
      "api": "openai-responses", "model": "gpt-6.1-terra",
      "reasoningEffort": "medium", "maxOutputTokens": 5120,
      "width": 1920, "height": 1080
    },
    "locate": { "profile": "inference-qwen4.json", "reasoningEffort": "off" }
  }
}
```

With no episode `locators` field, ACT can choose `point`, `locate-text` or
`locate-object`. An explicit list replaces these defaults. For example,
`"locators":["point","locate-vlm"]` allows either tool per endpoint.
ACT supplies normalized integers from 0 through 999 on each axis of
the full image. The origin is the top left. X increases rightward and Y
downward. Go maps each axis to `round(value × (nativeSize − 1) / 999)`.
No detector or model runs for a point. Both endpoints must be valid before
localization starts. The normal scope, motion, guard and receipt rules apply.

```json
{"action":"drag","target":{"tool":"point","x":119,"y":293},"destination":{"tool":"point","x":166,"y":293},"reason":"The tile and slot are visible."}
```

### Per-tool inference

Use flat fields or group them under `language`, `sampling` and `reasoning`
at the root, in a referenced profile or within a tool. The aliases
`reasoning.effort` and `reasoning.mode` correspond to `reasoningEffort` and
`reasoningMode`. Defining the same field twice in one layer is an error.
Set request dimensions on each tool.

Each inference tool can select a different API, model, image size, effort,
output budget, timeout and supported sampling options. Without `tools`, local Qwen4 uses a smaller
grid for Stability and the base settings for all other tools. For example, given a local Qwen4 profile
beside this file, use local Stability and two remote APIs for the other steps.

```json
{
  "api": "openai-responses",
  "model": "gpt-6.1-terra",
  "reasoningEffort": "low",
  "tools": {
    "stability": { "profile": "inference-qwen4.json", "width": 640, "height": 384, "maxOutputTokens": 128 },
    "observe": { "width": 1280, "height": 720, "imageDetail": "high" },
    "decide": { "api": "openai-realtime", "model": "gpt-realtime-2.1", "reasoningEffort": "medium" },
    "locate": { "width": 1536, "height": 864, "maxOutputTokens": 1024, "timeoutMs": 30000 }
  }
}
```

Each tool inherits the effective top level unless it selects a full
`profile` with its own defaults. Resolve relative profile paths beside the
main file. Referenced files cannot contain `tools` or root `mode`. Tool fields apply last
and replace whole values, including `logitBias`. Switching `api` keeps only
dimensions, output budget and timeout. Specify the new model and required
options together. Changing endpoints clears inherited credential sources.
Changing models or endpoints also clears the expected response alias.
The file's tool overrides apply after the root CLI options. A CLI tool
patch applies last. Selecting a new `profile` in that patch drops the
old tool's overrides. Use `--unset temperature,topP` at the root or
`null` within a tool to reset inherited request options to defaults.
API, model, endpoint, credential sources and Strata profile cannot be
cleared this way. An explicit numeric zero retains its own meaning.

Stability uses four ordered frames. The remaining steps resize the same
newest native frame independently and retain its coordinate basis. Only
`stability`, `observe`, `decide`, `act` and `locate` are valid tool keys. Remove
[retired settings](../../docs/design/realtime-action-tools-retired.md) before launching. Input operations such as MOVE and CLICK have no model request.
Check authorization for each remote destination. Workers start on first use.
Matching local model, grid and worker settings allow sharing when request
options differ. Distinct local models or grids can consume additional memory
until the episode ends.

### Local vision selection

The Strata GPU reader needs absolute `vision.exe`, `vision.mmproj` and
`vision.model` paths and `vision.gpu=true` in the Strata profile. Its token
limits must admit the requested grid. Older stripped profiles need that block
from the matching base profile. See the [migration notes](../../docs/design/custom-vision.md).
Check `runtime.vision` with `--check`. Failure never changes providers.

### Sampling and diagnostics

Set sampling fields at the root or per tool. An omitted Responses setting stays absent
on the wire. Some models reject explicit defaults or combinations with
[reasoning](https://developers.openai.com/api/docs/guides/reasoning#reasoning-effort).
The [Realtime response event](https://developers.openai.com/api/reference/resources/realtime/client-events#response.create)
accepts none of the fields in this table. Unsupported API fields fail preflight.

| Field | Qwen4 default and range | Responses where supported |
| --- | --- | --- |
| `temperature` | 1, nonnegative. Zero selects greedy decoding. | 0–2 |
| `topP` | 0.95, greater than 0 and at most 1 | 0–1 |
| `topK` | 20, integer 1–64 | unavailable |
| `minP` | 0, relative probability threshold 0–1 | unavailable |
| `seed` | Omitted or 0 gives fresh randomness. A positive uint64 seeds each request independently. | unavailable |
| `penaltyLastN` | 0 disables penalties. Set 1–4096 to count recent tokens. | unavailable |
| `presencePenalty`, `frequencyPenalty` | 0, additive penalties per seen token or per occurrence | unavailable |
| `repetitionPenalty` | 1, positive multiplier | unavailable |
| `logitBias` | Omitted. Map decimal token IDs to −100…100. −100 excludes a token. | unavailable |
| `topLogprobs` | Omitted disables logging. 0 records the chosen score, 1–20 adds top scores. | 0–20 |

Chat Completions shares the Responses ranges for `temperature`, `topP` and
`topLogprobs`. It also accepts `presencePenalty` and `frequencyPenalty`
from −2 to 2, `logitBias` from −100 to 100 for nonnegative model token IDs,
and `seed` from 0 to 2⁶³−1. Omitted options stay off the wire. An explicit
Chat seed of 0 is sent as 0. The provider determines its effect.

The optional `answer.logprobs.scores` array holds numeric log probabilities in
output order. Strata reports raw scores before sampling and includes the
stop token. Responses reports scores for output text only. No alternative
token text or IDs enter this trace. These values describe token selection,
not the probability of a correct GUI action.

Responses-only controls include `verbosity` (low/medium/high),
`reasoningMode` (standard/pro), `imageContextCompression` (auto/enabled/disabled)
and `serviceTier` (auto/default/flex/fast/priority/ultrafast). Setting a
tier or mode can change costs. `promptCacheMode` selects implicit or explicit
caching. This runner adds no explicit breakpoints, so explicit mode disables
implicit caching. `promptCacheTtl` sets the minimum lifetime (30m/12h).
`promptCacheRetention` is the legacy maximum retention policy (in_memory/24h).
All are omitted by default. See the [Responses reference](https://developers.openai.com/api/reference/resources/responses/methods/create).

### API examples

This [Realtime API](https://developers.openai.com/api/reference/resources/realtime/client-events#response.create)
profile uses the default `wss://api.openai.com/v1/realtime` endpoint.

```json
{
  "api": "openai-realtime",
  "model": "gpt-realtime-2.1",
  "reasoningEffort": "medium",
  "imageDetail": "high",
  "width": 960,
  "height": 544,
  "maxOutputTokens": 1500,
  "timeoutMs": 90000
}
```

For reasoning-capable Realtime models choose a supported level from
`minimal`, `low`, `medium`, `high` or `xhigh`. For non-reasoning models
such as `gpt-realtime-1.5`, use `off` to omit the reasoning parameter.
The client keeps one WebSocket and sends each request with explicit input,
`conversation: "none"`, text output and no tools. It waits for a matching
completed response. Partial text never authorizes an operation.

This [Responses API](https://developers.openai.com/api/reference/resources/responses/methods/create)
profile uses `https://api.openai.com/v1/responses` with `store: false`.

```json
{
  "api": "openai-responses",
  "model": "gpt-5.4",
  "reasoningEffort": "none",
  "imageDetail": "original"
}
```

Responses accepts a model-specific subset of `none`, `minimal`, `low`,
`medium`, `high`, `xhigh` and `max`. The server validates availability
and model-specific parameters.

### Turn errors

Once a turn has its four frames, an error during inference, parsing,
localization or input preflight discards the unsent proposal. This includes
disconnects, API rejections, per-request timeouts and truncated output.
The journal records the reason in `discard`. The next turn starts with four
fresh Stability frames. It keeps the same episode, tool settings, history
and receipts. No failed request or input is replayed. A discard does not
count as `WAIT`. Already parsed decisions still count toward the budget.

Repeated failures can keep producing new turns until STOP or an episode
limit applies. Invalid startup configuration, a lost feed, journal failure,
episode cancellation or expiry, and uncertain input delivery still stop
execution.

### Chat Completions gateways

For an OpenAI-compatible server use a separate local profile. This example
selects a custom endpoint with a dedicated environment variable. Replace
the example model IDs with the IDs from the gateway.

```json
{
  "api": "openai-chat-completions",
  "endpoint": "https://gateway.example/v1/chat/completions",
  "apiKeyEnv": "GATEWAY_API_KEY",
  "model": "provider/vision",
  "expectedResponseModel": "vision-release",
  "maxTokensField": "max_tokens",
  "maxOutputTokens": 8192
}
```

The runner sends a non-streaming request with a user message containing
ordered text and PNG image parts. A supplied system prompt precedes it. It accepts one finished assistant text choice with token usage.
A truncated reply, a refusal, a tool call or a model mismatch cannot reach
the decision parser. Only the final content is read. If the gateway supports
`reasoning_effort`, set `reasoningEffort` to `none`, `minimal`, `low`,
`medium`, `high` or `xhigh`. Omission sends no effort field.

Without `expectedResponseModel`, the returned ID must match the requested
model or its dated snapshot, pinned at the first reply. An explicit ID
requires an exact match, even on the first reply. Omit `endpoint` to use
`https://api.openai.com/v1/chat/completions`. A custom URL must include
the entire path and a dedicated credential source. Use HTTPS when possible.
Plain HTTP sends the key and screen contents unencrypted and is restricted
to literal private or loopback IPs and `localhost`. These HTTP connections
bypass environment proxies. Redirects are rejected.

Only select remote inference for screens and tasks authorized for that
provider. Even a read-only episode sends screenshots, instructions and
decision context outside the Harness and may incur charges. The local
launcher reads the selected key from the environment, a literal `NAME=value`
assignment in an env file, or the dedicated Chat key file. It never executes a file. Keep keys out of
the repository, command arguments, episode JSON and profile JSON.

```sh
.build/qwen4/realtime-action --check --episode "$EPISODE" --config "$INFERENCE_CONFIG"
.build/qwen4/realtime-action --check-all --episode "$EPISODE" --config "$INFERENCE_CONFIG"
```

Use the same profile when attaching. Checks read no API key and make no
provider request. With or without `--episode`, the default active tools are
`stability`, `observe` and `decide`. Direct mode uses `stability` and `act`.
An episode enabling `locate-vlm` adds
`locate`. See `.configuration.activeTools`. The live launcher and `--check`
resolve active tools. `--check-all` also validates declared inactive tool
profiles, the declared base and superseded file settings. It leaves the active
set unchanged. Omit `--episode` to check inference settings alone.
Both reject unknown fields and retired tool names. Inspect
`.configuration.fields["tools.observe"]` for field values, sources and
explicit resets. In offline checks, configuration failures emit a `rejected` event with
an error and exit nonzero. In the check and manifest, `runtimeSource`
identifies the tool supplying `runtime` and `maxTokens`, either `decide` or `act`.
`tools` lists effective settings for each active tool. The journal
includes the selected `runtime` in `inference.start` and the returned model ID in
`answer.resolvedModel` for API calls. Provider credentials and URLs are
excluded from those records. Keep the profile outside the episode JSON
so that a supplied task cannot select a network destination.

## Check and attach

Check the document and inference settings without opening a network
connection, starting a worker or issuing input.

```sh
.build/qwen4/realtime-action --check --episode "$EPISODE" \
  --model "$QWEN4_TEST_MODEL" \
  --strata-profile "$QWEN4_TEST_PROFILE"
```

Each turn starts with **Stability**. Go gathers four fresh captures on the
same binding with increasing sequence numbers. The selected model receives all four
full-screen images in one request, oldest first. It decides whether the
layout is settled enough to act on. A binding change discards the window.

The prompt has two layers. The internal instructions explain how to compare
the frames and restrict the answer to `READY` or `WAIT`. The external layer
includes the same complete `task.guide` sent to Decide or ACT, with line breaks intact.
Use `task.stabilityPrompt` for additional cues about motion and transitions. Stability uses those details to assess motion. It leaves the
reading question and action selection to later stages. It receives no
execution history, receipts or pixel measurements.

- `WAIT` ends this turn immediately. It spends one decision and no input.
  It skips all later inference, preflight, dispatch and receipt.
  The next turn starts with fresh captures after the wait barrier.
- `READY` continues to the selected mode and any requested locators with only
  the fourth image pinned. Only the decision counts toward the decision budget.
- Any other answer discards the turn without issuing input.

The producer continues updating the latest slot during prefill and decoding.
After delivery all four captures must begin after the receipt. The journal
stores the four ordered references in `turn.stabilityFrames` and each
distinct image under `pixels/`. Identical pixels can have different sequences.

### Independent local device

Use `--device-socket /absolute/private/path` instead of `--pull-config`,
`--run-id` and `--origin`. These modes are mutually exclusive. The device
must already be listening for a live run. The same binary, `--config`,
`--episode`, journal options and `--enable-input` apply. An offline
`--check` reports the requested protocol versions without connecting.
See the [wire contract](device-protocol.md) and the
[standalone Arc example](../../tools/realtime_action/arc_bridge/README.md).
The default local-device grant covers only negotiated operations. Explicit
unsupported scopes fail before inference or input. Local input requires
`input-action-v2` at both ends. Go uses the same motion curves as the
Windows driver and sends the complete timed approach, button delays and
any held drag path. The device supplies the cursor origin and plays the
gesture. A device can also advertise Unicode TEXT and the specific PRESS
keys it supports. These use a fresh guard and a receipt without cursor
sampling or localization. Read-only attachment still uses `frame-stream-v1`.

### Windows Evidence

For live Windows operation, identify the foreground from a fresh WindowsAgent
capture. Use the same signed-in PC for the trusted WindowsAgent origin and
the [Evidence pull v1 recording](../../docs/design/evidence-pull-transport.md).
The origin has no path or trailing slash. Direct input and inventory use
the existing trusted private WindowsAgent network boundary. Only the
[reader profile](../../cmd/qwen4-runtime/README.md#evidence-mode)
carries the Evidence mutual TLS configuration. Keep the origin, credentials,
profile, run ID and all output private. `EPISODE_OUT` must name an unused
absolute symlink path under an existing directory outside a Git checkout.

```sh
.build/qwen4/realtime-action --episode "$EPISODE" --out "$EPISODE_OUT" \
  --model "$QWEN4_TEST_MODEL" \
  --strata-profile "$QWEN4_TEST_PROFILE" \
  --origin "$WINDOWS_AGENT_HTTP_ORIGIN" --pull-config "$PRIVATE_READER_PROFILE" \
  --run-id "$EVIDENCE_RUN_ID" --fps 15
```

The recording owner supplies a running Evidence recording. In reverse
mode, wait for the JSON line `event=listening` before the authorized Windows
owner makes the local connect request. In dial mode the Harness connects.
The episode owns only its reader lease. Requested rates are 1–30 fps,
independent of the 1 Hz event tap. Samples can be replaced before use.
Neither configuration nor requested fps guarantees inference throughput.
Local Qwen4 Stability defaults to 512×288 per frame (576 visual tokens
across four images). Other stages retain the base grid, normally 960×544.
Guards, saved evidence and input coordinates use the full native primary display.
Set `tools.stability.width` and `tools.stability.height` to override this grid.
For example, to share the default Observe worker, use:

```json
{ "tools": { "stability": { "width": 960, "height": 544 } } }
```

Different grids start separate workers. The first request on another grid
encodes the pinned native frame at that grid's own resolution.

### Repeated frames

Local Qwen4 episodes enable
[exact image reuse](../../cmd/qwen4-runtime/README.md#prefix-reuse-and-interruption)
by default. Use `--reuse-identical=false` to disable it. Remote and mixed
profiles keep reuse off and reject explicit enablement. Both the check
result and `manifest.json` report `reuseIdentical`. The Stability request on a
matching fourth frame records `reusedImageSequence` in `events.jsonl`.
Within a window, frames with identical digests and native bytes share
one vision encode. Stability still receives four ordered image records
and reuses no language prefix. Observe uses the fourth frame's resident
features when it shares Stability's worker.
This option never reuses a previous answer or bypasses a capture barrier.
The full native image must match even inside a decorative motion region.

## Pointer targets

The optional top-level **episode** field `"locators":["locate-text","locate-object"]`
lists enabled tools. This is the staged default. Direct mode adds `point`
when the list is omitted. The decision model sees only enabled
tools. An empty list, unknown names and duplicates are invalid. To opt in
to the VLM, append `"locate-vlm"`. Its model and provider follow the
inference profile's `tools.locate` settings, inheriting the base profile
(local Qwen4 by default). A profile alone does not enable it. Normal checks
skip the disabled VLM profile. Full configuration checks still validate it.

The decision model sees selection guidance for each enabled locator. A button identified
by its printed label, including a single letter or digit, uses the exact
visible text with `locate-text`. Use `locate-object` for an item recognizable
by its appearance with the label hidden. Use `locate-vlm` when identifying
the target requires scene context or complex spatial relationships.
If localization fails and no input was sent, the model reassesses the target
and tool on the next frame. Go never switches locators automatically.

### JSON decisions

ACT always returns one JSON object. Decide does so with `task.observePrompt`. A drag can
use different locators for its two endpoints.

```json
{
  "action": "drag",
  "target": {"tool":"locate-object","object":"red jewel","container":"grid","position":"left","relation":"LEFT@1, BOTTOM@2"},
  "destination": {"tool":"locate-text","text":"Settings","roi":[2,4]},
  "reason": "The jewel and Settings label are both visible."
}
```

Each endpoint is a complete request for an enabled locator. Use `object`
and a nonempty `container` for objects, or `text` and a valid `roi` for labels.
When enabled, `locate-vlm` takes a natural-language `target` string.
The optional `reason` explains the choice.

| Action | Fields besides `action` and `reason` |
| --- | --- |
| `click`, `right` | `target`, optional ordered `modifierKeys` array |
| `move` | `target` |
| `drag` | `target` and `destination` |
| `press`, `chord`, `hold` | `keys` array of Windows key names, plus `holdMs` for `hold` only |
| `text` | Literal `text` string |
| `wait`, `done`, `handoff` | None |

Go validates both endpoints before running either detector. It passes the
arguments directly to the selected tools. Only VLM endpoints need an
additional language model call for coordinates.

### Legacy decisions

Without `observePrompt`, Decide supplies locator arguments inline.

```text
CLICK {"tool":"locate-text","text":"Settings","roi":[2,4]}
MOVE {"tool":"locate-object","object":"blue gem","container":"panel","position":"left","relation":"LEFT@1, BOTTOM@2"}
DRAG {"tool":"locate-object","object":"red tile","container":"panel","position":"left"} | {"tool":"locate-text","text":"Archive","roi":[6,2]}
RIGHT {"tool":"locate-vlm","target":"small red icon below the title"}
```

The last command requires adding `locate-vlm` to the default list. The VLM-only list
`["locate-vlm"]` also supports legacy plain descriptions.

### Locator arguments and coordinates

- `locate-text` requires a `roi` on a coarse **8×8** screen grid. Columns and rows start at 1
  in the top left. These indices never supply dispatch coordinates.
- Text needs an exact label.
  For `[column,row]`, Go pads by one eighth
  of a cell on each edge. The pinned PP-OCRv6 small CPU reader checks
  confidence, uniqueness and clipping, expanding on misses on the same frame.
- An object request names the `object` and its required `container`.
  SAM 3 searches for the object. Grounding DINO Tiny locates the container. The two detectors receive
  the same full pinned image through separate workers.
  For a literal suffix such as `with blue center` (also `centre`, optional
  article), the SAM worker checks the central half-width and half-height
  of each box on the pinned image. More than half its pixels must match
  the named hue (red, yellow, green, cyan, blue or magenta, within 30°
  exclusive, saturation and value each at least 20%). The journal records
  `centerColor` and nonempty `colorRejected` alongside unchanged scores for
  retained boxes. No survivors yields the usual object miss. Other phrases
  use SAM scores alone.
  Use one shape noun for `container` and the container center's full-frame
  `position` from the following three rows.

  ```text
  top left     top     top right
  left         center  right
  bottom left  bottom  bottom right
  ```

  Object requests ignore legacy `roi` fields. Go ranks boxes scoring above
  0.30 by normalized center distance to the position anchor (25%, 50% or
  75% on each axis). Higher confidence breaks ties and remains the selection
  rule for legacy requests without `position`. Go keeps objects whose
  centers lie inside it. Missing containers return `CONTAINER_NOT_FOUND`
  and no matching objects return `OBJECT_NOT_FOUND`. Go chooses the
  highest remaining object score above 0.30 unless the request
  specifies one or two perpendicular directions. Use `@1` for the primary
  direction and `@2` for the tie-break. For example, `"LEFT@1, BOTTOM@2"`
  selects the bottom item in the leftmost column, even if the two entries
  are written in reverse order. `"BOTTOM@1, LEFT@2"` selects the leftmost
  item in the bottom row. A single direction uses `"RIGHT@1"`, for example.
  Equal priorities such as `"TOP@1, RIGHT@1"` and `"RIGHT@2, TOP@2"`
  select the object center nearest the top-right corner by Euclidean distance
  after normalizing each axis by the selected container's width and height.
  Higher confidence breaks distance ties. Untagged legacy arrays retain list
  order. For ordered directions Go groups
  the first extreme within half the median object extent, then applies the
  tie-break. Go returns the native box center.
- Local detectors run lazily over private pipes. Start in the checkout or
  pass `--locator-root` with its absolute path. From the checkout root on
  Apple Silicon, run `go run ./tools/realtime_action/locators` with uv
  installed. This creates or syncs three private CPython 3.12.11 environments
  using the [pinned dependencies](../../tools/realtime_action/locators).
  The runner uses `Tools/realtime-action/cache/locators/{ocr,sam,dino}/bin/python`
  under the Harness state root. Re-run setup after lock changes or cache removal.
  Setup accepts `--hf-home /absolute/cache/home` to remember an existing
  Hugging Face home in each vision environment's private `hf-home` file.
  An explicit runtime `HF_HOME` takes precedence.
- `--ocr-python`, `--sam-python` and `--dino-python` override the corresponding
  environment. Missing managed interpreters fail at first use. The runner
  never installs packages or selects a global interpreter automatically.
  Use `--ppocr-bundle` for pinned OCR files (default
  `~/.cache/windowsagent/realtime`). Set `--sam-model` to a local BF16 snapshot
  or install the pinned mlx-community/sam3-bf16 snapshot in the local HF cache.
- Use `--dino-model` with a local Grounding DINO Tiny snapshot. By default
  the worker looks up `IDEA-Research/grounding-dino-tiny` revision
  `a2bb814dd30d776dcf7e30523b00659f4f141c71` in the local HF cache.
  It runs FP32 on Apple MPS with CPU fallback disabled. The journal records
  `model` for the object and `containerModel` for the container.
  No model downloads occur. Offline profile checks
  do not load detector dependencies.
- Domain misses discard the proposal and pass the error to the next
  decision. A broken worker is released. The next request for that tool
  starts it with the same settings. The turn journal records endpoint requests, viewport
  attempts, candidates, points, timing and failures under `locations`.

For `locate-vlm`, the worker receives the pinned image, one description
and any `task.locatePrompt`. The model returns
`X,Y` from 0 to 999 inclusive, left to right and top to bottom. If the model
adds an explanation, Locate accepts a single coordinate pair at the end
of the final paragraph, including parenthesized or Markdown-formatted
answers. Multiple pairs in that paragraph are ambiguous and rejected.
Go maps each axis with `round((size - 1) * value / 999)`. For a drag it locates the
source and destination separately before sending one input. A direct
coordinate command or an invalid location discards the proposal.

History retains the reading, target descriptions and delivery status.
The journal retains each location answer and the native endpoints.
Explicit region bounds use the same 0–999 scale in the prompt.
`HANDOFF` may include a brief reason.

## Explicit input authorization

The episode follows the visible primary screen across applications. No
process list is required. A foreground transition revokes the old proposal,
including on A → B → A. The model sees the new screen and decides again with
the same guide, delivered input history and remaining budgets. Each input
is still bound to the foreground observed for that decision.

Old documents containing `scope.foregrounds` fail strict decoding. Review
the screen-wide scope and remove that field before using them. New display geometry does not interrupt observation.
Explicit rectangles still refer to physical pixels within the current frame.

Use the same input flag for preflight and execution. The launcher checks
the flag, scope and action budget together.

| Mode | `scope` | `limits.actions` |
| --- | --- | --- |
| Default read-only | Omitted or empty | Omitted or zero |
| `--enable-input` | Omitted for desktop access, or specify permitted operations | Omitted for no action quota, or a positive integer |

**On Windows, `--enable-input` with no scope grants all direct keyboard
and pointer operations across the visible desktop.** An explicit empty
scope or zero action budget conflicts with this flag. The guide cannot
enforce input restrictions. Use a narrower grant where appropriate.
Live Windows input also requires `--origin`.

For an explicit scope, list each allowed input in `operations`.
A pointer grant requires exactly one of `region` and
`"fullScreen": true`. A keyboard grant requires `keyboard`. Keyboard-only
episodes omit pointer bounds. An isolated test panel could use this mixed
scope with `--enable-input` and a positive action budget. Replace the
read-only example’s `limits.actions: 0` as well as its `scope`.

```json
{
  "operations": ["CLICK", "RIGHT", "MOVE", "DRAG", "PRESS", "CHORD", "HOLD", "TEXT"],
  "region": {"left": 740, "top": 512, "right": 1820, "bottom": 928},
  "modifiedClicks": [
    {"button": "LEFT", "keys": []},
    {"button": "RIGHT", "keys": []},
    {"button": "LEFT", "keys": ["Key_LeftShift"]},
    {"button": "RIGHT", "keys": ["Key_LeftControl", "Key_LeftShift"]}
  ],
  "keyboard": {
    "keys": ["Key_7", "Key_9", "Key_Backspace"],
    "chords": [["Key_LeftShift", "Key_A"]],
    "holds": [{"keys": ["Key_W"], "maxMs": 800}],
    "maxTextChars": 16
  }
}
```

Legacy tasks use one command per decision. The following examples illustrate the scope.

| Model reply | Authorized effect |
| --- | --- |
| `CLICK {"tool":"locate-text","text":"Start","roi":[1,8]}` or `RIGHT {"tool":"locate-object","object":"selected row","container":"list","position":"center"}` | Locate a target and click it within the pointer grant |
| `MOVE {"tool":"locate-object","object":"blue tile"}` | Move the pointer without pressing a button |
| `DRAG {"tool":"locate-object","object":"blue tile"} \| {"tool":"locate-object","object":"empty slot"}` | Locate both endpoints and drag once with the left button |
| `CLICK Key_LeftShift {"tool":"locate-object","object":"selected item"}` | Locate the item and hold the named key through one left click |
| `RIGHT Key_LeftControl+Key_LeftShift {"tool":"locate-object","object":"selected item"}` | Hold both keys in order through one right click, then release them in reverse |
| `PRESS Key_Backspace` | Tap one named key for 60 ms |
| `CHORD Key_LeftShift Key_A` | Press the exact ordered combination for 60 ms, release in reverse |
| `HOLD 500 Key_W` | Hold the specified keys for the requested integer milliseconds |
| `TEXT "Hello 世界"` | Type 1–256 Unicode characters as a JSON string, including escaped tabs and line breaks, excluding NUL |
| `WAIT`, `DONE`, `HANDOFF` | Take a new observation, claim completion, or hand off |

- Decide receives retained history and delivery status. A receipt confirms delivery only.
- In an explicit scope grant each input operation separately. A single key grants no chords or holds.
  Use exact [Windows key names](../../docs/design/windows-action-runtime.md#direct-keyboard-operations).
  A chord contains 2–8 distinct virtual keys. A hold contains 1–8 and has
  its own `maxMs` from 1 to 30000. Order matters. To allow
  `HOLD 800 Key_LeftShift Key_W`, add
  `{"keys":["Key_LeftShift","Key_W"],"maxMs":800}` to `holds`.
  The model cannot hold a key across decisions. The host owns release.
- `MOVE`, `CLICK`, `RIGHT` (including modified clicks) and travel to a `DRAG`
  source share a critically damped approach from the current Windows cursor.
  Short reaches use 6 Hz and long reaches approach 2.85 Hz. At 1920×1080
  an 80 px reach takes about 178 ms and 600 px about 228 ms. An already
  aligned cursor skips travel. The approach stays within one invocation.
  The existing 40 ms pre-press wait and 60 ms click hold are unchanged.
  This requires a Windows runtime supporting `springMove`. Older agents
  reject these requests.
- `MOVE <target>` requires its own grant in an explicit scope. It costs one
  input. Windows reports the cursor position and released buttons through
  `setcursorpos`. Only the next image shows whether a tooltip cleared.
  No automatic pointer movement follows a drag.
- `DRAG <source> | <destination>` names both targets in one decision.
  An explicit scope must grant `DRAG` and cover both points. The host holds
  the left button along a straight path. By default a critically damped
  spring accelerates and slows the cursor without overshoot. Travel takes
  about 206–516 ms depending on distance relative to the display diagonal.
  At 1920×1080, 80 px takes 246 ms and 600 px takes 333 ms.
  This requires a Windows runtime supporting `springDrag`. Older agents
  reject the request. Set `"dragDurationMs": 1500` next to `task` to
  explicitly select constant-speed travel for every drag (32–2000 ms).
  With drag enabled, `--check` reports `springDrag: true` or the explicit
  duration. Each call and receipt carries the resolved `durationMs`.
  A drag consumes one action, including when
  the endpoints coincide. Windows verifies button release and final cursor
  position. Verify the actual drop on a new frame.
- `CLICK` (LEFT) and `RIGHT` (RIGHT) accept optional ordered modifier keys
  in `modifierKeys`. Use 1–8 distinct physical Control, Shift, Alt or Win keys.
  In legacy commands join them with `+` before the target. The desktop scope allows the model to choose the combination.
  In an explicit scope, a button without entries in `modifiedClicks` allows
  only plain clicks. Entries restrict that button to the listed combinations.
  Include `"keys": []` to also allow plain clicks. The corresponding operation
  must be enabled. One click consumes one action and grants no standalone keys.
- One episode can allow several combinations. The list defines which
  combinations are legal. `limits.actions` counts inputs across all
  operations. Each complete modified click uses one action, including
  key and button release. The pointer bounds apply to each target.
- Resolve any local bindings once in the Harness before writing the
  guide. Put the same final `Key_*` names in the guide and grant.
  The model selects a literal combination. Windows sends those exact keys.
  Keep mapping instructions and logical aliases out of the episode.
  [Panel cases](testdata/keyboard/modified-clicks.json) assume a standard layout.
- Physical keys follow the PC's layout and remapping. `TEXT` requests
  Unicode injection directly. A game using raw keyboard input may ignore
  it. The Harness never substitutes physical keys for text or vice versa.
  Authorize text only when the intended field and focus can be verified.
  Set `maxTextChars` to 1–256 Unicode scalars. Escape tabs and line breaks in JSON.
  NUL and unpaired surrogate escapes are rejected. A truncated reply is never dispatched.
- `limits` is optional. Omitting `decisions` or `seconds`, or setting either
  to zero, disables that quota. An omitted `actions` follows the input flag
  as shown above.
  A deadline includes model startup and decisions. Without a deadline or decision
  quota the episode may run until stopped, including on repeated bad replies.
  Use `maxAgeMs` of 1–5000 ms. Zero or omission selects 5000 ms.
  The legacy `repeat` field is ignored. A new model decision may repeat an
  input. A parsed decision counts even if vetoed. An unparsed reply does not.
  The final decision may send input but cannot establish success by itself.
- Both pointer and keyboard operations use one fresh pre-dispatch frame.
  Direct inputs use the foreground identity and need no Rule catalog.
  A held mouse button blocks that proposal and returns control to the model.
  The `guard` and `input.sending` events record `changes` relative to the
  pinned observation. They include `digestChanged`, `global`, `tile` and,
  when applicable, `target` and `destination`. Pixel differences never veto
  a command. STOP and binding revocation remain active. Legacy `motionRegion` is ignored.
  Explicit bounds exclude right and bottom edges. Never enter credentials or secrets.
  Keyboard input has no target pixel check. The foreground binding cannot
  guarantee focus within the application. A 60 ms click uses
  `windows/direct-pointer-input` after a cursor and released-button check.
  A [modified click](../../docs/design/windows-action-runtime.md#modified-clicks)
  is one action with one invocation and receipt. It requires ordered scan
  code evidence, released keys and an observed button and cursor state.
  Keyboard operations skip localization and the cursor check. They use
  `windows/direct-key-input` with `windows-key-action-v1`. Only a validated
  `COMPLETED` receipt ends the flight. Any ambiguity stops the episode
  without repeating the request. A receipt is never evidence of progress.
- To stop, create `STOP` in the output directory or interrupt the process.
  For a running invocation the adapter requests a stop and checks for a
  terminal state. Cancellation cannot undo delivered input. A key release
  error or missing terminal status requires investigation. Keep the private trace and
  resolve any uncertain outcome by fresh read-only observation.

## Journal retention

Every Go `NewJournal` allocates one private directory under
`${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/Core/data/realtime-journals/YYYY/MM/DD/jr_YYYYMMDD_<random-hex>/`
using UTC. The date is followed by 128 random bits. This includes tests,
synthetic producers, cancelled runs and interrupted writes. The journal
writes directly there before any viewer connects. No expiry is applied.
Keep the state root persistent, outside Git and shared with the Inspector.
If a task sets XDG_STATE_HOME inside an existing WindowsAgent owner’s
`tmp/` workspace, Journal storage and heartbeat use the enclosing
WindowsAgent root. A separate, unrelated XDG state root remains independent.

`--out` must be an unused path in an existing private directory. It becomes
a directory symlink to this store. The filesystem must support symlink
creation. Reading the files and creating `STOP` through that path still work.
Deleting the link or its parent leaves the journal intact. Deleting files
*through* the link deletes the originals. Retain the journal ID for later use.

### Task identity and continuation

Pass the same option to `--check` and execution. Astra supplies a concise
single-line `--task-name "整理倉庫珠寶"` on the first episode. Without either
option, older callers still get the output directory name. Each new task
uses its first journal ID as `taskId`. Preflight allocates nothing, so the
new ID is empty until launch. The listening and result events include
`journalId` and `journalTask`. Naming never changes prompts or guide hashes.

For each continuation pass only `--parent-journal "$PREVIOUS_JOURNAL_ID"`
and a fresh output path. Use the immediate predecessor after process exit.
The same private store must contain its closed journal and assessment.
The runner inherits the name and task ID, records `parentJournalId`, and
copies the previous assessment end into `continuationReason`. Along that
chain `episodeIndex` starts at 1 and advances every episode. `handoffRound`
starts at 0 and advances only after `handoff`. A legacy parent starts a
chain at its own ID. Missing or invalid links fail with `REALTIME_JOURNAL_TASK`.
Astra checks the goal, authorization and remaining budget before continuing.

`journal.json` identifies the producer, display name, creation time and ID.
A successful close adds the UTC close time independently of the assessment.
A missing close time alone cannot establish liveness. A crash before the
manifest or assessment leaves partial evidence. The Inspector reads complete
event lines and displays the available evidence. Older directories remain
readable in place.

## Read the result

`manifest.json` identifies the configuration, model and guide digest.
`events.jsonl` records bindings, frame references, model answers, guards,
invocation snapshots and receipts. `pixels/` holds lossless, unmarked PNGs
keyed by the native BGRX digest. A `TEXT` decision and its receipts record
the character count. The guide, model readings and images can still expose
typed content. Keep all artifacts private.

A Stability wait skips the decision model. On a ready turn, Decide or ACT can return
`done` (`end=model_done`) or `handoff` (`end=handoff`). Both end the loop
without another frame or verification request. Both allow exit status 0
with `accepted=false`. Inspect the final stdout `result` event and
`assessment.json`. Other end states or runtime errors exit nonzero.
The Harness checks the original goal against a fresh screen and the
execution record after exit. The recording owner manages the PC recording.

### Drag diagnostics

Match the `submission` invocation ID to `input.result` or `input.stopped`.
The submission's `call.frame` and `call.guard` identify the decision and
pre-dispatch images. Compare those with the first subsequent observation
and a fresh capture after exit. The Windows and Harness clocks may differ.

```sh
jq -c 'select((.event=="input.result" or .event=="input.stopped") and .data.diagnostics.drag != null)
  | .data | {invocationId,state,errorCode,drag:.diagnostics.drag}' "$EPISODE_OUT/events.jsonl"
```

Read `steps` in order. `startUs` and `endUs` are monotonic microseconds
from Windows UTC `startedAt`. Moves before `leftDown` approach the source
(zero when already there). Moves after `leftDown` trace the held drag. Compare each
`target` with the subsequent `afterMove.observed`. `ok` describes only
the individual API call. Check `afterDown`, `beforeRelease`, `leftUp`
and `afterRelease` separately. Subtract the last successful held move's
`endUs` from `leftUp.startUs` to measure the interval before release.
Verify the position in the samples before inferring dwell at the endpoint.
An early release can be cleanup after a failure or cancellation.

The ordinary `sample` entries are required by the gesture. Extra diagnostic
reads take time, may fail independently and never authorize another input.
Cursor and button reads are sequential. A released Windows button cannot
prove that the game dropped an item. Missing traces (including older builds),
empty steps and failed samples provide no evidence of the missing state.
Both WindowsAgent and the Go Harness need builds that carry diagnostics.

### Token usage

Local Qwen4 Decide automatically reuses the task and growing history across frames.
The check result and manifest report `decisionLayout`,
`conversationCacheSlots` and `conversationCacheMiB` under `runtime`.
This is independent of `--reuse-identical`.

In each branch's `answer`, `promptTokens` measures the full context and
`promptTokens - reusedTokens` measures fresh prefill. Compare `prefillMs`
separately. Decide also reports `textCheckpointTokens`, the reusable cut
requested for future turns. A cold call can have a nonzero checkpoint
and zero tokens reused. A changed prefix or eviction can cause a miss.

Local Qwen4 defaults to `off`. A profile or tool can opt into `low`.
Each request defaults to 1500 generated tokens, including reasoning.
The prompt and image are separate. The check output and manifest report
the resolved settings for each tool. The answer's `reasoningTokens` count
is part of `generatedTokens`. The runtime omits reasoning text and scores.
Reaching the limit without a complete
answer records `QWEN4_OUTPUT_LIMIT` and discards the current turn.
Partial commands cannot reach dispatch.

The existing `tokenBudget` and `tokenBudgetByStage` keys report request
and truncation counts. Turn records keep the prompt, stage, elapsed time,
truncation flag and generated token count when available. Only historical
records contain the adaptive limit fields.

```sh
jq '{tokenBudget,tokenBudgetByStage}' "$EPISODE_OUT/assessment.json"
jq -c 'select(.event=="turn") | .data.turn | .id as $id | .tokenBudgets[]? | select(.truncated) | {id:$id,stage,generatedTokens,elapsedMs}' "$EPISODE_OUT/events.jsonl"
```

## Offline prompt and reply checks

Run from the repository root. Preview reads the **inner task** from stdin.
For Decide, add the Observe answer as `reading`. The preview uses desktop
scope and has no live history, device connection or dispatcher. Pass
`--locators` separately to match a nondefault episode list.

```sh
jq '.task' "$EPISODE" | go run ./cmd/realtime-action-preview --stage stability
jq '.task' "$EPISODE" | go run ./cmd/realtime-action-preview --stage act
printf '%s' '{"action":"move","target":{"tool":"point","x":500,"y":500}}' |
  go run ./cmd/realtime-action-preview --stage act --reply
jq '.task' "$EPISODE" | go run ./cmd/realtime-action-preview --stage observe
jq '.task + {reading:"Blue rectangle labeled START"}' "$EPISODE" |
  go run ./cmd/realtime-action-preview --stage decide
printf '%s' '{"action":"done","reason":"Blue START is visible."}' |
  go run ./cmd/realtime-action-preview --reply
```

For Locate, pass one endpoint per call. The first command validates and prints
the detector request. The second renders VLM coordinate instructions.

```sh
jq '.task + {target:{tool:"locate-text",text:"Archive",roi:[6,2]}}' "$EPISODE" |
  go run ./cmd/realtime-action-preview --stage locate
printf '%s' '{"target":{"tool":"locate-vlm","target":"small red icon"}}' |
  go run ./cmd/realtime-action-preview --stage locate --locators locate-vlm
```

With `observePrompt`, a string target works in Locate preview only when a
single enabled tool makes the choice unambiguous. A bare string target
without `observePrompt` previews VLM coordinates. These shortcuts apply
only to preview. `--stage act --reply` requires JSON. Decide preview recognizes both JSON and legacy commands by
syntax. Live Decide chooses its parser from `task.observePrompt`.
Preview-only `--debug-done` requires a JSON `reason` or a reason on the
legacy `DONE` line. Parsing a reply does not check live input permission.

## Offline still-pair regression

With the private worker configuration above, set `QWEN4_STILL_DIR` to a
private folder containing two distinct opaque 2560×1440 PNG or JPEG
files named `first` and `second` and a `task.json` with just `goal`,
`guide` and `condition`. Choose an independently visible condition true
in both pictures. The fixture replaces the first still during inference,
checks the four Stability inputs and the shared final frame for Observe and Decide,
and provides only a loopback catalog. No Windows host is involved.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -run '^TestNativeReadOnlyStillPair$' ./internal/evidencehttp
```

The current test expects one Stability, Observe and Decide request each,
`end=model_done`, zero inputs and `accepted=false`.

### Historical still-pair results

The results below predate the current staged loop.
On 2027-01-01 the same two archived game HUD captures and short read-only
guide exhausted one decision with one discard on the old loop at
`0111fad4`. The revised loop reached `DONE` and independent `YES` in
four runs with zero inputs.
An earlier, longer reading prompt hit the output limit and was excluded
from both sides of the comparison. These repeats exercise a single pair.
They do not measure click accuracy or live gameplay success.

## Signed-in Windows acceptance

**Historical trials.** The following sections document the earlier
verification loop. Their fresh proofs, acceptance flags and process
bindings are historical measurements. See [Read the result](#read-the-result)
for the current exit contract.

On 2026-12-31 the M2 Ultra Harness used the UD-IQ4_XS profile with MTP4
and a 960×544 visual input. A temporary `wgc-evidence-video-v1` recorder in
Windows session 1 delivered 2560×1440 HDR observations over reverse mutual
TLS at a requested 15 fps. The recording and event tap each ran at 1 Hz.
The foreground was an isolated PowerShell WinForms panel, unmatched by a
Rule and pinned by PID and path. The installed WindowsAgent supplied
`windows/direct-pointer-input` with `windows-pointer-action-v1`.

| Trial | Model decisions | Fresh verdict | Accepted | Total with startup |
| --- | --- | --- | --- | --- |
| Read-only, require blue START | DONE | YES | Yes | 7.48 s |
| Read-only, require green PASS | DONE | NO | No | 7.49 s |
| Interactive, require green PASS, initial submission order | CLICK, RIGHT, DONE | YES | Yes | 11.53 s |
| Read blue START twice, exact reuse enabled | WAIT, DONE | YES | Yes | 7.49 s |
| Interactive, require green PASS, current submission order | CLICK, RIGHT, DONE | YES | Yes | 10.61 s |

In the first interactive trial the selected frames were 5, 48 and 87. Both
`sendinput-pointer` invocations completed, each with a separate cursor
preflight and a post-receipt barrier. The form recorded exactly Left,
Right and green PASS. Frame 116 was independently encoded and read with
zero reused tokens. The feed delivered 97 observations without a gap.
Closing the episode released the reader. No installed runtime or Rule
was replaced. This is a panel test, with no claim about game task success.

In the repeated-read trial the model read frame 6, chose `WAIT`, then read frame
43 with the same native digest. That second reading took 139 ms with
528 reused tokens. Proof on frame 52 used zero. The feed delivered 41
observations with no gaps or input. A second launch failed the test
fixture's window-title check before model startup. Another setup attempt
before the final interactive trial stopped at the same check. Neither
issued input. Both are excluded from the table.

The last run [submitted the current request before encoding](../../cmd/qwen4-runtime/README.md#submitting-the-current-frame).
It used the same guide, region and two-action budget with exact reuse off.
The fixture reported its own window as foreground on every sampled tick.
Frames 6, 49 and 80 produced the two operations and `DONE`. Both receipts
matched the form's events. Frame 99 yielded `YES` with no prefix reuse.
The feed delivered 80 frames without a gap. The language log recorded no
model release. Each live timing is one observation. Use the matched
offline trials to compare scheduling.

A fully static panel also exposed a limitation. Capture gaps caused the
recorder to advance the foreground epoch even when the next observed
process and pixels matched. Two decision attempts were discarded before
input. The successful panel included a small animated indicator outside
the input region to keep the compositor updating. No capture, binding or
drift checks were disabled. A static desktop can still exhaust its budget.

### Keyboard and mixed input

On 2026-12-31 the [keyboard fixture](testdata/keyboard/README.md) ran in
one PowerShell WinForms process in signed-in Windows session 1. Each
episode had its own fixed guide, PID and path binding, input grants,
private journal and recording. The installed `windows/direct-key-input`
adapter reported `windows-key-action-v1` with `sendinput-scancode` for
physical keys and `sendinput-unicode` for text. The test used a temporary
`wgc-evidence-video-v1` recorder, 2560×1440 HDR, reverse mutual TLS,
15 fps pull demand, 1 fps recording and 1 Hz event sync.

The M2 Ultra ran Qwen4 35B A3B UD-IQ4_XS, MLX 0.33.0 Metal BF16 vision,
Strata 0.1.89 Metal FP16 with MTP4 and two-layer prefill groups.
Image size was 960×544 with 510 visual tokens. Exact image reuse was off.
These are single trials. Elapsed time includes worker startup.

| Case | Observed input or lifecycle | Fresh proof | Episode time |
| --- | --- | --- | --- |
| Mixed editor | Left click, 9, Backspace, 9, 7 | YES at frame 222 | 18.80 s |
| Chord | Shift down, A down, A up, Shift up | YES at frame 73 | 9.04 s |
| Timed hold | W down for 801 ms on an 800 ms request | YES at frame 77 | 8.93 s |
| Unicode | Four characters, next reading `Hi世界` | YES at frame 62 | 7.65 s |
| Cancellation | Shift+W requested for 12000 ms, W up at 942 ms, then Shift up | Halted as requested | 6.07 s |
| Read-only release check | No input, model read `RELEASED` | YES at frame 34 | 5.68 s |

In the mixed case Qwen4 opened START and read 0. The fixture received
the physical 9 and deliberately displayed 6. On frame 111 the model read
6 and chose Backspace. It then read 0, 9 and 97, choosing 9, 7 and
`DONE`. The Harness supplied no correction. Each keyboard proposal
used only read and decide. The click also used a 209 ms location branch.

The suite recorded nine distinct input submissions and eight completed
receipts. The ninth received `STOP` during the hold. Windows reported
`CANCELLING` then `CANCELLED` for that invocation. The episode ended with
`REALTIME_UNCERTAIN_INPUT`, zero successful receipts and no replay.
The window recorded both key-up events in reverse order and no keys
left down. A separate read-only episode checked the visible result.

All five proofs used zero reused tokens. The six feeds delivered 394
observations with zero gaps. Every reader detached and the temporary
recorders reported zero remaining live demand. This verifies the fixture
and delivery path. A game can handle physical keys or Unicode differently.

### Modified clicks

On 2026-12-31 Qwen4 ran three [isolated panel cases](testdata/keyboard/README.md#test-a-modified-click)
through the installed `windows/direct-pointer-input` adapter
(`windows-pointer-action-v1`) in signed-in session 1. Each episode bound
the specific PowerShell process and its unmatched Rule state. The Harness
resolved the desktop's bindings when preparing the private guides. The
model's key names, grants and `sendinput-scancode` receipts matched exactly.
The panel independently recorded the following effects.

| Modifiers at mouse down and up | Button | Send to receipt | Qwen4 fresh proof |
| --- | --- | --- | --- |
| Shift | Left | 473 ms | YES at frame 224 |
| Control | Left | 455 ms | YES at frame 290 |
| Control and Shift | Right | 462 ms | YES at frame 323 |

Each case had one read-only cursor check, one `modified-click` invocation
using `sendinput-pointer` and one successful receipt. The model read
`READY`, located the target, read `PASSED` after delivery and chose `DONE`.
All three proofs used zero reused tokens. The panel recorded button up
before key up, reverse key release and no remaining held keys. The three
15 fps Evidence pull sessions recorded zero gaps and detached cleanly.
The second recorder completed before a temporary-file cleanup error.
The test owner verified cleanup and ran the third case on a fresh panel.

Times above span `input.sending` to `receipt`, including transport and
polling. Each is a single observation. The three full episodes took
37.10, 38.26 and 36.88 seconds including worker startup and independent
proof. Strata logged model release and reload during these runs. These
timings do not establish unloaded M2 Ultra throughput.
