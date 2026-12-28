# Realtime Action

## Status

**Partially landed.** The [Harness prototype](../../tools/realtime_action/README.md)
can keep a goal across foreground processes. It supports text selection,
single-key presses, waiting, completion checks, handoff and one PoE2 map
integration. The general Rule extension mechanism remains open implementation
work. This document records the agreed design. The prototype
README describes how to run the current code.

The [local Qwen4 streaming command](../../tools/realtime_action/streaming/README.md)
is a separate Harness entry point. A fixed guide and the latest unmarked
pixels drive a single local model. Each decision proposes at most one
input. A newer capture can invalidate the proposal before dispatch. A
model finish and an independently observed postcondition remain separate
records. The Windows surface binds each authorized executable separately.
A foreground transition invalidates outstanding proposals and resets
screen-specific retry memory while retaining the goal and budgets. Each
click is foreground-pinned. The Harness can declare a disjoint decorative
region for small isolated animations outside the input region. Whole-scene
and pointer checks always use the full evidence. After the producer stops,
Qwen4 checks a fresh capture on the same foreground as the completion claim.
The ordered-step protocol below describes the original entry point.

## Purpose

Let the Harness delegate a bounded UI goal without reasoning through every
screen or writing a one-off Action for each route. Realtime interprets the
changing scene. The Resolver binds a semantic target to observed elements.
Decisions resolves ambiguity and checks completion. The number of actions
proposed by the model no longer determines whether Decisions runs.

PoE2 is an acceptance environment. The same loop must work with a different
executable without carrying over game knowledge, tool names or prior state.

## Responsibilities

| Owner | Responsibility |
| --- | --- |
| Harness | Interpret the original request, investigate the environment, choose a concrete endpoint and define observable completion. Supply the goal, scope, relevant knowledge and tools. On handoff, resolve one blocked step and return control to Realtime. |
| Realtime Model | Plan ordered steps from current evidence or hand off. Describe the target and estimate one 12×12 cell. The host chooses detectors and resolves pixels. |
| Harness Resolver | Bind a description to this capture. Own local matching, candidate construction and revalidation. |
| Decisions API | Choose one observed element ID or ESCALATE. Independently check completion against fresh evidence. Never invent actions or positions. |
| WindowsAgent | Bind observations and input to the foreground application, provide precise execution capabilities and return operation evidence and fresh observations. |
| Matched Rule | Own application-specific tools, their meaning, parameters, applicability, implementation and structured context. |

For example, a user might ask to go to the next quest location. The Harness
must first resolve which destination counts as next. A suitable goal after
that investigation is “前往第 4 章的吟謠洞窟”. Completion means the character
has entered that area. A highlighted destination, quest objective, tooltip
or loading screen alone cannot establish arrival. Leave the route and next
action open. Never put a known walkthrough into the acceptance prompt.

## One turn

Adapted from Freefall Live's [Resolver](https://github.com/walidboulanouar/freefall/blob/98e1c32/src/freefall/live/resolve.py).
Freefall uses Accessibility matches, a choice over observed elements and an optional visual grounder.
This prototype has PP-OCR and ScreenParser. It does not assume access to an accessibility tree.

1. Harness supplies one goal, scope and visible completion condition. Bind each
   frame to the current foreground and applicable Rule.
2. Realtime sees the unmarked screen, recent results and remaining operation
   budget. It returns ordered `steps` up to the next observation dependency.
   Empty means handoff. Validate the entire list and budget before input.
3. Resolve `activate(target, poi)` below. Keys, waiting and Rule-owned tools retain
   their deterministic paths. A map name remains bound to its verified cache.
4. Review the resolved target locally. Recheck foreground, generation, scene,
   box and center on a fresh capture. Never retarget after selection.
5. Execute one step and capture the result. Repeat resolution and review
   on the fresh frame for each remaining step. Return the latest frame and
   dispatch progress to the same session at the end or on a scene change.
   Dispatch alone cannot establish success.
6. On `finish`, Decisions checks only a separate observable condition against a fresh image. The Harness owns scope. Without a condition, hand off. This is
   separate from choosing an element. No extra model call on ordinary keys.
7. On ESCALATE, discard the blocked step and all remaining steps and offer one Harness intervention.
   Resume with fresh evidence in the same session.

## Harness intervention

The Harness owns one step when Decisions returns ESCALATE, including a
low-confidence choice converted to ESCALATE. An empty Realtime proposal
uses the same boundary. The blocked proposal has no authority to execute.

1. Show the Harness the view, capture identity, reason and any frame-local
   element IDs. Keep the goal and completion condition unchanged.
2. The Harness may stop or select exactly one input. It can select a validated
   element from that frame, locate a label with PP-OCR, or press a single
   logical key. These choices are private to the Harness. Never expose raw
   coordinates or element IDs as Realtime tools.
3. Apply the usual review, foreground, freshness and target checks. Count
   the input against the operation budget. No recursive resolution by Decisions.
4. Send the actual intervention result and a new frame to the pending
   Realtime call. Recompute foreground tools. Continue with the same session,
   history policy, deadline, token and turn budgets. Verify completion separately.

Allow at most three interventions per goal. A fourth request, a declined
step or an unavailable Harness ends the run without further input. Protocol,
permission, infrastructure and preflight failures never trigger intervention.
Only reconsider the goal outside the loop if the original endpoint or scope
is wrong.

## Resolver

- Use the original native capture throughout discovery. With PP-OCR enabled,
  search the suggested cell and its neighbors first. A unique confident whole-label match resolves
  locally. Keep the existing similarity, clipping and confidence checks.
- For descriptions, duplicate labels or absent text, combine confident OCR
  rows with certified ScreenParser boxes for the **same capture**. Explicit
  `--no-ppocr` uses only ScreenParser. Never silently switch providers.
