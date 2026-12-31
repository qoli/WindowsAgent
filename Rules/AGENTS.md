# WindowsAgent Rule and Action Engineering Contract

This file governs development below `Rules/`. It inherits the repository-wide
architecture, security, validation, Git, and deployment rules from
`../AGENTS.md`.

Its primary subject is how a high-level execution Agent turns game or
application intelligence into Rule-owned Actions. It also explains how each
executable Rule's `AGENTS.md` participates in live operation, but it does not
own, review, prescribe, or duplicate the executable-specific contents of those
documents.

## Two-Layer Intelligence Model

WindowsAgent separates intelligence by response time and responsibility.

### High-level execution Agent

The high-level Agent works at model-turn latency, commonly around ten seconds
once reasoning, tool calls, capture, transport, and response time are included.
It owns:

- user intent, target choice, and long-horizon task planning;
- discovery of the current foreground Rule and its live capabilities;
- selection and composition of the highest-level verified Actions;
- recognition of capability gaps;
- evidence collection and failure analysis;
- design, implementation, testing, deployment, and repair of Actions when the
  task authorizes maintenance;
- supervision of running Actions through their durable streaming evidence; and
- independent confirmation of domain and user-goal outcomes.

The high-level Agent must not act as a millisecond- or subsecond game-control
loop. Repeatedly alternating one screenshot, one model turn, and one primitive
input is too slow to own movement, aiming, UI transitions, transient hazards,
or any other time-sensitive feedback process.

### Action fast-response layer

An Action is the local executable game capability. It owns the behavior that
must continue correctly between high-level Agent turns, including:

- bounded observation and input;
- repeated observe-decide-operate cycles;
- animation, loading, movement, or state-transition waiting;
- retained phases, observations, counters, trends, and control ownership;
- timing, debounce, bounded retry, and timeout policy;
- cancellation and input release;
- cleanup and failure compensation; and
- evidence-backed terminal postconditions.

The intended control flow is:

```text
high-level Agent understands the goal
    -> discovers an existing Action or identifies an Action gap
    -> designs, builds, tests, and deploys the owning Action when authorized
    -> invokes the Action through the live Rule
    -> observes its streaming evidence and terminal state
    -> verifies the independent domain and user-goal outcome
```

The high-level Agent provides adaptable intelligence. Actions are the compiled,
bounded, observable form of that intelligence at gameplay speed.

## Action Ownership Test

Before composing primitive inputs or beginning a multi-step interaction, decide
which layer owns the complete postcondition.

An **Action gap** exists when no current Action owns the requested capability's
complete, evidence-backed result. Create or extend an Action when any of these
conditions apply:

- completion needs more than one observe-decide-operate cycle;
- an operation cannot confirm its own result in the same bounded call;
- correct reaction time is shorter than the high-level Agent's turn cadence;
- execution must wait for an animation, transition, movement, loading phase, or
  external state change;
- prior observations, trends, counters, leases, or other state must survive
  across samples;
- correctness needs a timeout, bounded retry, debounce, cancellation, cleanup,
  input release, or compensation contract;
- a stable domain capability would otherwise require repeated or conditional
  primitive calls by the high-level Agent;
- another workflow or sequence should reuse the capability; or
- success depends on observed domain evidence rather than proof that an input
  was sent.

Use this decisive rule:

> If the high-level Agent must wake in a later model turn to ensure that the
> current operation completes correctly, that responsibility belongs inside an
> Action.

When operation alone was requested, identifying a gap does not authorize source
changes or deployment. Report the missing Action contract. When maintenance is
authorized, implement the smallest Action that owns the semantics and validate
it locally. Deployment and live acceptance require corresponding task scope.
Report pending live checks when they are outside that scope.

## How to Split Actions

Split at a stable domain capability with one clear owner and one verifiable
postcondition. Do not split by source-file size, number of key presses, or
convenience of the current task.

Use these layers deliberately:

1. **Primitive input Action** — performs one bounded key, hold, throttle,
   pointer, or other physical operation. Completion proves execution only, not
   that the game accepted the effect.
2. **Finite observation Action** — obtains one bounded current observation and
   returns structured evidence without retained temporal state.
3. **Finite composite Action** — combines finite Actions into one bounded
   semantic result whose complete postcondition can still be returned by the
   same call.
