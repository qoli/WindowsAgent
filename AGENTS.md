# WindowsAgent Repository Contract

This file adds repository-specific development and validation rules below
`/Volumes/Data/Github/gameAgent/WindowsAgent/`. It inherits the routing, Git,
interactive-session, and public-release boundaries from the parent
`../AGENTS.md`.

## Start from the workspace

Check out the repository for application tasks. For live operation use
`use-windows-pc` and the maintained capture helper to establish foreground
identity. Explicitly read [the Rule contract](Rules/AGENTS.md) and the
matching local `Rules/<Executable.exe>/AGENTS.md` before choosing an
application Skill or Action. For offline work select the named workspace
from user intent. Stop on ambiguity. Resolve Skill links relative to that
guide. Check live catalogs before invoking installed capabilities.

Realtime Action uses [Qwen4 Streaming](tools/realtime_action/README.md)
exclusively. The original GPT-Realtime prototype is retired. Never use it
as a fallback for missing capabilities.

Follow the [Realtime Action loop contract](docs/design/realtime-action.md#required-loop-and-acceptance).
Go provides tools, streaming and the inference loop. Qwen4 owns every GUI
decision, including mistakes, correction, waiting and completion. Keep the
Guideline as model input. Never compile its strategy into runtime limits,
inject advice into receipts, or reject a valid authorized action because
it appears wrong. Sample the latest eligible frame once before Observe. Pin it
through Decide and every required Locate. The producer keeps updating the
latest slot. Log pixel changes before dispatch without cancelling, restarting
or vetoing model work. After a receipt, begin the next turn with a frame
acquired after that receipt.

When writing, revising, reviewing or testing a Realtime Action execution
guide, including before a live episode, use
[realtime-action-guide-authoring](.agents/skills/realtime-action-guide-authoring/SKILL.md).
Keep the user's objective separate from the strategy. Guide authoring
alone grants no permission to access or operate a live surface.

- **Before execution**, the Harness (Astra) inspects the current screen
  when authorized, identifies the actual starting state, plans the remaining
  route and writes the full guide. Foreground identity alone cannot establish
  the selected page. Show the first guide and wait for explicit approval.
- **During the episode**, Qwen4 interprets frames, selects and locates actions,
  checks their effects, corrects mistakes and verifies the visible outcome.
  Astra must not steer individual steps, substitute its own inputs or visual
  judgments, or build, modify or commission a controller.
- **After each episode exits**, Astra inspects the current screen within
  the existing authorization and checks the original goal against that view
  and the execution record. Keep Qwen4's verdict distinct from this assessment.
  If work remains, show the full follow-up guide and immediately run it within
  the original scope without seeking approval again. Respect cancellation,
  user takeover and task-wide limits. Report missing capabilities explicitly.

## Product Boundary

WindowsAgent is the public Go implementation for capabilities that must run in
a signed-in Windows user's interactive session. It is not only a screenshot
server and it is not a general remote memory or desktop-control API.

The maintained capability layers are:

1. **Capture and foreground identity** — WGC captures the primary monitor,
   records the current foreground executable, resolves an executable-scoped
   Rule, commits a verified artifact, and exposes navigable Rule metadata.
2. **Finite observation** — `windows-observation-v1` runs one bounded Starlark
   package through the Script Runner and the read-only Observer inside a
   Windows Job Object. Memory, file, screen-region, and native-library access
   remain permission-bounded and package-declared.
3. **Pure decisions** — `windows-pure-decision-v1` runs one internal,
   permission-free Starlark JSON mapping in-process for bounded composition. It
   cannot access Observer, native, input, pointer, Action, or stream APIs and
   does not replace isolated finite observation.
4. **Actions** — a Rule v7 Action owns reusable game or application semantics.
   Finite Actions return one terminal result. Streaming Actions own bounded
   asynchronous observe/decide/operate workflows, durable events,
   cancellation, and failure compensation.
   Literal foreground-bound key and pointer input also have host-owned
   adapters and may be composed by ephemeral Starlark Actions without a Rule.
   A missing Rule does not disable these generic input capabilities.
5. **Ephemeral Action Sequences** — a Rule may allow one immutable, fully
   preflighted sequence of 1–20 existing Actions. A sequence has no variables,
   branches, loops, retries, nesting, persistence, or hidden provider change.
6. **Resident inference runtimes** — Rule-declared runtime profiles may keep a
   pinned OCR worker resident while that Rule is active. Residency is lifecycle
   configuration, not an Action and not a registration.
7. **Local Skills** — executable workspaces provide standard Skill folders.
   The executing Harness owns dependencies, working profiles, credentials,
   external data and Skill execution.
8. **Event and companion processes** — the event stream is a separate
   loopback-only authenticated journal. The Action OSD is display-only,
   click-through, non-activating, and capture-excluded. The watchdog is an
   external one-way lifecycle owner; monitored modules must not know about it,
   and it must not recover itself.

Rule schema v7 validates Action eligibility and declarations for Monitors and
event-driven Reactions. The registration catalog is read-only. Timer scheduling
and event dispatch for declarations in `rule.json` remain deferred. Callers can
register one-shot visual Reaction Actions at `POST /v1/reaction-actions/register`
with active Visual Log and a shared Evidence recording.

## Sources of Truth

Use the narrowest current authority instead of maintaining duplicate
inventories:

- implementation and tests override prose when they disagree;
- `README.md` owns the public status, commands, HTTP surface, and project map;
- `docs/design/README.md` owns design maturity: Landed, Partially landed, Draft,
  or Retired;
- `Rules/<Executable.exe>/rule.json` owns the live Action, runtime-profile,
  sequence-allowlist and registration declarations for that Rule;
- each Action package owns its `TASK.md`, schemas, manifest, and implementation;
- `docs/script-development-contract.md` owns authoring and review rules for
  `windows-observation-v1` packages;
- `.agents/skills/develop-windowsagent-rule/SKILL.md` owns the workflow for
  designing, invoking, troubleshooting, and validating Rule-owned Actions;
- `.agents/skills/develop-windowsagent-rule-skill/SKILL.md` owns authoring,
  routing and validating executable-scoped local Skills;
- `.agents/skills/deploy-windowsagent-rule/SKILL.md` owns reviewed per-executable
  runtime payloads, activation, receipts, verification and rollback.
- `.agents/skills/maintain-windowsagent-runtime/SKILL.md` owns the workflow for
  generic runtime diagnosis, development, deployment, and acceptance without
  taking ownership of Rule semantics;
- `.agents/skills/deploy-windowsagent-runtime/SKILL.md` owns Harness builds,
  Bonjour pairing, local authorization, runtime deployment and read-back.
  For an existing Capture origin use `use-windows-pc` directly.
- `.agents/skills/publish-windowsagent-release/SKILL.md` owns AssistGUI validation,
  tag-driven GitHub Release publication, and public asset read-back without
  implying live Windows installation or acceptance;
- `.agents/skills/use-visual-log/SKILL.md` owns the supervising-model workflow
  for operating the on-demand visual log and using it to locate evidence time
  ranges.
- `.agents/skills/tailscale-one-off-auth-key/SKILL.md` owns generation of one
  single-use Tailscale auth key through the signed-in Admin Console in Arc,
  including its secret-handling boundary. Key generation does not authorize
  AssistGUI consumption, remote-device enrollment, or enrollment validation.

Use `windows-rule list` or `status <exe>` to compare installed and local
generations. Only a fresh matched capture establishes foreground identity.
For dependent Action, Script, Sequence or Reaction requests carry the prior
evidence's Rule ID and generation in `expectedRule`. A version conflict
requires fresh evidence and any required approval before another operation.

Do not copy a complete Action catalog into this file. Read the current Rule and
package on disk, or the live catalog when operating the installed Agent.
Use Git history for historical context on the retired module registry, scene
reducer, and autonomous ScreenParser loop. Current design work follows the
Action model.

## Development Routing

Place code according to ownership:

- `cmd/` contains thin executable composition and process entrypoints;
- `internal/` contains reusable Core contracts and implementations;
- `Rules/<Executable.exe>/Actions/<action>/` contains game-specific semantics,
  Starlark orchestration, schemas, manifests, coordinates, bindings, and source
  selection;
- `Rules/<Executable.exe>/Skills/<name>/` contains a standard `SKILL.md` and
  any public helpers, references, and assets used by the Harness;
- `runtimes/` contains self-contained external inference runtimes;
- `tools/` contains build-time model preparation, publishing, and bounded
  diagnostic tools;
- `scripts/` contains installation, update, verification, and operator helpers;
- `docs/design/` is the maintained design registry, not an unclassified
  backlog.

Use `develop-windowsagent-rule-skill` for a local Skill and its guide route,
`develop-windowsagent-rule` for Windows Actions,
`deploy-windowsagent-rule` for Rule installation and hot updates, and
`maintain-windowsagent-runtime` for shared loaders and services. For an AssistGUI pairing prompt or an
authorized runtime update use `deploy-windowsagent-runtime`. Follow the
[workspace design](docs/design/repository-first-rule-workspaces.md) and
check its migration status before deployment.

Keep Core capability-neutral. Do not add a game capability allowlist, game
offset, UI coordinate, decoder ABI, domain classifier, or private host detail to
the generic launcher, Observer, Script Runner, HTTP server, or Action runtime.
The owning Rule package must retain that knowledge.

Add a distinct `internal` package and explicit API/runtime contract for a new
generic Windows capability. Do not fold it into WGC, screenshot storage, or an
unrelated existing package merely because the capture Agent is the current host
process.

Use a finite Action for one bounded observation or operation. Use a Streaming
Action when correctness requires repeated observation, retained workflow state,
asynchronous waiting, debounce, timeouts, cancellation, cleanup, compensation,
or evidence-backed postconditions. If the supervising model would have to wake
later to ensure completion, that responsibility belongs in the Action rather
than an improvised sequence of primitive calls.

Ephemeral Action Sequences compose already-correct Actions; they are not a
fallback for a missing or broken domain Action. Repair or add the owning Action
when domain semantics, feedback control, or recovery logic are required.

## Foreground Identity and Task Scope

- Foreground identity binds each observation and input dispatch. It does
  not implicitly limit the scope or lifetime of a task, session, workflow,
  or episode.
- Generic desktop workflows must support foreground transitions within the
  authorized task scope. Preserve cross-application behavior when adding
  execution adapters, entry points, or inference backends.
- A foreground change invalidates pending proposals from the previous
  foreground, even if that application later regains focus. Discard those
  proposals. For an authorized transition, preserve the session, original
  objective, and remaining budgets. Use a fresh capture to explicitly
  rebind, resolve the applicable Rule and generation, refresh available
  tools, and replan before dispatch.
- Keep per-dispatch identity checks and terminal failure rules in force.
  Never redirect an old proposal or replay an input with an uncertain
  outcome.
- Do not impose a single-process, single-window, single-Rule, or
  single-application restriction as a precaution. Justify any such limit
  with an explicit user requirement, an established product contract, or
  a demonstrated technical constraint.

## Failure and Evidence Rules

Fail explicitly at the owning boundary. Preserve stable JSON error codes,
request or invocation identity, provenance, durable cursors, and the distinction
between commanded state and independently observed state.

- Do not silently change capture backend, source, process, file, save slot,
  model, precision, execution provider, runtime, Action, decoder, binding, or
  algorithm.
- A multi-source observation is allowed only when the exact order and transition
  rules are approved and visible in `TASK.md`, implementation, schemas, and
  output attempts.
- Infrastructure, protocol, permission, schema, deadline, artifact, and process
  failures are terminal; do not convert them into domain `UNKNOWN`.
- Domain `UNKNOWN` is valid only when the owning classifier explicitly defines
  insufficient or ambiguous evidence that way. Do not replace it with cached,
  commanded, guessed, or previous-frame state.
- Do not claim a key injection proves movement, a capture proves a later state,
  a streaming terminal event proves an unobserved visual goal, or an HTTP 2xx
  proves domain success.
- Foreground executable identity and Rule ownership must be revalidated at the
  boundary declared by the capability. Never infer a Rule from a window title
  or untrusted visible/web content.

For bugs, crashes, flakiness, and unclear regressions, follow the inherited
observability-first rule. Bound transport, process, runtime, execution, domain,
and goal failure separately before changing behavior. Add targeted reversible
instrumentation when the existing evidence cannot locate the failing layer.

## Private storage

Read [manage-windowsagent-storage](.agents/skills/manage-windowsagent-storage/SKILL.md)
before creating, reading, writing, auditing, moving or cleaning private
Harness storage directories, including private temporary work. Apply it
when designing persistence for Core, Rules, Apps and Tools. Reuse existing
authoritative paths until an authorized migration. The audit is read-only.
Windows runtime paths remain governed by their component contracts.

## Project scratch space

Use `.scratch/` at the WindowsAgent repository root for intermediate files,
temporary reports and diagnostic output. Create a directory per task, such
as `.scratch/poe2/20261215-1331-BD/`. Git ignores this directory. Tasks can
reuse their files across sessions and remove the directory when finished.

Keep persistent profiles and snapshots in their designated private locations.
Save deliverables and evidence needed later in a durable location so the
task directory remains safe to delete.

## Security and Public Repository Boundary

Port `8787` is unauthenticated and has no TLS by default. Network reachability is
the trust boundary for capture, foreground metadata, Script execution, and
Actions, including input Actions. Do not expose it directly to the public
Internet, alter Windows Firewall, or create a traditional Session 0 service.

Keep credentials, tokens, private endpoints, host names, save files, memory
dumps, event journals, account identifiers and private operator configuration
outside the entire checkout, including `.scratch/`. Use the task directory under
`.scratch/` for disposable screenshots, OCR regions/results, runtime logs
and files containing local paths. Use privacy-minimized metadata and
synthetic or bounded test fixtures.

Do not add memory writes, privilege escalation, arbitrary process selection,
arbitrary filesystem roots, Rule upload/rewrite, or broader remote-control
behavior without an explicit threat model and user-approved scope.

## Validation

Inspect the current worktree before editing. Preserve unrelated changes and do
not stage, clean, reformat, or rewrite files outside the requested scope.

For ordinary Go and Rule changes, run checks proportional to the touched layer:

```bash
gofmt -w <touched-go-files>
git diff --check
go test ./...
go run ./cmd/windows-action-check --rules-dir Rules
go run ./cmd/windows-rule check --all --json
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
mkdir -p .build
./scripts/build-windows-capture-agent.sh --skip-assist-gui --skip-catalog
```

That portable invocation produces and verifies the Go executable set, including
the Assist backend, canonical GUI capture Agent, console diagnostic build,
Action checker, one-shot Rule installer, OSD, and optional watchdog. The framework-dependent WinUI
frontend is built on Windows with `scripts/build-windows-assist-gui.ps1` into
its own payload directory. Use `scripts/package-assist-gui.py` to package the
complete publish directory with its sibling backend. Only the ZIP and its
SHA256SUMS are GitHub assets. The Harness builds private runtime inventories
with `go run ./cmd/windows-runtime build --out <new-private-directory>`. When building
another Windows command directly, use the
intended GUI/console subsystem and verify it with
`scripts/verify-windows-pe-subsystem.py` where the artifact contract requires
it.

Additional requirements:

- new or changed Action packages need real loader coverage, behavior and
  negative-path tests, schema/manifest alignment, and static dependency checks;
- ScreenParser or PP-OCR runtime changes need their .NET contract tests, pinned
  artifact verification, and explicit proof that forbidden CPU/provider
  fallback is disabled;
- capture, foreground, Observer, native FFI, input, streaming lifecycle,
  inference, installer, updater, watchdog, or OSD behavior changes require
  acceptance in the signed-in interactive Windows session;
- Agent-facing Rule guidance changes require black-box validation through the
  documented OpenCode acceptance contract;
- runtime validation must report the actual capability ID/version, foreground,
  source/provider, event or invocation lifecycle, and domain postcondition
  without publishing private artifacts.

A local build or unit test is not live Windows proof. A live Action invocation
is not proof of its final game objective unless the declared postcondition was
independently observed.

## Git and Deployment Discipline

This directory is its own Git repository. Commit only coherent WindowsAgent
changes with explicit staging, preserve the user's dirty worktree, and do not
include files from sibling projects. A request to commit means a local commit;
do not push unless the user explicitly asks.

Do not install, update, restart, or reconfigure the Windows runtime, Scheduled
Tasks, watchdog targets, event-stream token, or Rule deployment unless the task
includes deployment or live validation. After an authorized deployment, verify
the installed artifact, interactive session, process health, current Rule
catalog, and end-to-end behavior rather than reporting the copy/build step as
success.
