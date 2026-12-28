# Visual Log Runtime

## Status

**Partially landed.** Per-game prompt configuration, PC-local frame-tap input,
direct LAN oMLX requests, warm-up, passive process-owned production, failure
isolation, and event append are implemented. The older high-level start/stop
interface passed live Windows acceptance but was retired after it allowed one
task's cleanup to remove observation capability from later tasks. Passive
startup and model failure isolation have passed Windows acceptance.

## Responsibility

Visual Log is an optional coarse timeline index. Gemma receives one current
Evidence frame and describes the directly visible physical scene. The result
helps a high-level model locate a likely recording interval; it is never
authoritative evidence.

The timestamp comes from the recorder's frame tap, not Gemma. Visual Log does
not compare frames, identify START or END, detect events, interpret HUD state,
infer actions, or write a gameplay narrative. Its logical entry remains:

```text
timestamp <Evidence frame time>
description <Gemma description>
```

The event marks the description `untrusted` and retains the model ID, latency,
Evidence slot, and local capture identity.

## Independent data path and passive lifecycle

Evidence and Visual Log own separate schedules. A finite
[Evidence run](evidence-recorder-runtime.md) publishes at most one accepted
frame per UTC second to the shared tap. Higher recording or live rates leave
this 1 Hz cadence and the model interval unchanged. On each Visual Log interval, the PC
process reads the newest frame newer than its own cursor from the configured
named shared-memory tap, converts that local BGRX frame to a bounded JPEG for
model input, and sends exactly one image to the configured oMLX LAN endpoint.
It does not call the screenshot API, the Evidence range API, or an Evidence
single-frame HTTP route.

The process exposes only health and authenticated read-only status:

```text
GET    /healthz
GET    /v1/visual-log/status
```

The status server is authenticated and loopback-only. The high-level model has
no Visual Log lifecycle operation. The external Watchdog owns process
availability; process start creates one producer session and begins waiting for
a fresh frame from the selected Evidence tap. That frame performs the configured warm-up,
and later fresh frames trigger one description attempt per Visual Log interval.
When Evidence is idle there is no new frame, so Visual Log waits without model
calls. A later Evidence run resumes input without a separate Visual Log start.

Installation and repair validate the Rule, shared tap, URL syntax and local
credential files without requesting model status or loading a model.
`warming` and `active` are valid producer states. An entire run may have
zero descriptions. Watchdog readiness and Evidence recording are independent
of model latency, index availability and the dropped sample count.

The [Reaction Action runtime](reaction-action.md) uses this same 1 Hz tap and
requires an active Visual Log session before registration.

Startup requires the installed Rule's Visual Log and Evidence configurations
to agree on the owner and tap. The Rule supplies the prompt even when the
foreground changes. A missing foreground is published as `available: false`.
The image remains eligible for description. Reaction Actions still require
the expected foreground before evaluating or dispatching.

No new tap frame is a normal wait. An identified stale slot advances the
local sampling cursor once so it cannot inflate drop counts while idle.
An invalid or unreadable frame drops that index sample. An unavailable model, invalid or low-quality
Gemma answer, or unavailable journal also drops only that sample; the next
fresh frame is attempted with the same configured model and journal. These
operational failures cannot stop the passive producer or Evidence. Invalid
configuration, required secret, frame-tap ABI, or process setup remains an
explicit process failure for Watchdog recovery. No old frame, prior
description, alternate model, screenshot call, hidden provider, or substitute
journal is used. The high-level model can always bypass the index and request
authoritative Evidence ranges.

## Elite Dangerous prompt

The executable config owns the prompt and sampling settings:

```text
Describe the directly visible physical scene in this single Elite Dangerous screenshot using 8-16 words. Mention the environment and large structures behind the cockpit overlay, not the gameplay situation. Ignore HUD text and do not infer actions or events.
```

Each request contains exactly one image followed by `Describe this image.`.
Thinking is disabled. The response schema permits exactly one `description`
string; an out-of-contract response is discarded without affecting Evidence.

The operator supplies the private oMLX LAN endpoint with `--model-base-url`.
The PC resolves it only when a sample needs a connection. For a single
`label.local` host, the Windows client requests an A record over mDNS and
requires one live private or link-local IPv4 address in the answer. It
preserves the original HTTP authority and TLS hostname. Other hosts use
system resolution. The client refuses redirects. A resolution or connection
failure consumes only that sample.

## Live acceptance

On 2026-08-11 the Evidence process exposed
`Local\\WindowsAgent.Evidence.EliteDangerous.v1` while Visual Log ran as a
separate GUI process. The PC called the operator oMLX LAN endpoint directly and
Gemma committed this index entry in 1.301 seconds:

```text
timestamp 2026-08-11T15:13:18Z
description Vast, industrial interior with metallic structures, massive support beams, and bright overhead lighting.
```

The event retained model `gemma-4-e4b-it-8bit` and Evidence slot sequence 7.
During inference Evidence advanced independently from 5 to 9 frames with zero
gaps and zero tap failures. The production capture Agent remained PID 15032.

On 2026-12-24 a signed-in Windows run completed with 20 Evidence frames,
zero gaps and zero tap failures while no description was committed.
`TestPassiveVisualLogSurvivesModelOutage` also exercised the Windows executable
with an isolated journal, synthetic frames and a loopback model fixture.
Startup made zero model requests, HTTP 503 during warm-up and sampling
preserved health, an expired slot counted once, and the next fresh frame
produced an observation in the same session after the fixture recovered.

## Deferred

- automatic retention policy for Evidence recordings.
- live Windows acceptance of journal-late recovery, Evidence idle/resume
  and the removed mutation routes.