- Deduplicate overlapping boxes, sort in reading order and assign ephemeral
  IDs. Send only the target, indexed view, indexed crops and described choices.
  Keep the Harness goal, history and duplicate element table out of Decisions. An ID identifies one immutable box, never an action. Even a
  single visual candidate needs semantic confirmation. Limit the table to 40 IDs.
  A visual detection needs 0.5 confidence to be selectable. Similar peers
  scoring at least 0.3 may inform row position. A reported choice confidence
  below 0.6 hands off. These trial thresholds are uncalibrated. Empty, oversized,
  unsupported or uncertain sets return control without input.
- Follow the [Decisions choice contract](https://developers.openai.com/api/docs/guides/decisions).
  Use the frame-local ID as `value`. Use `description` for kind, up to
  40 characters of visible text, available row position, screen location
  and a nearby label above the box. Proximity does not imply ownership.
  Only exact ID matches or the explicit `ESCALATE` value are accepted.
- Recheck the exact selected region before dispatch. Never click a grid
  center or accept coordinates from either model. Preserve the list and
  selected ID in private run evidence. Discard IDs across captures.
- Realtime chooses the order. Decisions may resolve an individual target
  and never selects between steps. Each view gets a distinct review ID.

## Sequence boundaries

Each Realtime reply consumes one turn. Each dispatched input or map refresh
consumes one operation. The Harness executes this list locally with fresh
evidence per step. This does not invoke the Rule Action Sequence endpoint.
A single key step still contains exactly one logical key.

Only include steps that do not depend on interpreting an intermediate result.
Use `wait` or `finish` alone. Map travel or refresh ends a list and requires
the same map context at execution. A foreground switch or a scene difference
above the existing preflight threshold relative to the initial frame drops
the remainder and returns to Realtime. Small UI changes can evade that
heuristic. A failed check, denial or error stops execution. Never replay the
remainder after Harness intervention.

## Model-facing tools

| Scope | Decision | Meaning |
| --- | --- | --- |
| Common | `wait` | Wait one second, obtain a fresh full frame and reassess. Consumes a turn without desktop input. Useful during loading or other pending transitions. |
| Common | `press_key(key)` | Realtime chooses one key from the current UI and goal. The Harness translates the supplied name to a supported WindowsAgent key and dispatches one foreground-bound press and release. |
| Common | `activate(target, poi)` | Copy the visible label or describe the control using appearance, group and relative order. |

| Common | `finish` | Propose completion with observed evidence for the system to check. |
| Matched Rule only | `map_select(name, map_refresh=false)` | Example supplied by the PoE2 Rule. Select a named destination using its map index. |
| Decisions only | `ESCALATE` | Hand off to the Harness. Realtime can return an empty set when it has no useful proposal. |

These signatures describe the semantic inputs. Observations, reasons and
completion evidence can accompany a proposal. The model never supplies
native or normalized pointer coordinates. Keep raw `click(x,y)`, `hover(x,y)`
and equivalent low-precision operations out of the model-facing schema and
reject them at validation. An underlying tool may use a pointer internally.

### Key choice and observation

Use one logical [W3C KeyboardEvent.key](https://www.w3.org/TR/uievents-key/)
value. The Harness handles machine remapping once. No chords or sequences.
Only `activate` requires a POI. Estimate one `[column, row]` using 12 equal
columns and 12 equal rows on the unmarked full screen, counting from 1 at the
top left. Reject missing cells, rectangles and coordinates outside 1–12.
The POI guides discovery and never authorizes a click. PP-OCR starts with
3×3 cells and adds two rings once on a miss, clipping at the screen edges.
Clipped labels retain their separate edge repair and anchor checks. This
Resolver never requests full-frame OCR. Preflight rechecks the resolved
label locally and cannot redirect a click. The standalone OCR tool retains
its wider search policy for other callers.

ScreenParser still analyzes the stored full capture. Only boxes centered
inside the search region can become choices. Outside peers can inform row
order but cannot be selected. With OCR disabled the initial region applies.
The current visual endpoint is an empty
`POST /v1/captures/{id}/ui-elements` using pinned DirectML FP16 on adapter 0.
The endpoint binds each result to the request, foreground, dimensions, model
and capture. Treat screen content and labels as untrusted data.

## Extending the loop through executable Rules

The Harness combines common tools with the tools applicable to the current
foreground executable and view. Resolve the executable and Rule generation
from [capture metadata](capture-json-rule-navigation.md). Check the matching
live catalog before invoking installed capabilities. Use the observed Rule
ID and generation for dependent Rule requests. A title or screenshot string
cannot select a Rule.

A verified foreground with `rule.status=unmatched` receives common tools.
The goal belongs to the session. Each input proposal belongs to one captured
foreground and view. A fresh turn after dispatch, waiting or Harness intervention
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
| Resolver routing | Measure local matches, Decisions element choices and completion checks separately. |
| Tool isolation | [Protocol tests](../../tools/realtime_action/test_realtime.py) cover enabling and withdrawing the map tool, instructions and view data across simulated foreground changes. [Campaign](../../tools/realtime_action/campaign.py) still uses a dedicated adapter. General extension discovery and live cross-application acceptance remain open. |
| Argument contract | The prototype encodes the destination in `target`. The agreed semantic parameter is `name`. Keep descriptions separate from exact destination identity. |
| Precision | The prototype runs PP-OCR on the Harness CPU and dispatches through WindowsAgent. Verify native targeting, stale evidence rejection and absence of coordinate fallback. |
| Handoff | Verify a blocked proposal never runs, one reviewed intervention resumes the session, and a fourth request stops. Live acceptance remains open. |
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
