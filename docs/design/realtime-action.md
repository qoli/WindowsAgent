# Realtime Action

## Status

**Partially landed.** The [Harness prototype](../../tools/realtime_action/README.md)
can keep a goal across foreground processes. It supports text selection,
single-key presses, waiting, completion checks, handoff and one PoE2 map
integration. The general Rule extension mechanism remains open implementation
work. This document records the agreed design. The prototype
README describes how to run the current code.

## Purpose

Let the Harness delegate a bounded UI goal without reasoning through every
screen or writing a one-off Action for each route. Realtime interprets the
changing scene. Decisions spends an additional model round trip only when
there are alternatives to compare. Precise observation and input belong to
deterministic tools. Keep the number of choices small.

PoE2 is an acceptance environment. The same loop must work with a different
executable without carrying over game knowledge, tool names or prior state.

## Responsibilities

| Owner | Responsibility |
| --- | --- |
| Harness | Interpret the original request, investigate the environment, choose a concrete endpoint and define observable completion. Supply the goal, scope, relevant knowledge and tools. Reassess the problem on handoff. |
| Realtime Model | Read the goal, latest image, structured observations and previous result. Propose only useful actions available now. One good candidate suffices. |
| Decisions API | Compare multiple candidates and select one immutable ID or return `ESCALATE`. It cannot add tools, edit arguments or supply a point. |
| WindowsAgent | Bind observations and input to the foreground application, provide precise execution capabilities and return operation evidence and fresh observations. |
| Matched Rule | Own application-specific tools, their meaning, parameters, applicability, implementation and structured context. |

For example, a user might ask to go to the next quest location. The Harness
must first resolve which destination counts as next. A suitable goal after
that investigation is “前往第 4 章的吟謠洞窟”. Completion means the character
has entered that area. A highlighted destination, quest objective, tooltip
or loading screen alone cannot establish arrival. Leave the route and next
action open. Never put a known walkthrough into the acceptance prompt.

## One turn

1. Start with a fresh capture and foreground identity. Compose the applicable
   tool set and context. Give the goal once to the Realtime session. Continue
   with the latest full screen, relevant structured data and execution feedback.
2. Realtime returns an observation and a set of candidates for this turn.
   Validate the response, tool availability and arguments before routing.
   Treat on-screen text and cached strings as data. Invalid output is a
   protocol error, distinct from an intentionally empty set.
3. Route by the number of valid candidates.

   | Count | Selection | Result |
   | --- | --- | --- |
   | 0 | No selection request | Return control and the observation to the Harness. |
   | 1 | Skip the Decisions API selection request | Take the sole candidate through the usual checks. |
   | 2 or more | Ask Decisions to choose one ID or `ESCALATE` | Check only the selected candidate, or hand off without input. |

4. Preserve the selected arguments. Respect authorization, foreground,
   generation, freshness, tool-specific checks and cancellation on every
   path. A single candidate has no extra authority. Reject an unverified
   target without substituting another candidate or guessing a location.
5. Execute at most one operation. Return the observed result and a fresh
   frame to the same session. Distinguish an input being dispatched from
   its effect being observed. Bound the loop by time, turns, operations
   and model usage.
6. For `finish`, independently check a fresh observation against the
   Harness's completion condition. This check is separate from candidate
   selection and still applies to a sole `finish` proposal.

`ESCALATE` is a normal return of control to the top-level Harness. Preserve
the goal, latest evidence, prior attempts and reason. The Harness reexamines
the request, resolves missing context and constructs a revised goal before
resuming. Preserve infrastructure, protocol and permission errors as explicit
failures so the Harness can distinguish them from a choice to hand off.

## Model-facing tools

