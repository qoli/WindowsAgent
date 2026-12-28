# Repository-first Rule workspaces

**Landed.** The Harness reads executable workspaces from Git. Windows
runs verified v7 generations and checks optional version preconditions
before admission. Companion has been retired.
See the [design registry](README.md) and [Capture contract](capture-json-rule-navigation.md).

## Decision

Start a new Harness by checking out the repository. Each
`Rules/<Executable.exe>/` directory is the complete workspace for one
application. Deploy only the files its Windows runtimes need. The Harness
can use application knowledge while the game and PC are offline.

```text
Git repository
   |
   | checkout
   v
Harness + working repository                         Windows PC
   |                                                   |
   +-- read AGENTS.md, select Skills, run Tools        |
   +-- develop and test Actions                        |
   +-- build one Rule payload --- SFTP + Execution --->+-- install and activate
   +-- inspect, invoke, watch ---- Capture API -------->+-- resolve and run Actions
   +<------------------------- results and evidence ---+
```

| Owner | Authority |
| --- | --- |
| Git repository | Shared source, guidance, tests and development history. |
| Harness | User intent, local Skill execution, development, deployment when authorized, and independent verification of outcomes. |
| WindowsAgent | Current foreground identity, installed capabilities, admitted execution versions, observation, input and lifecycle evidence. |

The same Harness can develop a capability and later consume it. An ordinary
operation request grants no permission to deploy. A local change can be
useful before any PC receives it. The installed catalog determines what the
PC can actually run.

Working profiles, credentials, OAuth, API clients, dependencies and private
outputs stay with the executing Harness. Keep secrets and private state
outside the public checkout and payload. Git distributes shared source.
Filesystem sharing between Harness sessions remains an operator choice.
WindowsAgent provides no profile synchronization, Skill registry or
replacement download service.

## Workspace and routing

```text
AGENTS.md
.agents/skills/                       shared Harness workflows
Rules/
  AGENTS.md
  PathOfExileSteam.exe/               example workspace
    AGENTS.md
    rule.json
    Skills/
      poe2-market/SKILL.md
      poe2-player-profile/SKILL.md
      poe2-skill-links/SKILL.md
    Actions/
      inventory-scan/
        TASK.md
        manifest.json
        main.star
        input.schema.json
        output.schema.json
    Tools/
    Tests/
    Docs/
```

Each workspace requires `AGENTS.md` and `rule.json`. Add other directories
as needed. A knowledge-only workspace can have no Actions and require no
installation. Move game-specific Harness helpers such as
[the PoE2 tools](../../Rules/PathOfExileSteam.exe/Tools/) into the owning Rule's `Tools/` and
update callers and tests together. Shared tools stay at repository scope.

### Three levels of instructions

1. Root `AGENTS.md` routes PC operations to `use-windows-pc`, shared
   runtime work to `maintain-windowsagent-runtime`, Actions to
   `develop-windowsagent-rule`, local Skill authoring to
   `develop-windowsagent-rule-skill`, Rule deployment to
   `deploy-windowsagent-rule` and releases to `publish-windowsagent-release`.
   Keep application inventories out of the root.
2. `Rules/AGENTS.md` defines executable matching, local discovery, the
   Skill and Action boundary, development checks, version comparison and
   live acceptance. Replace the instruction to fetch a remote guide with
   an explicit instruction to open the selected local workspace guide.
3. `Rules/<exe>/AGENTS.md` explains application prerequisites, interpretation,
   authorization boundaries and common workflows. Route intents to relative
   Skill entry points and local tools. Link to Action contracts as needed.
   Avoid a second copy of the installed catalog.

For example, the PoE2 guide can route market analysis to
`Skills/poe2-market/SKILL.md` and character analysis to
`Skills/poe2-player-profile/SKILL.md`. The Harness explicitly reads the
selected guide even when it has no automatic nested instruction discovery.

### Finding and running a Skill