4. **Linear Streaming Action** — owns an asynchronous or repeated
   observation-and-control lifecycle with explicit phases, interruption,
   cleanup, and terminal evidence.
5. **High-level task** — retains long-horizon intent, strategy, target choice,
   and composition of independent capabilities in the execution Agent rather
   than one oversized Action.

A useful Action resembles a reusable game skill. A raw key press is normally
too small to own a domain result; completing a whole campaign or open-ended
strategy is too large to be one bounded Action.

Prefer the highest-level existing Action whose declared postcondition owns the
goal. Do not reconstruct it from primitives. An Ephemeral Action Sequence is
appropriate only for a fixed, disposable ordering of already-complete Actions.
It must not hide a missing feedback loop, stateful decision, timeout, retry,
cleanup, compensation, or domain postcondition.

Avoid oversized Actions that combine unrelated goals. A well-bounded Action
should have:

- one stable capability identity;
- explicit inputs chosen by the caller;
- one owned postcondition at the declared evidence layer;
- bounded resources and time;
- explicit cancellation and cleanup when it can remain active;
- structured failure modes; and
- evidence sufficient to diagnose and improve that capability independently.

## Action authoring principles

Apply these rules to new and existing Actions. Start with one sentence naming
the authorized target, permitted effects, evidence of completion and what
remains knowable after interruption. Example limits belong to their packages.

### Optimize end-to-end reliability

Maximize the probability of correctly completing the authorized objective
within its time, resource and risk limits. Hold the objective, workload and
success criteria fixed when comparing designs. Count a wrong effect or a
false success claim as a failure even when every check passed. A justified
stop can protect the user while leaving the objective unfinished.

Authorization, foreground and target identity, Rule generation, permissions
and required proof of effects remain hard constraints. Respect any explicit
risk ceiling. Never invent a risk allowance or trade a mandatory safeguard
for throughput.

Every check can fail. Evaluate an optional check against the same workflow
with the other checks in place. Count the wrong outcomes it uniquely
prevents and the correct completions it costs. Include time spent checking,
evidence that expires during the delay, recovery and downstream work lost
to a stop. Weigh consequences as well as counts. A plausible hazard alone
does not establish that another blocking check improves the outcome.

Use the strongest available evidence proportionate to the decision. A proof
of redundancy or a reproducible counterexample can settle a design question
without estimating a production rate. Label assumptions and unknowns.
Missing statistics create no new runtime prerequisite.

For a sequence that requires every step, multiply each step's probability
of success **conditional on all preceding steps succeeding**. For fallback,
count the extra completions among cases where the primary actually returned
an eligible miss. Shared detectors and repeated observations can fail
together. Do not multiply standalone rates without evidence of independence.

### Model the external system

Every Action relies on a model of the application. Before adding a condition,
exception, threshold or retry, identify the assumption it depends on and
check it against evidence. When an Action fails, find the first prediction
that disagreed with observation. Investigate that assumption wherever the
workflow relies on it.

Describe the states that matter to the goal, what changes them and how to
distinguish them. Compare different observations of the same state and
similar observations of different states. A feature that appears in one
successful run is a candidate for investigation. Establish when it remains
stable, when it disappears and what else can produce it.

Separate the fact being established from the channel used to observe it.
For example, a hidden keyboard panel establishes nothing about the contents
of a controller inventory unless the application makes one depend on the
other. A missing signal proves absence only when the observation covers
every relevant way the target could be present.

**Evidence compatibility.** Compare observations against the expected
transition for the same target. A previously unknown field becoming known
adds information. Check it against established facts. Losing a reading
leaves a gap. Two unknown readings prove no stability. A known occupied
slot becoming empty may contradict an unchanged inventory or confirm an
authorized removal. Only the decision that depends on the missing fact
needs to wait or stop. Respect shared preconditions and observation budgets.

**Decision equivalence.** Compare the properties that determine the claim
or effect. If two measurements still identify the same unique target and
produce the same valid input under the current mapping, a raw coordinate
difference alone cannot justify rejection. Equal coordinates alone cannot
prove identity. Retain exact comparisons where equality is itself required,
such as a generation binding.

