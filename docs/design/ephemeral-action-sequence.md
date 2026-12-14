# Ephemeral Action Sequence

## Status

**Landed.** Rule schema version 7, model-facing strict JSON schema generation,
complete preflight, sequential finite and inline streaming child execution, a
single durable parent correlation chain, Rule-scoped exclusion, external
cancellation, and Action OSD projection are implemented and tested.

## Purpose

`windows-ephemeral-action-sequence-v1` executes a small, disposable plan
without creating an Action package or persisting an executable definition. It
is a Host runtime, not a Starlark program and not a general workflow language.

The model submits one immutable JSON AST:

```json
{
  "ruleId": "EliteDangerous64.exe",
  "steps": [
    {"action": "elite-dangerous/ui-control", "inputs": {"control": "UI_Down"}},
    {"action": "elite-dangerous/ui-control", "inputs": {"control": "UI_Select"}}
  ]
}
```

The contract permits from one through twenty steps. Each step contains exactly
one existing Action ID and one literal JSON input object. Variables, output
references, branches, loops, nesting, and mutation do not exist. Because the
strict model-tool format requires every declared property, an optional Action
input is represented as nullable: `null` is canonicalized back to omission
before package validation, preserving the Action's ordinary default behavior.

## Declaration and model schema

Every Rule schema version 7 descriptor explicitly declares the allowlist:

```json
{"ephemeralActionSequence":{"allowedActions":["game/action"]}}
```

An allowed Action must use a Core-owned runtime. A streaming child must be
linear and interruptible. Unknown, duplicated, unsupported, loop, or
non-interruptible streaming entries invalidate the Rule. An empty allowlist
disables sequence schema generation for that Rule.

`GET /v3/rules/{rule-id}/action-sequence-tool` loads every allowed Action's
package input schema and returns the strict function declaration
`run_action_sequence`. Its `steps` array has `minItems: 1`, `maxItems: 20`, and
one discriminated branch per allowed Action. This makes the accepted Action
IDs and their exact inputs visible to the model before generation.
Rule-internal Actions are never candidates. The installed tool pins one
generation for all package schemas. It returns `X-Rule-Generation` and
requires `expectedRule.id` and `expectedRule.generation` as single-value
enums in the generated arguments. A direct request may omit the precondition
for independent work. A mismatch is rejected before acquiring sequence
ownership or starting any child.
For a Rule whose allowlist is empty, the tool endpoint returns the explicit
`action_sequence_unavailable` response instead of treating the undeclared
capability as an internal server failure.

## Execution

`POST /v1/action-sequences/invoke` validates the complete request, canonical
Rule identity, allowlist, child lifecycle, and every package input schema
before the first child can cause an effect. There is no partial preflight and
no alternate provider or compatibility path.

At each step the host rechecks public exposure, Rule ownership and current
allowlist membership before dispatch. Revoking a future step stops the
sequence at that step. One immutable Rule snapshot supplies the package
contents and runtime profiles for every preflight, step and nested dispatch.
The start record includes the Rule generation. Each step records its runtime
and the SHA-256 of its admitted package and, when applicable, its profile.
A new request selects the current publication. Revocation leaves prior
effects intact.

One sequence owns its Rule until terminal state. Another sequence, a normal
Action invocation, or an already active streaming Action for that Rule causes
an explicit conflict. Children execute strictly one at a time and the first
failure stops the sequence.

The sequence is the only public invocation. A streaming child runs inline on
the parent context with a Sequence reporter; it does not create another
addressable invocation or write a second lifecycle chain. Every record uses the
parent session and correlation ID. A per-step `childExecutionId` provides
provenance without implying an invocation API resource.

The sequence uses the ordinary invocation watch/status/stop surface and emits:

- `action.sequence.started` with the immutable step count;
- `action.sequence.step.started`;
- `action.sequence.child.output` for every completed child;
- `action.sequence.child.event` wrapping each streaming child event with its
  step, Action ID, child execution ID, event type, and original payload;
- `action.sequence.step.completed`.

The parent then emits exactly one ordinary terminal event. Stopping the parent
cancels the active streaming runner through the shared context and waits for it
to return before the parent becomes `CANCELLED`. Child plugin code cannot emit
Host lifecycle or terminal events.

The submitted AST exists only in the live invocation while it runs and is
cleared at terminal state. Durable operational events and original child
outputs remain in `action.runs`; the executable sequence definition is never
written there.

The Action OSD treats the parent as one display session. A step-start event
selects the current child Action and displays `Step n/total`; a wrapped
`action.activity` supplies the child activity text. Only the parent terminal
event controls the final OSD state.

## Deliberate limits

- no crash recovery or resume;
- no concurrent children;
- no data flow between steps;
- no condition, loop, retry, compensation, or nested sequence;
- no loop or non-interruptible streaming child;
- no persistence or later replay of the executable definition.
