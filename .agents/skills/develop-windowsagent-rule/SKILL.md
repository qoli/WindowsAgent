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

Use the [reliability objective](../../../Rules/AGENTS.md#optimize-end-to-end-reliability),
[external system model](../../../Rules/AGENTS.md#model-the-external-system)
and ten principles to review new and existing Actions. For a defect,
start with [failure analysis](#6-analyze-failures) and revisit the affected
decisions. Record the promise, assumptions and transitions in `TASK.md` and
the counterexamples in tests. Scale the work to the decision being made.

### 1. Investigate the application

Name the caller's target, permitted effects, price or other limits and
earliest safe handoff. Trace existing callers, children and readers.
Define the outcome and denominator before counting. For a batch, report
fully verified batches per batch started and verified items per item
planned. Keep stopped, unattempted and unresolved work visible. A last
event locates a stop. Calling it a false rejection requires independent
evidence that the rejected path was valid.

Compare outcomes by Rule generation, starting state, input mode, content,
timing and batch size where relevant. Separate live observations, historical
records, synthetic cases and model predictions. If several explanations fit,
find the smallest fixture or authorized observation that distinguishes them.

### 2. Model states and transitions

Describe what can change without changing the answer and what would change
it. Include already satisfied, in progress and indistinguishable states.
For the same target and phase, classify new evidence against the expected
transition before comparing raw values.

| Observation | Decision |
|---|---|
| Known and consistent | Use it within its scope and freshness limits. |
| Unknown becomes known | Check against independently established facts. Accept compatible refinement. |
| Known becomes unknown or remains unknown | Mark the gap. Resample only within budget. Require fresh proof for dependent effects. |
| Known facts conflict with the expected transition | Suspend dependent input and reconcile or stop under the contract. |

Test equivalence at the decision boundary. For a mapping
`floor((3*y + 2)/4)`, both 982 and 983 produce 737. Given unchanged target
identity and a valid hit region, both authorize the same coordinate. Test
984 separately because it maps to 738. Also replace the target at 737 and
verify that equal coordinates cannot bypass the identity check.

### 3. Design observations

Compare coverage, accuracy, freshness, cost and shared failure modes. For
each gate identify the obligation or unique error it catches after other
checks. Place it at the first decision that needs it. Trace optional
dependencies into child readers. Two readers gated by the same detector
can both lose the very cases the fallback should recover.

For a primary followed by one fallback, let `B` mean correct primary
completion, `M` an eligible primary miss and `A` correct fallback completion
of the same goal. The total is `P(B) + P(M) × P(A | M)` when these are the
only completion paths. Measure recovery among eligible misses. With no
eligible misses, report zero observed recoveries and leave the conditional
rate unestimated. Occupancy alone cannot recover item identity.
Declare order, transition reasons and attempts consistently in task, code,
schemas, tests and output.
Never switch sources on infrastructure failure or silently change modes.

For visual features, compare signal variation with nearby distractors.
Choose the measurement and search range from that comparison. Distinguish
local changes such as glyph width from movement of the entire panel.
Decide when to measure relative to a fresh anchor, when to reacquire and
when clipping or ambiguity makes the result incomplete.

### 4. Design control and recovery

For each phase, observe current state, check for completion, choose the
smallest necessary operation and observe its effect before deciding again.
Omit input for reads. Map same-Rule children to results. Expose independent
navigation when safe and keep steps requiring a parent's viewport internal.

For a chain of required steps, estimate `P(all) = ∏ pᵢ`, where each `pᵢ`
conditions on prior success and includes allowed recovery. With equal
conditional rates, a hypothetical 95% complete-batch target over 20 items
requires `0.95^(1/20) ≈ 99.744%` per item across all its steps. Use an
actual target only when supplied by the task or contract. Trace repeated
checks, delays and shared failures against that budget. For branching or
resumable workflows, follow the actual paths and count each goal once.

Specify separate sample and command budgets, total deadline and stop
conditions. Distinguish never sent, possibly sent and verified effects.
A delayed sale can warrant another read without authorizing another click.
Do not retry a launcher because a child may resample internally. Preserve
verified progress and mark omissions where supported. Invalidate dependent
work when shared identity changes.

Name the controller, transfer point, release, expiry, cancellation and
compensation for each resource. Prevent parent cleanup from undoing child
safety behavior. Preserve primary and cleanup errors. Identify who verifies
application acceptance and the remaining user goal. Injection alone can
prove only execution of an input primitive.

For conflicts, apply [the ordered decision procedure](../../../Rules/AGENTS.md#resolve-conflicts-in-order).
Check authorization and safety first, evidence and possible effects second,
failure scope third and reliability and cost last. Freeze unsafe input even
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

### 5. Validate robustness

Use the applicable cases below through the real loader and calling path.
Vary one factor at a time, then combine changes that occur together. Derive
expected answers from the fixture's known state. Check both false rejection
and false acceptance.

- **Paired ablation.** When a disputed optional check needs empirical
  evaluation, replay the same labeled cases with the current check and a
  variant that removes, changes or makes it advisory. Hold other logic and
  initial conditions fixed.
  Simulate effects offline, especially irreversible ones. Record where the
  final outcome changes in each direction. A downstream rejection in both
  variants gives the earlier check no extra prevention credit for that
  outcome. Compare intermediate effects, elapsed time and input counts
  separately.
- **Evidence compatibility.** Keep the modeled inventory unchanged while
  different cells become unreadable on successive frames. Test recovery
  with a complete fresh frame, persistent gaps at exhaustion and a genuine
  unexpected change. Verify that no old cell fills a fresh gap and that
  another observation never duplicates an uncertain command.
- **Source independence.** With valid primary data, make the fallback hint
  absent or misleading. Assert primary success and zero fallback calls.
  Then force a declared domain miss and verify exact attempt order, reason
  and result scope. Inject a terminal error and assert no fallback.
- **Visual variation.** For pixel-sensitive decisions start with small
  shifts in both directions on both axes, including one native pixel.
  This probes sensitivity without imposing a universal tolerance.
  Move content alone and with its anchors. Vary relevant glyphs, contrast
  and edges. Test the supported boundary and a confusable target beyond it.
  Compare semantic results and updated geometry. A stale viewport must
  never authorize input. Test fresh localization separately, including a
  newly clipped row.
- **Transitions and composition.** Vary starting state and update timing.
  Exercise repeated calls, target replacement, missing local data and loss
  of shared identity. Assert retained results, omissions, terminal reasons
  and command counts, including zero duplicate effects.

### 6. Analyze failures

Rank changes by their marginal effect on the goal. For comparable costs,
estimate the loss avoided by an optional check as
`E[loss without check] − E[loss with check]`. Include wrong effects,
lost completions, time, stale evidence and recovery without double counting.
When costs or frequencies are unknown, report the tradeoffs separately.
Do not assign invented weights or relax mandatory safeguards.

Report paired counts with denominators. For labeled decisions, divide
false rejections by valid cases and false acceptances by invalid cases.
Report a rate only when its denominator is positive. Keep unlabeled cases
separate. A synthetic counterexample proves possibility.
Even exhaustive fixture coverage gives no production frequency without a
workload model. A proof of equivalence can resolve a question without a
sample quota.

Prefer the highest-level Action whose documented postcondition owns the goal.
Trace the first divergence between prediction and observation through the
caller and its children. Distinguish a source never attempted, a domain
miss, a valid measurement rejected downstream and an unverified effect.
When the evidence cannot distinguish these, add bounded diagnostics at
that boundary before changing behavior.

Reproduce the failure and vary the suspected cause independently. For
example, compare a shifted list under old and freshly measured coordinates
before widening a threshold. Check other paths sharing the failed assumption.
Repair the owning layer and retain regression cases for the class of failure,
including a nearby case that must still be rejected. Report related gaps
outside the authorized scope.

Classify the evidence before editing.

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

Run the applicable [robustness tests](#5-validate-robustness) and the checks
required by `Rules/AGENTS.md`, including real loader, schema,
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