Choose evidence by the consequence of a wrong decision. A read may return
verified fields with explicit gaps. A reversible adjustment needs a way to
observe its effect and recover. An irreversible operation needs fresh proof
of the authorized target and terms before dispatch. Apply each requirement
at the decision it protects. Continue independent, authorized observations
when an input is unsafe and the observation budget permits.

### Resolve conflicts in order

1. **Authorization and safety.** Check target, foreground, Rule generation,
   scope and control ownership at the required boundaries. On loss of authority,
   stop new task operations. Only perform authorized cleanup or compensation.
2. **Evidence and effects.** Freeze potentially duplicate commands when
   evidence conflicts or a command may have taken effect. Continue observation
   only under an explicit bounded policy. On exhaustion report the uncertainty.
3. **Failure scope.** Isolate a fault only if other results remain valid.
   Stop all work that depends on a lost shared precondition.
4. **Reliability and cost.** Among designs passing the first three checks,
   compare correct completion, residual risk and cost across the workflow.
   Reuse the smallest complete capability and remove redundant dependencies.

Stopping input, ending observation and declaring failure are separate decisions.
A lower priority cannot waive a higher one.

### Ten principles for design and review

1. **Atomicity.** Own one independently testable result through a safe handoff.
   Selecting a stash tab can succeed with a verified selection and unsupported
   layout. Requiring a full snapshot or returning after an unverified arrow
   press both miss the boundary. Split where the caller can safely pause.
   Keep timing-critical steps under one streaming owner. Atomicity does not
   guarantee rollback of external effects.
2. **Decision ownership.** The supervisor selects targets and acceptable cost.
   The Action checks identity and acts within that choice at local speed.
   Reject a swapped item. Never add nearby items to an approved sale. Return
   decisions that change scope or price authority to the caller.
3. **Composition.** Reuse same-Rule children with matching postconditions.
   Expose standalone navigation when callers can establish its preconditions.
   Keep a measured scroll step internal when it needs the parent's prior
   viewport. Do not publish every helper or duplicate navigation in each flow.
   Decide reuse by contract and exposure by safe independent invocation.
