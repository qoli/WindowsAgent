---
name: develop-windowsagent-rule
description: "Design, review, implement, troubleshoot, deploy, and live-validate game- or application-owned WindowsAgent Rules and Actions. Use when Codex must add or repair a Rule package, choose finite versus Streaming Action semantics, define schemas, manifests, dependencies, Gates, CV/OCR, bindings, control laws, cancellation or compensation, identify an Action gap, invoke a live Rule, follow Action events, or prove a domain postcondition. Treat generic WindowsAgent runtime internals as a platform contract: do not repair WGC, Observer, launcher, event-journal, process-lifecycle, installer, watchdog, or other Core behavior under this skill, though an explicit bounded Rule workaround may be retained or added when the task authorizes it."
---

# Develop WindowsAgent Rule

Apply the [Action authoring principles](../../../Rules/AGENTS.md#action-authoring-principles)
when designing, reviewing or repairing an Action. Build the smallest complete
capability that proves its declared input, observation or domain result.
Keep game semantics in the Rule and treat WindowsAgent Core as a platform
dependency.

## Hold the ownership boundary

Own only executable-scoped semantics under `Rules/<Executable.exe>/`:

- Action orchestration, schemas, manifests, coordinates, bindings, CV/OCR,
  classifiers, Gates, control laws, timeouts, cancellation, cleanup, and
  compensation;
- Rule declarations, runtime-profile selection, sequence allowlists, and
  registration eligibility; and
- live invocation plus independent domain and goal acceptance.

Do not change generic code under `cmd/`, `internal/`, `runtimes/`, or runtime
deployment scripts to make one Action pass. When evidence identifies a generic
runtime defect, preserve the smallest reproduction and hand it to
`maintain-windowsagent-runtime`.

`registrableAs` declares eligibility for Rule v7 registrations. Timer
scheduling and event dispatch for those declarations remain deferred. For a
caller-registered visual Reaction Action, use `docs/design/reaction-action.md`
for the detector, target, and source contracts.

## Start from the current contract

1. Inspect the worktree and preserve unrelated Rule and Core changes.
2. Read `Rules/AGENTS.md`, the target executable's `AGENTS.md`, then its
   `rule.json` and Action package.
3. Read the package `TASK.md`, schemas, manifest, implementation, and tests.
4. For live work, resolve the authorized Agent origin, check status, and request
   a fresh capture through the maintained environment helper.
5. Confirm the foreground matches the selected executable workspace.
6. Require `rule.status: matched` and the correct ID for live Rule work.
   Check `rule.actions.url` and installed contracts before invocation.

Use `README.md` for the current public HTTP surface and commands. Use
`docs/design/README.md` to distinguish Landed, Partially landed, Draft, and
Retired designs.

## Decide whether the capability belongs in an Action

During development, troubleshooting, or live validation, treat a series of
operations as repeatedly invoked once it has actually been executed at least
twice in the current conversation context. Planned or merely described runs do
not count. At that point, ask the user whether to package that workflow as a
reusable Rule-owned Action. Include recurring setup and acceptance workflows,
primitive inputs, and compositions of existing Actions. First check whether an
existing Action already covers the workflow or can be extended, then propose
the Action's scope, inputs, and independently observable postcondition.

Repetition alone does not authorize packaging. Follow any existing user decision
about that workflow rather than asking again, and continue other authorized
work while awaiting an answer.

Treat an interaction as an Action gap when no existing Action owns its complete,
evidence-backed postcondition. Confirm maintenance is in scope before editing.
A gap may require creating or extending an Action when completion needs:

- repeated observe-decide-operate cycles or state retained across calls;
- timing faster than the supervising model's turn cadence;
- asynchronous waiting, debounce, timeout, retry, cancellation, cleanup, or
  failure compensation;
- a reusable game-level operation instead of repeated primitive inputs; or
- domain evidence beyond proof that an input was injected.

Use this test: if the supervising model must wake later to ensure the operation
finishes correctly, keep that responsibility inside the Action.

Use a separate bounded setup Action when repeated acceptance needs a repeatable
game precondition. Its terminal evidence must prove the precondition, and it
must remain independent of the capability under test.

Choose the smallest abstraction:

- Use a finite Action for one bounded observation or operation with a complete
  terminal postcondition, including bounded finite composition.
- Use a linear Streaming Action for repeated or asynchronous control with
  explicit terminal states, cancellation, cleanup, and compensation.
- Use an Ephemeral Action Sequence only for a fixed ordering of already-correct
  Actions. Do not use it for conditions, loops, retries, state, or missing domain
  semantics.
- Leave long-horizon intent, target selection, and composition of independent
  capabilities to the supervising model.

Keep an entire safety- or cadence-critical segment inside one Streaming Action.
Do not split heat, collision, alignment, transient UI, or similar control across
model turns.

## Design evidence before implementation

Write the promise and state transitions in `TASK.md` before coding. Use the
ten principles in the Rule contract as a review checklist. For each applicable
decision record the accepted case, a counterexample and what changes the
decision. Reuse existing schema and event fields where sufficient.

1. **Scope and handoff (1–3).** Name the caller's target, permitted effects,
   price or other limits, immediate local decisions and earliest safe handoff.
   Map same-Rule children to results. Expose independent navigation when safe.
   Keep a step requiring the parent's measured viewport internal.
2. **Dependencies (4).** For each blocking check state the concrete harm
   prevented. Remove optional reporting from the critical path. Direct and
   quoted sales need different price evidence. Never silently change modes.
3. **Observation and control (5–6).** For each phase specify evidence order,
   tolerated transitions, separate sample and command budgets, total deadline
   and stop conditions. Distinguish already satisfied, never sent, possibly
   sent and verified effects. A delayed sale can warrant another read without
   authorizing another click. Do not retry a launcher because a child may
   resample internally.
4. **Failure scope and sources (7–8).** Identify shared assumptions and
   item-local faults. Define valid uses of partial output and mark omissions.
   A missing item extent may leave other entries usable. A changed process
   invalidates dependent work. Declare any approved source order, domain
   transition, freshness and attempts in task, code, schemas, tests and output.
   Never switch sources on infrastructure failure.
5. **Termination and proof (9–10).** Name the controller, transfer point,
   release, expiry, cancellation and compensation for each resource and phase.
   Prevent parent cleanup from undoing child safety behavior. Preserve primary
   and cleanup errors. Identify who verifies application acceptance and the
   remaining user goal. Injection alone can satisfy a click primitive only
   at the execution layer.

For conflicts, apply [the ordered decision procedure](../../../Rules/AGENTS.md#resolve-conflicts-in-order).
Check authorization and safety first, evidence and possible effects second,
failure scope third and ownership and cost last. Freeze unsafe input even
when the contract still allows observation. If unresolved, stop at the owning
boundary and report exactly what remains unknown.

Keep infrastructure failure distinct from domain `UNKNOWN`. Skipped samples
never count as evidence. Fail on unlisted errors or budget exhaustion.

For transient OCR or CV evidence:

- bind identity and geometry to the same captured frame;
- invalidate evidence after its authorized command, mode change, foreground
  change, cancellation, or other meaning-changing transition;
- never use cached or previous-frame state as current control authority; and
- return bounded raw fragments, geometry, match reason, and timing when relaxed
  matching is allowed.

For Streaming Actions, emit enough structured events to reconstruct `phase`,
`measurement`, `command`, `gate`, and `reason`. Refresh the cheapest fast state
after slow OCR, CV, model, or artifact work before sending a state-changing
command that may have become stale.

For `windows-observation-v1` follow the
[Script contract](../../../docs/script-development-contract.md#source-attempts-and-fallback).
Only an eligible source failure may advance a declared `job.attempt` chain.
Core owns bounded same-provider replay of read-only jobs for qualifying
capture or broker failures. Never duplicate that replay in the package,
branch on it, emit domain events for it or extend it to input commands.

## Treat runtime workarounds as quarantined Rule behavior

A Rule does not own a runtime defect, but an authorized workaround may protect a
domain workflow while the platform problem remains unresolved.

Require every runtime workaround to be:

- explicit in the package contract, implementation, tests, and output attempts;
- bounded by attempts, time, cancellation, and safety compensation;
- limited to the same provider, source, algorithm, and declared capability;
- unable to turn infrastructure failure into domain `UNKNOWN` or cached success;
  and
- reported as a workaround rather than a runtime repair.

Do not remove or rewrite an existing Action workaround during runtime
maintenance. Remove it only in a separately authorized Rule task with focused
tests and a repeat of the original live failure path.

## Diagnose and repair the owning Action

Prefer the highest-level Action whose documented postcondition owns the goal.
Treat composites as dependency graphs: locate and test the lowest child whose
postcondition failed before changing the parent.

Classify evidence before editing:

- **environment** — wrong foreground, disconnected game, unavailable input
  context, or platform health;
- **capability contract** — absent Action, invalid schema, unsupported
  lifecycle, or live catalog drift;
- **Action implementation** — incorrect ROI, classifier, Gate, binding, control
  law, timeout, cleanup, or compensation; or
- **domain rejection** — the Action executed but the app rejected the effect.

Repair only Action implementation and Rule-owned contract failures here. Do not
widen a parent timeout, weaken a Gate, or manually finish the game workflow to
hide a broken child. Hand generic runtime evidence to the runtime maintainer
without modifying Core.

## Invoke and validate live behavior

For finite Actions, require HTTP `200`, terminal `COMPLETED`, and validated
output. For Streaming Actions, require HTTP `202`, retain the invocation ID and
cursor, and follow the NDJSON watch stream to exactly one `COMPLETED`, `FAILED`,
or `CANCELLED` record. After an authorized stop, verify the actual
terminal state. On lost contact retain the invocation ID and cursor, recover
the original stream where possible and establish termination and control
release before reconciliation. Preserve confirmed progress, unresolved effects
and steps proven untouched separately. Never restart a batch on silence.

For read-only Script projection use the catalog's launcher and response
schema. Do not require a field exclusive to the Action API. Bind dependent
operations to reviewed `expectedRule`. Stop on generation conflict, discard
stale decisions and renew evidence and any required approval before proceeding.

For a live sequence, fetch its current tool declaration immediately before
composition, preflight every literal input, and retain parent and child events.
Sequence completion proves ordered child completion, not the external goal.

Report each evidence layer separately:

1. **Transport** — the current Agent received the request.
2. **Runtime** — the invocation reached its declared terminal state.
3. **Execution** — the child capability produced its declared output.
4. **Domain** — fresh evidence proves the game accepted the effect.
5. **Goal** — the user's complete requested outcome is confirmed.

When temporal behavior matters, read `../use-visual-log/SKILL.md` completely
before starting Evidence and confirming passive Visual Log health. Action events are authoritative for the
controller; Visual Log descriptions are only an untrusted timeline index;
verified Evidence MP4 and manifest are the visual record. Do not use slow visual
sampling to claim absence of a shorter-lived state.

## Validate and deploy at Rule scope

Run the checks required by `Rules/AGENTS.md`, including real loader, schema,
static dependency and event checks. Pair each success test with a failure or
boundary case. Where applicable vary the starting state, omit optional versus
required evidence, exercise the final allowed sample and the first over budget,
swap targets, interrupt before and after input, and verify partial results and
parent/child compensation. Assert command counts as well as outcomes.

Local maintenance alone does not authorize deployment or live operation.
Report outstanding acceptance separately. Use [deploy-windowsagent-rule](../deploy-windowsagent-rule/SKILL.md)
for authorized activation of the reviewed runtime payload. Local guidance,
Skills and Tools remain in Git.

After an authorized deployment, check the following.

1. verify the installed manifest or package revision;
2. request a fresh capture and reconfirm the foreground matched Rule;
3. reread local guidance and refetch live catalogs;
4. rerun the exact failed or changed path; and
5. verify the independent domain and goal postconditions.

A successful build, sync, catalog entry, HTTP response, or injected input is not
live behavioral acceptance.

## Report completion

State the Rule and capability, changed contract, invocation identity, terminal
state, domain and goal evidence, retained workaround, remaining runtime handoff,
tests, deployment state, and any unverified branch. Mention commit and push only
when requested.