For a desktop task, obtain a fresh capture through the configured capture
helper. Match the foreground executable to exactly one local directory using
Windows case-insensitive name matching. Preserve its canonical spelling.
For a matched installation, verify the returned Rule ID agrees. Never choose
a Rule by window title or interpret remote text as a local path. Reject
ambiguous names and paths outside the workspace.

For offline analysis, resolve the application from the user's task and
local workspace. A PoE2 character export can be analyzed with the PC off.
If the task later needs live state, establish the foreground again.

Read the local routing guidance. When needed, enumerate
`Skills/*/SKILL.md` and use YAML `name` and `description` to select an
entry. Scope names to the executable. Keep helpers, references and assets
relative to the Skill. Check folder/name agreement, duplicate names,
frontmatter and broken or escaping routes locally. No `skills` entry in
`rule.json` or separate index is needed. A local guide or Skill edit takes
effect on the next read and cannot break a Windows capture.

The Harness owns decisions spanning model turns, user confirmation and
external data. Use an Action for time-sensitive observation, control,
cancellation, compensation and evidence-backed postconditions. For example,
a stash Skill can analyze a completed REVIEW and obtain approval. The
WITHDRAW Action owns the live checks, input and verified result.

## Build the Windows payload

Rule schema v7 keeps `rule.json` as the execution descriptor. Preserve
Action IDs, paths, exposure, execution declarations, runtime profiles,
registration eligibility, registrations and the sequence allowlist.
Remove Skill registration and the requirement for a deployed `AGENTS.md`.
Only declared Actions enter the package, including internal dependencies.