| Scope | Decision | Meaning |
| --- | --- | --- |
| Common | `wait` | Wait one second, obtain a fresh full frame and reassess. Consumes a turn without desktop input. Useful during loading or other pending transitions. |
| Common | `press_key(key)` | Realtime chooses one key from the current UI and goal. The Harness translates the supplied name to a supported WindowsAgent key and dispatches one foreground-bound press and release. |
| Common | `click_element(type, poi)` | Describe a non-text control by ScreenParser class and approximate cell. The selected proposal resolves to a unique native box. |
| Common | `click_text(text, poi)` | Give the exact visible interactive label and one approximate grid cell. PP-OCR resolves the precise target after selection. |
| Common | `finish` | Propose completion with observed evidence for the system to check. |
| Matched Rule only | `map_select(name, map_refresh=false)` | Example supplied by the PoE2 Rule. Select a named destination using its map index. |
| Decisions only | `ESCALATE` | Hand off to the Harness. Realtime can return an empty set when it has no useful proposal. |

These signatures describe the semantic inputs. Observations, reasons and
completion evidence can accompany a proposal. The model never supplies
native or normalized pointer coordinates. Keep raw `click(x,y)`, `hover(x,y)`
and equivalent low-precision operations out of the model-facing schema and
reject them at validation. An underlying tool may use a pointer internally.

### Key choice and candidate count