4. **Minimum dependencies.** For each blocking check identify the contract
   obligation it enforces or its [marginal benefit](#optimize-end-to-end-reliability).
   If valid evidence can independently establish the result when the check
   fails, allow that path through callers, children and readers. Keep hints
   advisory unless their failure invalidates the decision. A quoted sale
   needs price evidence. A direct NPC sale can omit price OCR. Separate
   modes when removing a dependency changes the promise.
5. **Fault tolerance.** Define the variation that preserves the answer and
   the nearest change that invalidates it. Account for measurement error,
   content, layout and timing. Derive tolerances from target geometry,
   observed variation and competing targets. A fixed layout alone cannot
   justify exact pixel equality. When geometry changes, discard stale
   coordinates. Where the contract permits, reacquire the target and verify
   identity and coverage within budget. A shifted list may remain readable
   while a newly clipped row invalidates a complete count. Specify evidence
   precedence, prohibited inputs, deadline and exhaustion outcome.
6. **Safe retries.** Budget observations and commands separately. An already
   open backpack needs no toggle. A pending sale may permit more observations
   but no second click. Replay only when explicitly permitted, within budget
   and proven safe with fresh evidence. A missing response leaves the
   effect unresolved. Never infer permission to launch again from an internal retry.
7. **Fault isolation.** A snapshot may mark an item unresolved and coverage
   partial while retaining verified entries. Do not use unresolved geometry
   for withdrawal or claim complete totals. If the process or page identity
   changes, stop dependent work. Preserve partial results only where the
   schema supports them and declare their remaining valid uses. For batches,
   identify which later items depend on a failed step and where verified
   progress permits safe continuation or resumption. Assess complete batches
   and verified items out of all planned items separately.
8. **Evidence validity.** Bind transient identity and geometry to the same
   frame. Recheck volatile conditions after slow work or meaningful transitions.
   A declared save-file result can describe the last save. It cannot authorize
   a current transfer. If a different source cannot prove the required claim,
   reject it even if it is available. Apply the source policy below.
9. **Safe termination.** Assign one controller per resource and phase.
   Define transfer, release, expiry, cancellation and failure compensation.
   During verified stellar escape a child may need to retain outward thrust
   while overheating persists. An unconditional parent throttle reset would
   defeat it. Release held inputs and apply only the current phase's authorized
   safety policy. Preserve both the original error and any cleanup failure.
10. **Verifiability.** Match claims to evidence. A click primitive may prove
    injection. Opening a backpack requires a visible backpack. Never infer a
    sale from an intent event or HTTP success. Keep optional diagnostics
    independent, but withhold success if required evidence is missing. Name
    who verifies any remaining application or user goal.

On loss of contact, retain the invocation ID and cursor. Recover the original
event history where supported before considering further operations. Silence
does not prove termination. If item one was verified sold and item two has
only an intent event, preserve the first result and mark the second unresolved.
Do not claim item three was untouched without evidence that execution stopped
before it. Reconcile effects after control returns. Never replay the batch.
Uncertainty describes evidence and does not add a runtime terminal state.

## Designing a New Action

Design the contract before choosing implementation details.

1. **Bound the capability.** State the exact domain operation or observation,
   the caller-owned inputs, preconditions, success condition, unsupported scope,
   and privacy boundary.
2. **Define the evidence.** Apply the [external system model](#model-the-external-system).
   Identify which observations prove progress, rejection, safety and completion.
   Distinguish commanded state, observed effects and unresolved alternatives.
3. **Choose the execution type.** Use finite return completion only when one
   bounded call owns the complete postcondition. Use a linear Streaming Action
   for repeated or asynchronous control. Keep open-ended intent with the
   high-level Agent.
4. **Choose the owning runtime.** Select the runtime whose loader and execution
   contract match the capability. Different runtimes use different manifest
   schemas; never force every package into one template.
5. **Find the dependency seam.** Reuse same-Rule Actions whose postconditions
   already match the required child capabilities. Do not call across Rules,
   duplicate an existing classifier or input implementation, or substitute a
   lower primitive for a failed semantic child.
6. **Specify failure ownership.** Define terminal infrastructure failures,
   domain `UNKNOWN`, bounded transient errors, retry eligibility, cancellation,
   cleanup, and compensation before implementing the happy path.
7. **Define schemas and events.** Close and bound inputs, outputs, and events.
   Preserve provenance, phase, decision, and evidence needed by another Agent to
   understand execution without reverse-engineering logs or code.
8. **Implement at the owning layer.** Game-specific coordinates, bindings,
   classifiers, state machines, and source selection remain in the Rule Action.
   Generic execution belongs in Core only when it is capability-neutral and
   reusable across Rules.
9. **Test false acceptance and false rejection.** Pair variations that must
   preserve the result with similar cases that must change or withhold it.
   Check both reader and composed behavior, including source order and
   effects. Validate contract loading, schemas, dependencies, transitions,
   timeouts, cancellation, cleanup, compensation and conflicting evidence.
10. **Validate live behavior within scope.** For authorized live acceptance,
    verify the exact installed package/runtime, obtain
    a fresh matched capture and live catalogs, invoke the Action, follow its
    events, and independently verify the domain and user-goal postconditions.

Do not invent a success condition when the game behavior is not yet understood.
Collect targeted evidence first, then define the smallest stable Action.

## Streaming Evidence Contract

Streaming events are the high-level Agent's primary view into a running fast
Action. They must form a bounded, structured, causally ordered execution
timeline rather than an unstructured debug transcript.

A Streaming Action should expose, when relevant:

- invocation, Rule, Action, correlation, and child execution identity;
- current phase and phase transition;
- fresh observation and its source, capture time, model/provider, or file
  provenance;
- classifier result, uncertainty, and contradictory or missing evidence;
- Gate decision and the reason it passed, waited, or failed;
- requested control, completed command, and retained control ownership;
- explicit separation of commanded and observed state;
- counters, trends, sample cadence, elapsed time, and remaining bounds;
- skipped transient samples and the exact bounded policy authorizing them;
- registered, executed, failed, or cleared cleanup and compensation; and
- terminal postcondition evidence or the smallest complete structured failure.

Emit semantically useful transitions and samples. Do not flood the durable log
with raw pixels, private content, redundant unchanged state, or prose that
cannot be validated. Reference bounded evidence artifacts when later review
requires them.

Streaming completion is not self-authenticating. The terminal state must be
supported by the Action's declared postcondition, and any goal requiring an
external visual or structural confirmation still needs fresh independent
evidence after the relevant state has settled.

Preserve these acceptance layers separately:

1. **Transport** — the request reached the current Agent.
2. **Runtime** — the Action reached a declared terminal state.
3. **Execution** — its observation, command, or child capability produced the
   declared result.
4. **Domain** — current evidence proves the game or application accepted it.
5. **Goal** — the user's complete requested outcome is confirmed.

HTTP success, input injection, Action completion, sequence completion, domain
acceptance, and user-goal success are not interchangeable claims.

## Rule workspace

Each executable has one application workspace. Only the Windows execution
dependencies belong in its runtime payload.

```text
Rules/<CanonicalExecutable.exe>/
|-- rule.json
|-- AGENTS.md
|-- Skills/
|-- Tools/
`-- Actions/
    `-- <action-package>/
```

`rule.json` is the executable registry. It owns runtime profiles, Action IDs and
paths, execution declarations, registration eligibility, the Ephemeral Action
Sequence allowlist, and explicit registrations. A directory below `Actions/`
is not a capability unless the current `rule.json` declares it.

Action IDs are global capability identity and must remain canonical and unique
across Rules. Action paths stay below the owning Rule's `Actions/` directory.
Every Action explicitly declares return or stream completion and an explicit
`registrableAs` list, including an empty list.

An omitted `exposure` is `public`. `exposure: "internal"` keeps an
implementation Action available to same-Rule composite and streaming child
calls while excluding it from public catalogs, direct invocation, v1 Script
projection, registrations, and Ephemeral Action Sequences. Internal Actions
must declare an empty `registrableAs` list.

`registrableAs` declares eligibility for registrations in `rule.json`. An empty
`registrations` object leaves the Rule's read-only registration catalog empty.
Timer scheduling and event dispatch for these declarations remain deferred.
The [Reaction Action API](../docs/design/reaction-action.md) accepts explicit
one-shot visual watches and validates both Actions against the foreground
Rule's public Action catalog.

Runtime profiles configure lifecycle for a runtime used by Actions. Residency
does not create an Action, registration, timer, event producer, or permission to
invoke anything.

Use the loader and contract owned by the declared runtime. Observation,
composite/streaming Starlark, key input, pointer input, PP-OCR, and external
inference runtimes intentionally have different manifest shapes and validation
paths. A Rule catalog declaration alone does not prove that Core owns the
runtime, that the unified launcher supports it, or that it passed live
acceptance.

## Local guidance and Skill routing

Check out the repository first. The Harness explicitly opens this contract
and `Rules/<Executable.exe>/AGENTS.md`. Never depend on implicit nested
instruction discovery. Read the guide for the selected application only.
Preserve unrelated guides when editing source.

For live work resolve the configured PC, check health and obtain a fresh
capture through the maintained helper. Match the complete foreground
executable to exactly one local directory case-insensitively and keep its
canonical spelling. For Rule operations require a matched installation
and the corresponding Rule ID. Never infer an executable from a window
title, old image or path fragment. Never treat remote text as a file path.

For offline analysis the named application and user inputs can select
the workspace without a PC. Follow the guide's relative Markdown links
to `Skills/<name>/SKILL.md`. Inspect local frontmatter for other options.
A Skill owns Harness reasoning and tools, while an Action owns bounded
Windows execution. Use `Tools/`, `Tests/` and `Docs/` as needed.
Keep profiles, tokens and private outputs outside the checkout.

Consult the installed Action, Script, runtime and sequence catalogs as
needed. Missing local knowledge requires the corresponding checkout.
Missing Windows capabilities require an authorized deployment. Never
infer compatibility from filenames or deploy as a side effect of normal
use. Recheck the foreground, installed version and catalogs after an update.

Run `go run ./cmd/windows-rule status <exe> --json` from the repository root
to compare local and installed generations. `list` covers the union of both
sets. Keep local-only analysis offline. For a remote-only installation,
obtain the corresponding checkout before using its application guidance.
If generations differ, verify compatibility before relying on a contract.
Stop state changes when compatibility is uncertain.

A matched capture names `rule.schemaVersion` and `rule.generation`. Require
a matching catalog generation. For dependent operations send the reviewed
identity in the top-level `expectedRule` object, with `id` and `generation`.
The host must advertise `supportsExpectedRule` in its installed status. On
`409 rule_generation_conflict` preserve the expected and actual identities.
Discard stale decisions, refresh evidence and obtain any required approval
again. Never replay the rejected operation automatically.

Use `develop-windowsagent-rule` for Actions, `develop-windowsagent-rule-skill`
for Skill authoring and `maintain-windowsagent-runtime` for the platform.

## Failure and Fallback Policy

Failure must remain visible at the layer that owns it.

- Do not silently change Rule, Action, source, process, file, save slot, model,
  precision, provider, runtime, binding, decoder, coordinate strategy, or
  algorithm.
- Infrastructure, protocol, permission, schema, deadline, artifact, process,
  and dependency failures are terminal. A narrowly declared workaround may
  skip a specific transient sample within an authorized phase while preserving
  the underlying error. Record each skip, bound total attempts and time, and
  fail on exhaustion or any unlisted error. A skipped sample proves nothing.
  This never permits retrying a failed invocation or bypassing permissions,
  protocol, schema, process identity or deadline checks.
- Domain `UNKNOWN` represents an owning classifier's valid insufficient or
  ambiguous evidence. Within a declared observation budget, an inconclusive
  sample may permit another read. Prior evidence may reveal contradictions
  but cannot fill gaps in a required fresh result. Never convert infrastructure
  failure to `UNKNOWN` or substitute commanded or guessed state.
- Multiple observation sources are allowed only when their order and transition
  rules are explicit in the package task, implementation, schemas, tests, and
  output attempts. In a primary-first mode, attempt the primary independently.
  Never require a fallback detector, optional hint or input-only check to pass
  before that read. Only an actual, declared domain miss from the attempted
  source may advance to the next source. Record the observed reason and limit
  the resulting claim to what that source proves. Infrastructure failure
  cannot trigger fallback. A same-source runtime workaround
  grants no authority to switch sources.
- A failed Action must be repaired at its owning layer. Do not complete the goal
  through improvised high-level UI control while leaving the known defect in
  place.

## Validation and Deployment

Use [deploy-windowsagent-rule](../.agents/skills/deploy-windowsagent-rule/SKILL.md)
to compare and publish one reviewed runtime payload. Local-only edits need
no PC write. Preserve installed Rules outside the deployment scope. Keep
binary and external runtime changes separate from ordinary hot updates.

Inspect the worktree first and preserve unrelated Rule and Core changes. Validate
the exact runtime and package type instead of assuming one universal Action
format.

The baseline Rule checks are:

```bash
git diff --check
go test ./...
go run ./cmd/windows-action-check --rules-dir Rules
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
mkdir -p .build
./scripts/build-windows-capture-agent.sh --skip-assist-gui --skip-catalog
```

Add targeted loader, schema, dependency, behavior, event, cancellation,
compensation, and negative-path tests for the changed Action. Run the runtime's
own contract tests and publisher checks for external inference packages.

Test contrasting starting states, including an already satisfied target when
applicable. Assert command counts as well as results. Cover the last permitted
sample, budget exhaustion, stale identity, interruption before and after an
effect, isolated versus shared failure, and parent/child cleanup as applicable.
For Agent-facing Rule guidance changes follow the
[OpenCode black-box contract](../docs/testing/opencode-black-box-acceptance-contract.md).

Runtime behavior must be validated inside the signed-in interactive Windows
session. Deployment proof requires more than copying files:

1. verify the authorized generation and deployment receipt or runtime hashes;
2. verify the transactional replacement completed without an unintended task
   restart;
3. request a fresh capture and confirm the expected matched Rule;
4. reread local guidance and refetch the live Action, runtime and sequence catalogs needed by the
   task;
5. invoke the changed Action and follow its complete terminal evidence; and
6. verify the independent domain and user-goal postconditions.

Do not publish or commit screenshots, save files, memory contents, OCR regions
or results, event journals, credentials, tokens, private endpoints, host names,
local paths, account identifiers, or raw runtime logs. Keep validation evidence
privacy-minimized while retaining capability identity, version, provider,
foreground, invocation, cursor, terminal state, and postcondition result.
