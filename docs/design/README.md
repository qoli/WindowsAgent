# WindowsAgent Design Registry

This directory is the status view for maintained WindowsAgent design documents.
Implementation and tests remain the source of truth when a document drifts.

| Design | Status | Responsibility |
| --- | --- | --- |
| [Repository-first Rule workspaces](repository-first-rule-workspaces.md) | Landed | Local executable workspaces, v7 runtime projection, atomic hot updates, rollback, installed status and version-checked admission. |
| [Capture JSON rule navigation](capture-json-rule-navigation.md) | Landed | Bind a foreground capture to the installed Rule generation and its catalogs. |
| [Companion Skill file distribution](companion-hosted-skills.md) | Retired | The Harness reads Skills directly from its checkout. |
| [Persistent WGC worker runtime](persistent-wgc-worker-runtime.md) | Landed | Reuse one borderless WGC/D3D11 session across Agent captures while isolating native capture faults in an Agent-owned worker generation. |
| [Scripted observation job model](observation-job-model.md) | Landed | Resolve any registered windows-observation-v1 capability and bind one package, runner, observer, owning Rule process, Host resources, and terminal result. |
| [Pure decision Action runtime](pure-decision-runtime.md) | Landed | Execute one internal, permission-free Starlark JSON decision in-process for bounded runtime-internal composition without duplicating Rule semantics in Core. |
| [Observation script package](observation-script-package.md) | Landed | Validate external Starlark logic, task documentation, input/output schemas, Observer permissions, native DLL artifacts, and limits. |
| [Windows observer protocol](observation-worker-protocol.md) | Landed | Unify finite read-only memory, file, and reference/native sampled screen-region calls behind framed process boundaries. |
| [Script Runner native-library FFI](native-library-ffi.md) | Landed | Load package-owned DLL aliases and execute package-owned ABIs through a provider-neutral Windows amd64 FFI. |
| [Starlark automation runtime](starlark-automation-runtime.md) | Partially landed | Upload an ephemeral Windows Starlark Action with process, filesystem, literal key/pointer input, cancellable waiting, and durable results; no Rule is required. |
| [Windows execution runtime](windows-execution-runtime.md) | Partially landed | Run, detach-start, or invoke one uploaded PowerShell file through a structured, durable Agent-hosted process interface without Starlark package ceremony or command strings. |
| [Windows process inventory](windows-process-inventory.md) | Landed | Return one read-only osquery-shaped process and service snapshot with PID-based relationships and no lifecycle control or semantic interpretation. |
| [Rule-linked applications](rule-linked-applications.md) | Landed | Start an approved local application on the first verified foreground match and keep it alive for that process instance. |
| [SFTP filesystem runtime](sftp-filesystem-runtime.md) | Landed | Expose a dedicated elevated Windows filesystem data plane through SFTP-only SSH with no client credentials, a persistent host key, and independent lifecycle health. |
| [AssistGUI, Bonjour and Harness deployment](assist-gui-release-distribution.md) | Partially landed | Distribute only the connection bootstrap. A trusted checkout owns runtime builds, deployment and verification. |
| [Event stream runtime](event-stream-runtime.md) | Partially landed | Persist strict ordered events and expose authenticated local append/replay for independent modules. |
| [Event Web runtime](event-web-runtime.md) | Landed | Project the durable event timeline and exact Action OSD state through a read-only, unauthenticated, explicitly bound, windowless Web executable. |
| [Visual log runtime](visual-log-runtime.md) | Partially landed | Run an optional single-frame Gemma description loop as an untrusted timeline index without controlling evidence recording. |
| [Evidence recorder runtime](evidence-recorder-runtime.md) | Partially landed | Share one finite WGC session across a 1 Hz event tap, configurable 1080p recording, native live readers and optional short history. Export committed MP4 evidence and exact-timestamp contact sheets. |
| [Evidence pull transport](evidence-pull-transport.md) | Landed | Pull one native observation on demand with an optional post-receipt barrier, lossless compression and verified pixel reuse. Keep cross-machine reading independent of local recording control. |
| [Action registration model](action-registration-model.md) | Partially landed | Declare executable Actions and expose Rule v7 Monitor and event-driven Reaction declarations through a read-only catalog. |
| [Custom Vision](custom-vision.md) | Retired | Native MLX encoder optimization history, replay measurements and migration to Strata GPU vision. |
| [Realtime Action](realtime-action.md) | Partially landed | The Go Harness runs an episode with local Qwen4 or an explicit API profile with continuous Evidence pull or a [local device](../../cmd/realtime-action/device-protocol.md), ordinary and modifier clicks, keys, chords, timed holds, Unicode input and post-receipt observation. Stability compares four fresh frames before Observe. Subsequent stages share the fourth frame. Python remains experimental. Pointer moves and single left-button drags are supported. Holding keys across decisions remains open. |
| [Go Realtime Action experimental tools](realtime-action-tools-retired.md) | Retired | Former grid, crop, progress and independent verification paths and profile migration. |
| [Original GPT-Realtime prototype](realtime-action-retired.md) | Retired | Historical exploration of ordered steps, OCR, Decisions and a dedicated campaign map adapter. |
| [Streaming Action runtime](streaming-action-runtime.md) | Landed | Invoke one Action through return or durable stream completion; the shipped Elite departure workflow demonstrates supervised linear orchestration. |
| [Ephemeral Action Sequence](ephemeral-action-sequence.md) | Landed | Preflight and immediately execute an immutable Rule-allowlisted sequence of at most twenty existing Actions without persisting a workflow definition. |
| [Action OSD](action-osd.md) | Landed | Project recent capture activity, Evidence recording presence, and the current Streaming Action or active Ephemeral Action Sequence child into a non-activating Windows overlay. |
| [Windows Watchdog](windows-watchdog.md) | Landed | Observe exact installed processes and loopback health, gate bounded recovery on dependencies, and protect observed startup budgets. |
| [ScreenParser Action](screenparser-action.md) | Partially landed | Run the pinned ScreenParser v2 detector Action once for an explicitly supplied, hash-pinned RGB24 frame. |
| [PP-OCR DirectML runtime](ppocr-directml-runtime.md) | Landed | Run line or region OCR in resident DirectML workers. A stored native PNG can supply multiple verified crops. Rules can provide RGB filters for detection and recognition. |
| [Reaction Action](reaction-action.md) | Partially landed | Accept a caller-registered, time-limited visual watch with active Visual Log and a shared 1 Hz Evidence tap. Start at most one Streaming Action on the first match. |
| [Windows action runtime](windows-action-runtime.md) | Partially landed | Execute foreground-bound key and pointer input through Rule adapters, direct operator requests, or ephemeral Starlark composition. |

Status meanings:

- **Landed:** the core end-to-end contract is implemented and verified.
- **Partially landed:** a real path exists, but meaningful designed capability
  remains deferred.
- **Draft:** the document is mainly a proposal without an end-to-end path.
- **Retired:** retained only as historical context.