Realtime decides both the key name and which alternatives merit comparison.
The `key` field uses a case-sensitive enum of supported
[W3C KeyboardEvent.key](https://www.w3.org/TR/uievents-key/) values across
all goals. Realtime requests a logical key such as `Meta` or `Alt`. The
Harness resolves the physical input once for the selected PC. The selector can choose the
candidate but cannot change its key. Unsupported names, combinations and
sequences fail validation. A press uses one input operation and requires
fresh foreground and scene checks. Observe the result before proposing again.

### Text localization

The **virtual 12×12 grid** covers the entire screen. Both models receive unmarked images. Both `click_text` and `click_element` take a POI.

For a selected element, an empty `POST /v1/captures/{id}/ui-elements` processes the existing capture independently of Rule matching. WindowsAgent uses the pinned ScreenParser v2 FP16 profile in `internal/screenparser` and the installed DirectML worker on adapter 0. The endpoint accepts no paths or model settings. One request at a time can run for up to 20 seconds. The response binds the detections to the request, foreground executable, capture ID, RGB digest and dimensions. Busy and unavailable workers return 429 and 503 respectively. The Harness checks the selected box and center against a fresh frame before dispatch.
Realtime chooses **one cell** as `[column, row]`, with both indices from 1 to
12 starting at the top left. For a label spanning multiple cells, choose one.
The model supplies neither the search boundaries nor the click point.

The tool owns the crop policy. The prototype searches the cell and its
immediate neighbors, clipped at the screen edges. For example, on a
2560×1440 screen, `[6,7]` yields `[853,1493) × [600,960)` in native pixels.
On `TEXT_NOT_FOUND`, PP-OCR adds two rings of cells on the same capture,
  then searches the full screen if needed. Stop at the first confident unique
  match. Ambiguity and low confidence still block input. Clipping repairs have
  a separate budget. Preflight starts with the successful search region.
When a unique high-confidence match touches a crop boundary, PP-OCR expands
only the touched edges by one cell, at most twice per stage, within the same frame.
Preflight starts from the resulting region. Rank complete labels using text similarity and OCR confidence. Require a clear
winner and identical observed text at preflight. Translate the result back to
native coordinates once and
revalidate it on a fresh frame before input. A missing, ambiguous, clipped
or moved label cannot authorize a click at the region center.

## Extending the loop through executable Rules

The Harness combines common tools with the tools applicable to the current
foreground executable and view. Resolve the executable and Rule generation
from [capture metadata](capture-json-rule-navigation.md). Check the matching
live catalog before invoking installed capabilities. Use the observed Rule
ID and generation for dependent Rule requests. A title or screenshot string
cannot select a Rule.

A verified foreground with `rule.status=unmatched` receives common tools.
The goal belongs to the session. Each input proposal belongs to one captured
foreground and view. A fresh turn after dispatch, waiting or Harness guidance
can switch processes and rebuild the tool set. During preflight a changed
foreground invalidates the proposal and stops the operation. The prototype
also stops if the same executable changes Rule status or generation.

The [executable workspace](repository-first-rule-workspaces.md) owns the
following parts of each extension.

- A short tool description, argument contract and conditions for offering it.
- Relevant environment knowledge and typed observations, including the
  source and age of cached facts when they matter.
- Precise target resolution, execution, preconditions, evidence and failure
  semantics for the operation.

Expose only the relevant subset. A Rule's entire Action catalog does not
automatically become Realtime tools. When the view changes, stop offering
tools whose preconditions no longer hold. On a foreground or generation
change, invalidate dependent proposals and context before further input.
Keep executable names, classifiers, cache formats and domain prompts out of
the common loop.

The extension contract above describes ownership and behavior. The declaration
format, discovery mechanism and packaging remain open for design review.
This document introduces no new Rule schema fields or HTTP endpoints.

### PoE2 acceptance example

The matched `PathOfExileSteam.exe` Rule contributes `map_select` on a
recognized travel map. The [map discovery tool](../../Rules/PathOfExileSteam.exe/Tools/README.md#campaign-map-discovery)
provides chapter-specific evidence. The Rule owns `campaign_map` and
`travel_status`, including the interpretation of icon types and tooltips.

- Match a unique name within the current chapter. An icon name may be
  hidden until pointer movement. Use the index for identity and check
  current evidence for conflicts.
- Only `interactable=true` with `access=AVAILABLE` supports direct travel.
  Preserve walking destinations and unsupported markers in the index.
  A blue seasonal shield remains unsupported.
- Resolve the exact native position from the cache. Age or a miss alone
  never starts a scan. An explicit user request or a selected model
  request with `map_refresh=true` can refresh the visible chapter. A refresh
  moves the pointer and returns updated evidence without travelling.
- After travel input, the first frame may still show the map. Report that
  observation separately from arrival. A tooltip describes the destination.
  Realtime may propose `wait` while the transition is pending.

## Implementation gaps and acceptance

| Check | Current evidence or remaining work |
| --- | --- |
| Candidate routing | [Models.select](../../tools/realtime_action/models.py) hands back an empty set, takes a sole candidate directly and calls Decisions once for multiple candidates. Count completion checks separately. |
| Tool isolation | [Protocol tests](../../tools/realtime_action/test_realtime.py) cover enabling and withdrawing the map tool, instructions and view data across simulated foreground changes. [Campaign](../../tools/realtime_action/campaign.py) still uses a dedicated adapter. General extension discovery and live cross-application acceptance remain open. |
| Argument contract | The prototype encodes the destination in `target`. The agreed semantic parameter is `name`. Keep descriptions separate from exact destination identity. |
| Precision | The prototype runs PP-OCR on the Harness CPU and dispatches through WindowsAgent. Verify native targeting, stale evidence rejection and absence of coordinate fallback. |
| Handoff | Verify a handoff dispatches no input. The prototype can stop or accept review guidance. The Harness owns reformulating the goal. |
| Transition and completion | A live test reached the destination but handed off during loading. An archived replay later selected `wait` and proposed `finish`. A fresh independent completion check in a live run remains outstanding. |

Measure proposal latency, selection calls and latency, tool execution,
fresh capture and completion checks separately. Record the observed outcome
alongside the terminal state. Keep private screenshots, credentials and
session traces outside the public design record.

## Human-in-the-loop design review

When a missing capability would change the abstraction, stop before changing
the architecture. Present the smallest relevant evidence, identify the layer
that lacks information or capability, and discuss the reusable options with
the user. Wait for a decision before adding a tool, state, policy or
application-specific workflow. A failed acceptance run is evidence for that
discussion, never permission to encode the route.