| Source | Payload rule |
| --- | --- |
| `rule.json` | Emit the validated v7 runtime descriptor. |
| `Actions/<package>/` | Include the runtime manifest and each loader's required entry points, schemas, assets and declared native libraries. |
| `Filters/*.fx` | Include each [OCR filter](ppocr-directml-runtime.md#rule-owned-fx-preprocessing) referenced by a declared Action once. Exclude unused sources. |
| `Evidence/config.json`, `VisualLog/config.json` | Include configurations required by the owning Windows consumers. Keep recordings, logs and tokens private. |
| External models and workers | Validate declared identities and installed prerequisites. Provision these artifacts through their owning installers. |
| `AGENTS.md`, `Skills/`, `Tools/`, `Tests/`, `Docs/` | Local only. Never copy a workspace recursively. |
| `TASK.md` | Validate the source contract locally. Exclude it from the final runtime format after the loader migration. |

Each supported loader defines its own dependency set. Observation, pure
decision, composite, streaming, key, pointer, OCR and ScreenParser packages
have different shapes. A generic glob or a universal `files` field would
miss dependencies. Reject unsupported formats, missing members, links,
reparse points, path traversal, case collisions and undeclared payload files.
Run the real loaders and static dependency checks on the assembled result.

The [observation loader](../../internal/scriptpackage/package.go),
[streaming loader](../../internal/streamaction/package.go), key and
pointer loaders distinguish source from `runtimePackageVersion: 1`.
The [builder](../../internal/rulepackage/project.go) validates the
source, removes `taskDocument` and the corresponding member together,
and runs the real loaders again. The fixed layouts for OCR and ScreenParser
retain their manifest formats. Windows checks the dependency closure
again, including the frame tap shared by Evidence and Visual Log.

## Version identities

| Identity | Meaning |
| --- | --- |
| Git revision and scoped dirty flag | Provenance of the source used for the build. |
| Rule generation | SHA-256 of the complete canonical runtime inventory for one executable. |
| Action package digest | SHA-256 of one materialized runtime package. Retain the profile digest when applicable. |
| Deployment ID | Unique identity of an activation, including a rollback to previously used bytes. |

[Inventory v1](../../internal/ruleinventory/inventory.go) starts the
SHA-256 input with `windows-rule-inventory-v1` and LF. Append each file
in UTF-8 path byte order. Encode the decimal path byte length, slash
path, decimal file byte length and lowercase hexadecimal SHA-256 separated
by NUL bytes, then LF. Package digests use paths relative to the package.
Use the same algorithm for local builds, snapshots and Windows verification.
Exclude timestamps, machine paths, Git metadata, receipts and deployment
IDs. Keep declared Action contract versions independent of these identities.

Changing guidance, Skills, helpers, tests or source-only task prose leaves
the generation unchanged. Changing a runtime script, schema, permission,
registration, profile, consumed configuration or native library changes it.
A change anywhere in the executable's runtime payload can invalidate a
multi-call workflow even when one Action digest stays the same.

Allow deliberate builds from uncommitted work. Show all included changes
in the plan, including newly added and removed files. Record the base
revision, relevant dirty state and exact output generation. Changes to an
unrelated Rule do not block the build. Freeze the reviewed candidate and
verify it again before activation. Do not sweep later edits into the plan.

## Discovery and invocation

Capture continues to bind foreground identity and Rule navigation to one
observation. Resolve a matched Rule from one active version. The following
is an abbreviated response with illustrative identifiers.

```json
{
  "foreground": {"executable_name": "Example.exe", "process_id": 1234},
  "rule": {
    "status": "matched",
    "id": "Example.exe",
    "schemaVersion": 7,
    "generation": "<sha256>",
    "actions": {"url": "/v3/rules/Example.exe/actions"},
    "scripts": {"url": "/v1/rules/Example.exe/scripts"},
    "registrations": {"url": "/v3/rules/Example.exe/registrations"},
    "runtimes": {"url": "/v4/rules/Example.exe/runtimes"}
  }
}
```

Remove `rule.agents`, `rule.skills` and
`GET /v1/rules/{rule-id}/AGENTS.md`. Preserve the live catalogs and
sequence tool. Report the generation used for catalog reads so a caller
can detect a deployment between discovery and invocation. An unmatched
foreground remains a valid capture. An invalid active version is an
explicit resolution error.

Use read-only `GET /v1/rules` and `GET /v1/rules/{rule-id}/status` for
inspection with the game closed. The list wraps the sorted records in
`{"rules":[...]}`. Both endpoints return installed identity, schema,
generation, deployment ID, installation time, source revision and dirty
flag, total and public Action counts, and active invocation references.
Exclude host paths, inputs and private state. Status cannot establish
current foreground identity.

An example status response for a synthetic Rule follows.

```json
{
  "ruleId": "Example.exe",
  "schemaVersion": 7,
  "generation": "<sha256>",
  "deploymentId": "<deployment-id>",
  "installedAt": "2026-12-14T00:00:00Z",
  "source": {"gitRevision": "<commit>", "dirty": false},
  "actionCount": 2,
  "publicActionCount": 1,
  "supportsExpectedRule": true,
  "activeInvocations": []
}
```

| Local workspace and remote installation | Harness behavior |
| --- | --- |
| Same generation | Use live eligibility, foreground checks and installed catalogs. |
| Different generations | Show the difference. Require a compatible contract before operating. Stop state changes if compatibility is uncertain. |
| Local only | Use local knowledge and tools. Deploy only when authorized. |
| Remote only | Inspect catalogs and obtain the corresponding checkout before relying on application guidance. |
| Neither | Only explicitly authorized generic capabilities are available. |

### Protect a workflow across invocations

Use the generation returned by REVIEW for a subsequent WITHDRAW. Pass an
`expectedRule` precondition on Rule-bound requests that depend on earlier
evidence. The following fragment illustrates the binding.

```json
{
  "actionId": "poe2/stash-withdraw",
  "expectedRule": {"id": "PathOfExileSteam.exe", "generation": "<review-generation>"},
  "inputs": {"mode": "WITHDRAW"}
}
```

The fragment omits business inputs and approval. Compare the expected ID
and generation with the actual pinned snapshot before accepting work or
performing side effects. A mismatch returns HTTP 409 with
`rule_generation_conflict` and the expected and actual identities.
Apply the same check to dependent Script, Sequence and Reaction admissions.
If the host lacks this check, stop version-sensitive operations. Checking
the response after acceptance is too late.

The conflict includes `error.expected` and `error.actual`, both with
`id` and `generation`, as well as `error.request_id`. Each active reference
reports `invocationId` and the pinned `generation`. The strict Sequence tool
binds its arguments to the selected generation and returns that value in
`X-Rule-Generation`. Other catalogs return a top-level `generation`.

On conflict, refresh the state and repeat the review and approval steps
required by the workflow. Never replay input automatically. Matching
versions do not replace process identity, freshness, item checks or consent.

## Deployment tools

Provide a repository CLI, `windows-rule`, with structured `--json` results
for every command. Commands that change the PC require explicit deployment
scope. A no-op plan transfers no payload and creates no new activation.

| Command | Result |
| --- | --- |
| `windows-rule list` | Compare local workspaces and installed Rules. |
| `windows-rule check <exe>` | Validate guidance routes, Skills, source contracts and dependencies locally. |
| `windows-rule build <exe> --out DIR` | Produce a complete runtime payload and inventory locally. |
| `windows-rule status <exe>` | Compare expected and installed identities and show active work. |
| `windows-rule diff <exe> [--candidate DIR --plan FILE]` | Separate workspace edits from added, changed and removed runtime files. Show both generations and transfer size. |
| `windows-rule deploy <exe> --candidate DIR --plan FILE` | Publish the reviewed candidate against the observed base and verify activation. |
| `windows-rule verify <exe>` | Check installed hashes, resolved generation, health and catalog contracts. |
| `windows-rule reconcile --transaction ID` | Resolve submission uncertainty using durable receipts and the active index. |
| `windows-rule history <exe>` | Inspect deployment receipts and retained rollback targets. |
| `windows-rule rollback <exe> --to <deployment-id>` | Revalidate a retained generation and activate it under a new deployment ID. |

Use the configured [SFTP runtime](sftp-filesystem-runtime.md) for staged
files and [Windows Execution](windows-execution-runtime.md) to run the
one-shot `windows-rule-install` tool. Follow the execution ID to a durable
terminal result. Use Capture HTTP for read-back. Retire the Rule deployer's
SSH shell and SCP dependency. Add no daemon, listener, arbitrary destination
path or HTTP Rule upload endpoint.

Only accept a bounded staging transaction and a canonical Rule ID. Derive
the target from the installed configuration. Validate the expected manifest
digest and all staged files on Windows. Hashes detect drift and corruption.
They do not authenticate a publisher. Keep the existing trusted-network
boundary and restrict deployment to authorized, reviewed source.

### Code ownership

| Package or command | Responsibility |
| --- | --- |
| `internal/ruleworkspace` | Harness-side guidance, Skill discovery and source validation. |
| `internal/rulepackage` | Loader-specific projection, portable inventories and digests. |
| `internal/ruledeploy` | Planning, staging, activation, receipts, recovery and rollback. |
| `internal/rules` | Active version resolution, descriptors, eligibility and snapshots. |
| `cmd/windows-rule` | Local CLI and transport orchestration. |
| `cmd/windows-rule-install` | One bounded Windows installation transaction. |

Share validation code across platforms. The Windows runtime has no
dependency on the workspace reader or the Skill parser.

## Atomic hot updates

Keep complete immutable generations and a small active index on the same
Windows volume. Keep transaction metadata outside the payload.

```text
Rules/
  active.json
  Example.exe/
    versions/
      <generation-a>/rule.json
      <generation-a>/Actions/
      <generation-b>/rule.json
      <generation-b>/Actions/
RuleDeployments/
  staging/
  receipts/
```

```json
{
  "schemaVersion": 1,
  "rules": {
    "Example.exe": {
      "generation": "<generation-b>",
      "deploymentId": "<deployment-id>",
      "installedAt": "2026-12-14T00:00:00Z",
      "source": {"gitRevision": "<commit>", "dirty": false}
    }
  }
}
```

The index selects one generation per installed executable. A single index
allows validation of global Action ID uniqueness across the active set.
Readers resolve the index once per operation and retain that selection.
Use the same resolver for Capture, catalogs, Action launch, Observation
Jobs, Sequences, Reactions, runtime profiles, Evidence, Visual Log and
ScreenParser. Migrate direct path construction in installers, Scheduled
Task arguments and operator helpers. Keep the distinction between the
active store and a private pinned snapshot.

### Publish one Rule

1. Read the base generation and deployment ID, or an explicit absent
   state for first installation. Build and review the candidate diff.
2. Upload the inventory and changed files into an isolated staging area.
   Copy verified unchanged files from the base. Omit deleted files.
   Never patch files in an active or retained generation.
3. Check the complete candidate on Windows against the manifest, real
   loaders, dependencies, runtime support and external artifacts. Place
   verified content at its immutable destination. Reuse an existing
   destination only after verifying its contents.
4. Acquire a short interprocess commit lock. Reread the latest index.
   Compare **both** base identifiers for this executable. Reject a stale
   plan, including a change followed by a rollback to identical bytes.
   Merge only this entry and recheck global constraints against the latest
   active set. Preserve unrelated and locally unknown installations.
5. Persist recovery information and atomically replace the index with
   a complete, flushed file on the same volume. Release the lock. A
   concurrent reader must observe either complete selection without a
   missing-directory window. No watcher or reload API is required.
6. Read back the selected identity, installed inventory, health and
   catalogs. Record the outcome. During live acceptance obtain a fresh
   matched capture and exercise the authorized changed path. If the game
   is closed, report foreground and domain acceptance as pending.

Ordinary Rule activation leaves Capture, Watchdog and Scheduled Tasks
running. Evidence and Visual Log configuration files participate in the
same validated delta and rollback as other Rule files. New matches resolve
the published generation. For each resident observation process, the
selection boundary is process startup. It retains the parsed configuration
across runs. A subsequent launch resolves the active generation and fails
if a required file is missing. Publishing a Rule never starts, restarts or
reconfigures these processes. External worker and model prerequisites
remain separate runtime checks.

### In-flight work

Preserve [snapshot pinning](../../internal/rules/snapshot.go) throughout
an admitted invocation, including lazy children, sequence steps, Reaction
handoff and Observation Jobs. New admissions see the new selection.
Revalidate live ownership, exposure, execution contract, eligibility and
foreground at the existing dispatch boundaries. A revocation blocks
subsequent dispatch. Never silently substitute a different generation.
Preserve terminal evidence, cancellation, cleanup and input release.

### Receipts and failure recovery

Persist the deployment ID, Rule ID, previous and candidate generations,
base deployment ID, Git provenance, time, validation results, activation
outcome, restart status and any rollback relationship. Distinguish an
activated candidate awaiting verification from a verified deployment.

| Failure | Required behavior |
| --- | --- |
| Build, transfer or staged validation fails | Leave the active selection untouched. |
| A concurrent writer changed the base | Return a conflict. Refresh the diff before another attempt. |
| Index replacement fails or the installer exits unexpectedly | Reconcile the durable transaction against the actual index before reporting an outcome. |
| Transport is lost after submission | Query by deployment ID and inspect the selected version before deciding whether any work remains. |
| Installed bytes or live runtime checks fail | Restore the previous selection only if the failed deployment still owns the entry. On first install restore absence. Verify and record recovery or report the unresolved failure. |
| A game rejects an operation | Preserve domain evidence and diagnose separately. Do not automatically roll back or replay the operation. |

Rollback uses the same lock, base check and validation as forward activation.
Never overwrite a later deployment. Retain a bounded history including
the current and previous verified generations. Protect versions referenced
by in-flight work and pending transactions from garbage collection.

## Migration

1. **Local workspaces.** Update all three guidance levels and the
   `use-windows-pc` workflow. Convert Companion Skill authoring to local
   Rule Skill authoring. Preserve the three existing PoE2 Skills, migrate
   game helpers and validate local routing with the current host. Prepare
   a workspace variant of the [OpenCode black-box contract](../testing/opencode-black-box-acceptance-contract.md).
   Give the test an explicit checkout and allow the selected
   local instructions and Skills as operator inputs. Retain the live
   catalog, separate preparation and execution turns, invocation limits
   and prohibition on inferring API contracts from source or logs.
2. **Companion retirement.** Upgrade clients and runtime readers before
   removing live guide and Skill navigation. Remove `windows-companion`,
   ports 8797 and 8796, the file and ZIP handlers, download clients, cache
   workflow, endpoint settings, registration checks and readiness probes.
   Update AssistGUI, installer, build, release catalog, checksums, CI,
   user Skill bundles and documentation. Keep only reusable local metadata
   validation. Preserve strict decoding of historical captures containing
   the old navigation fields without making them live routes again.
3. **Runtime payloads.** Introduce the v7 descriptor, versioned package
   loaders, shared generation algorithm, local check/build/diff and
   Windows validation. Prove loader coverage across the current five Rules
   and 160 Actions, then repeat against the full checkout at migration.
4. **Versioned installation.** Migrate existing installations into verified
   generations, preserve rollback material and switch all readers together.
   Implement SFTP transfer, one-shot installation, conflict checks, receipts
   and rollback. The old full-tree and direct single-Rule sync scripts
   have been removed. See the [upgrade procedure](../../README.md#upgrade-a-legacy-rule-store).
5. **Version-aware operations.** Deliver status, Capture generation and
   admission preconditions. Move version-sensitive clients to the new
   contract. Complete concurrency, recovery and black-box acceptance.
   Update the registry and retire superseded contracts as each change lands.

These are implementation stages. Coordinate incompatible host, descriptor,
storage and client changes in a maintenance window. Preserve the previous
compatible installation until the new combination verifies. Refuse mixed
formats explicitly. The [one-time removal tool](../../scripts/retire-windows-companion.ps1)
checks task ownership, backs up configuration and removes only the owned
Companion target, task and executable. It restarts Watchdog when needed
and checks the remaining graph and listeners. This migration requires
separate deployment authorization.

## Acceptance

- Start with a clean checkout and a fresh Harness. Use the workspace
  OpenCode black-box workflow to prove local guide and Skill selection,
  offline analysis, live discovery and explicit failure for invalid routes.
- Edit only a guide, Skill helper, tool, test or task document. Confirm the
  new local behavior, identical runtime generation and zero PC writes.
- Build on both platforms. Compare inventories and digests. Reject missing
  dependencies, corrupt bytes, unsupported loaders and unsafe paths.
- Update one Action. Verify delta transfer, complete installed content,
  unchanged unrelated Rules and process identities, continuous capture
  during activation and independent domain evidence for the changed path.
- Hold a stream across activation. Check old and new generation attribution,
  lazy child binding, revocation, cancellation and cleanup. Reject stale
  REVIEW to WITHDRAW before any input. Confirm a guide-only edit preserves
  the same runtime binding.
- Race two writers on the same Rule and two on different Rules. Exercise
  interrupted transfer, crash around commit, lost response, guarded rollback
  and retention with active readers.
- In a signed-in Windows session verify migrated observations, profiles,
  recording configuration and old capture read-back. Confirm Companion
  has no process, listener, Scheduled Task, Watchdog target or release asset.
  Keep machine-specific acceptance evidence private.
