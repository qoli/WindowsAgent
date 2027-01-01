# WindowsAgent

**[Quick start](#quick-start)** · [Contents](#contents) · [Download AssistGUI](https://github.com/qoli/WindowsAgent/releases/latest) · [Website](https://qoli.github.io/WindowsAgent/) · [Design registry](docs/design/README.md) · [Security](SECURITY.md) · [Contributing](CONTRIBUTING.md)

WindowsAgent lets Codex see and operate a signed-in Windows desktop from
another computer on your trusted LAN. **Open this repository as your Codex
project** so Codex can find the instructions and Skills for your game or app.
The Windows installation runs the Agent. The project stays on your computer
with Codex.

## Quick start

### Open WindowsAgent in Codex

1. **Get the project** on the computer where you use Codex. If you already
   have a copy, skip this step. Otherwise, run this in a terminal or ask
   Codex to run it for you.

   ```bash
   git clone https://github.com/qoli/WindowsAgent.git
   ```

2. **Open the cloned `WindowsAgent` folder as a local project in Codex.**
   For example, if you cloned the repository into `~/Projects/`, open
   `~/Projects/WindowsAgent/`. You should see [AGENTS.md](AGENTS.md),
   [README.md](README.md) and [Rules/](Rules/) directly inside that folder.
   Start a **new chat in the WindowsAgent project**, even if Codex cloned
   the repository for you.

3. **Paste this into the new chat.** You can write in your own language.

   ```text
   Help me set up WindowsAgent. Read AGENTS.md and the README quick start.
   Check what is already installed and handle the technical steps for me.
   Guide me through anything I need to do on Windows one step at a time.
   If Capture is Online, verify the connection without reinstalling or
   restarting anything. If the status is unclear, ask me before proceeding.
   Tell me what you verified and what still needs my attention.
   ```

**For future chats**, select the same WindowsAgent project and describe
your goal directly. For example, “I have Path of Exile 2 open. Check which
version is running and whether you can inspect my inventory.” Codex can
then check the foreground app and tell you if it needs additional setup.

> [!IMPORTANT]
> Use a trusted private network. Anyone who can reach the default Capture
> port (`8787`) can see your screen, send input and run commands with the
> Agent's permissions. Keep pairing prompts private and review the requested
> permissions on the Windows PC before approving.

### Which Windows setup do I need?

| What you see on the Windows PC | What to do |
| --- | --- |
| AssistGUI shows **Capture Online** | [Connect an existing PC](#connect-an-existing-pc), even if the computer running Codex is new. |
| WindowsAgent has never been installed | [Set up a new PC](#set-up-a-new-pc). Wait for Codex to finish the build before opening setup. |
| Previously installed, but offline or unsure | Tell Codex what AssistGUI shows. Pairing on an installed PC requests a repair and can interrupt the session. |

The steps below are a reference for you and Codex. “Harness” means the
assistant running this project, such as Codex on a Mac.

### Set up a new PC

Use two machines on the same trusted LAN. **AssistGUI** runs on the Windows PC.
The **Harness** builds and deploys the runtime from this project. GitHub
Releases distribute AssistGUI and its checksum.

1. **Let Codex prepare the build.** The Harness needs Git, Bash, Python 3
   and Go 1.23 or newer. Allow Go to download the toolchain required by the
   [Tailscale adapter](runtimes/tailscale-adapter/go.mod), which is part of
   the build even when Tailscale is off. The builder expects a clean checkout.
   Codex should follow [deploy-windowsagent-runtime](.agents/skills/deploy-windowsagent-runtime/SKILL.md)
   to build and verify the private runtime and show the Git revision.

2. **Open AssistGUI on Windows.** Sign in to an administrator account on x64
   Windows. Download [windows-assist-gui.zip](https://github.com/qoli/WindowsAgent/releases/latest/download/windows-assist-gui.zip)
   and [SHA256SUMS](https://github.com/qoli/WindowsAgent/releases/latest/download/SHA256SUMS)
   from the [same release](https://github.com/qoli/WindowsAgent/releases/latest).
   In PowerShell, compare the output of
   `Get-FileHash .\windows-assist-gui.zip -Algorithm SHA256` with the checksum.
   Extract the entire ZIP into a new writable folder. Keep
   `windows-assist-backend.exe` and all resources beside `windows-assist-gui.exe`,
   then run the GUI. If prompted, install the x64
   [.NET 8 Desktop Runtime](https://dotnet.microsoft.com/en-us/download/dotnet/8.0)
   and the matching [Windows App Runtime](https://learn.microsoft.com/en-us/windows/apps/windows-app-sdk/downloads).

3. **Invite the Harness.** Under **Pair a Harness**, choose the PC's private
   IPv4 address and select **Open setup**. If Windows Security prompts about
   `windows-assist-backend.exe`, check the extracted path and review access for
   the trusted private network only. See [Microsoft's firewall guidance](https://support.microsoft.com/en-us/windows/risks-of-allowing-apps-through-windows-firewall-654559af-3f54-3dcf-349f-71ccd90bcc5c).
   Select **Copy pairing prompt** and paste it into the same WindowsAgent project chat.
   The invitation accepts one connection and lasts up to ten minutes.

4. **Approve on the PC.** Compare the operation, Git revision and requested
   services shown by both sides. Enter the Harness's 12-character code in
   AssistGUI, select **Approve once** and review the Windows elevation prompt.
   Approval runs the supplied programs with administrator rights. To decline,
   choose **Cancel setup** before approval. SFTP on port `2022` requires a
   separate opt-in for file transfers, Rule deployment and runtime updates.

5. **Verify the result.** Have the Harness confirm the installation receipt
   and runtime version, then follow the connection checks below. A fresh PC
   starts with an empty Rule inventory. Deploy only the
   [Rule runtime payloads you need](#deploy-one-rule). Keep `AGENTS.md`,
   `Skills/` and working profiles on the Harness.

**Trouble finding the PC?** Run `go run ./cmd/windows-runtime discover`
from the checkout while setup is open. Match the returned `id` to the suffix
of `WindowsAgent-<id>` in AssistGUI. A Bonjour announcement can be visible
even if Windows blocks the connection. If the list is empty or ambiguous,
use the [direct pairing instructions](.agents/skills/deploy-windowsagent-runtime/SKILL.md)
with the temporary address and expiry in the prompt. Always use the full
TLS fingerprint from that prompt. After cancellation or expiry, reuse the
verified build with a fresh invitation. If confirmation was lost after
approval, inspect the installed version before trying again.

### Connect an existing PC

In AssistGUI, under **Access → Connect Harness**, select a host and choose
**Copy prompt**. Paste it into the chat in your **WindowsAgent project**.
Codex should use [use-windows-pc](.agents/skills/use-windows-pc/SKILL.md)
with Git, Bash and Python 3 on the Harness.

If you cannot copy the prompt, replace `<host>` below with the address
from AssistGUI and paste this into the project chat.

> Read AGENTS.md and use the `use-windows-pc` Skill to connect to
> `http://<host>:8787`. Check health, take one fresh capture and run a
> read-only command. Report the results without deploying or restarting
> anything.

The [connection guide](.agents/skills/use-windows-pc/references/setup.md)
keeps the PC address outside Git. Verify `/healthz`, the captured foreground
executable and Rule status, and a completed `windows-exec-v1` invocation with
exit code zero. Use the permanent Capture address on `8787` for these checks.
The temporary setup port and its TLS protection end with the invitation.

## Contents

- [Quick start](#quick-start)
- [Current status](#current-status)
- [Architecture](#architecture)
- [Build and validation](#build-and-validation)
- [Install and operate](#install-and-operate)
- [Deploy from macOS](#deploy-from-macos)
- [HTTP API](#http-api)
- [Rules and Actions](#rules-and-actions)
- [Security boundaries](#security-boundaries)
- [Project map](#project-map)

## Current status

WindowsAgent is a Go runtime designed for **trusted LANs**. It lets a client
on another machine work inside a signed-in Windows user's interactive desktop
session. It provides
foreground-aware screen capture, bounded observation and decision runtimes,
Rule-owned finite and streaming Actions, durable Action lifecycles, and
independent companion processes for events, evidence, inference, and file
transfer.

[Navshift](apps/navshift/README.md) is the standalone Windows x64 controller
app in this repository. Use it to navigate the desktop and mouse-driven
games with a gamepad. It runs locally without pairing or starting the Agent.

WindowsAgent is not a general remote-memory API or an unrestricted desktop
control server. Generic Core code owns execution, isolation, validation, and
lifecycle. Executable-scoped Rules own game or application semantics,
coordinates, bindings, classifiers, and postconditions.

WindowsAgent follows the [Pi coding agent](https://pi.dev/) approach to
permissions. It is built for operators who understand what their tools can
read, change, and execute. You decide which callers to trust before granting
access. The Capture Agent does not ask for approval on each request.
Read the [authorization model](docs/authorization.md) · [繁體中文](docs/authorization.md#授權設計與運行安全).

> [!WARNING]
> The Capture Agent listens on `0.0.0.0:8787` without authentication or TLS by
> default. Any client that can reach it can capture the desktop and invoke
> enabled Script, Action, process-execution, and input surfaces with the
> Agent's installed Windows token. The optional SFTP runtime similarly defaults
> to `0.0.0.0:2022` with SSH `none` authentication. Restrict each listener to
> trusted clients on your LAN or private overlay network. Never expose either
> directly to the public Internet. See [Security boundaries](#security-boundaries).

The table describes capabilities in the current source tree. The
[design registry](docs/design/README.md) remains the canonical maturity view
for individual design documents; implementation and tests take precedence when
prose drifts.

| Capability | Current state | Primary boundary |
| --- | --- | --- |
| WGC capture and foreground Rule resolution | Available | Capture Agent on `:8787` |
| Finite `windows-observation-v1` packages | Available | Isolated Job, Script Runner, and read-only Observer |
| `windows-pure-decision-v1` | Available | Permission-free in-process Starlark JSON mapping |
| Versioned Rule workspaces | Available | Local Skill routing, runtime-only hot updates, status and generation preconditions |
| Finite and streaming Rule Actions | Available | Rule v7 packages and durable invocation lifecycle |
| Ephemeral Action Sequences | Available | One preflighted sequence of 1–20 allowlisted Actions |
| Process and service inventory | Available | Parameter-free `GET /v1/processes` snapshot |
| Resident PP-OCR DirectML profiles | Available | Rule-declared residency while the Rule is active |
| OCR on a stored capture | Available | Read one region or a line from a recent native PNG using its matched Rule and DirectML profiles |
| [Rule-linked applications](docs/design/rule-linked-applications.md) | Available, optional | User-local approvals launch a helper once per verified foreground process and close it on owner exit |
| Event Web and Action OSD | Available, optional | Independent read-only event projections |
| SFTP filesystem runtime | Available, optional | Separate SFTP-only process and Windows token |
| AssistGUI and Harness deployment | Partially available | One-time LAN pairing, Bonjour discovery, local consent, private runtime builds and optional Tailscale access |
| [F9 conversation hotkey](tools/windows_intent/README.md) | [Optional Watchdog management](docs/design/windows-watchdog.md#optional-windows-intent-target) | The [setup skill](.agents/skills/use-windows-intent/SKILL.md) manages pairing and EXE policies. Windows sends a compact batch notification. The Harness reads private per-EXE agreements on demand. The [F9 answering skill](.agents/skills/use-windows-intent-f9/SKILL.md) reads the snapshots in order. Windows renders public replies on the OSD. |
| [Screen annotations](tools/windows_osd/README.md) | Standalone | Per-conversation XML text, arrows and boxes on a protected Windows overlay |
| [Navshift](apps/navshift/README.md) | Standalone | Controller mapping, Direct2D HUD, local ScreenParser navigation and game profiles |
| General Starlark automation | Partially available | Ephemeral process, filesystem, literal input, and cancellable waiting |
| Direct process execution | Partially available | Structured `windows-exec-v1` operations |
| Direct and Rule-owned input | Partially available | Foreground-bound key and pointer runtimes |
| Event Stream | Partially available | Authenticated loopback append/replay journal |
| Evidence Recorder and Visual Log | Partially available | Finite multi-rate recorder, native [on-demand pull](docs/design/evidence-pull-transport.md), local stream, 1 Hz tap and passive inference |
| ScreenParser Action | Partially available | One hash-pinned frame per DirectML invocation |
| Rule v7 Monitor and event-driven Reaction declarations | Read-only catalog | Timer scheduling and event dispatch for these declarations remain deferred |
| [Reaction Action](docs/design/reaction-action.md) | Partially available | Caller-registered, one-shot visual watch with active Visual Log and a shared 1 Hz Evidence tap |

The shipped Rules have empty `registrations` catalogs. Callers create a
one-shot visual watch with `POST /v1/reaction-actions/register`.

### Capture guarantees

- Windows 10 1903+ amd64, primary-monitor WGC, and Direct3D 11.
- `native-jpeg` by default, with explicit `1080p-jpeg` and `native-png`
  profiles.
- HDR scRGB is tone-mapped to SDR before encoding.
- Cursor inclusion is selected per request.
- Each committed artifact includes a SHA-256 verified image, foreground process
  identity, capture time, and resolved Rule navigation.
- Capture failures remain explicit. There is no hidden GDI or alternate-provider
  fallback.
- The WGC worker is crash-isolated and retains its device and monitor item
  across requests. Each request starts a fresh WGC frame pool and session so
  an unchanged desktop can still produce a current frame.
- Display-mode size changes recreate WGC frame buffers before returning a
  frame, so native captures and region coordinates follow the current size.

### Execution guarantees

- Observation packages are finite, schema-validated, permission-bounded, and
  isolated under one Windows Job Object.
- `windows-observer.exe` remains read-only and game-neutral.
- A declared `screen.readRegions` operation reads up to 16 native rectangles
  from one fresh frame. The existing cumulative 65,536-pixel limit applies.
  [Screen permissions and results](docs/script-development-contract.md) describe
  the ordered batch and its failure conditions.
- Pure decisions cannot access Observer, filesystem, native libraries, input,
  pointer, Action, or stream APIs.
- Finite Actions return one terminal result. Streaming Actions own their
  repeated observation, workflow state, cancellation, cleanup, compensation,
  durable events, and domain postconditions.
- Action Sequences compose existing Actions only. They have no variables,
  branches, loops, retries, nesting, persistence, or hidden provider changes.
- A completed input operation proves the bounded input event, not the
  application's later visual or domain state.

## Architecture

WindowsAgent separates capability ownership into six layers:

1. **Capture and foreground identity** — WGC captures the primary monitor,
   records the current foreground executable, resolves its Rule, and commits a
   verified artifact.
2. **Finite observation** — `windows-observation-v1` runs one declared Starlark
   package through the Script Runner and read-only Observer. Memory, file,
   screen-region, and native-library access are package-declared.
3. **Pure decisions** — `windows-pure-decision-v1` performs bounded internal
   JSON-to-JSON decisions without permissions or external access.
4. **Actions** — Rule v7 Action packages own executable application semantics.
   They declare finite return or durable stream completion.
5. **Ephemeral composition** — an allowlisted Action Sequence runs an immutable
   set of already-correct Actions after complete preflight.
6. **Independent processes** — Event Stream, Event Web, OSD, Evidence Recorder,
   Visual Log, SFTP, and Watchdog retain their own process and
   lifecycle boundaries.

A Rule invocation pins one content-addressed generation across preflight,
nested calls, sequence steps, Reaction handoff and Observation Jobs. The host
checks the Rule tree twice at admission (up to 16,384 entries and 256 MiB,
without symlinks), then stages only selected packages in private temporary
storage until the last caller releases them. A changed tree during admission
fails the request. Live ownership, exposure, execution contract and sequence
eligibility are checked again at dispatch. Revocation stops subsequent calls.
The optional `ruleVersion` in invocation responses and start events identifies
the generation and, when applicable, the package and runtime profile digests.
Update the Agent, Observation Job and OSD together.

The Capture Agent may manage a resident inference worker while its owning Rule
is active, but worker residency is lifecycle configuration rather than an
Action, Monitor, or registration. The Watchdog is an external one-way lifecycle
owner; monitored modules do not depend on it and it does not recover itself.

## Build and validation

Use Go 1.23 or newer. Building the WinUI 3 frontend, ScreenParser or PP-OCR
DirectML runtimes also requires the .NET 8 SDK on Windows.

Run checks proportional to the layer being changed. The full ordinary Go and
Rule validation is:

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

That command cross-builds and verifies the Go executable set. The unpackaged,
framework-dependent WinUI 3 frontend must be published on Windows into its own
payload directory:

```powershell
.\scripts\build-windows-assist-gui.ps1 -OutputDir .build\assist-gui -Version dev
```

The tag workflow publishes only `windows-assist-gui.zip` and its
`SHA256SUMS`. The ZIP contains the WinUI apphost, managed files, resources
and sibling Go backend. Extract it as a unit. For a local packaging check,
use `scripts/package-assist-gui.py` with the full GUI directory and backend.
See [Contributing](CONTRIBUTING.md).

The Harness builds a separate private runtime inventory from a trusted
checkout with `windows-runtime build`. Its 14 programs cover Capture, WGC,
observation, the Rule installer, event services, display, recording,
Watchdog, SFTP and the optional Tailscale adapter. The local
`windowsagent-release.json` and `SHA256SUMS` identify that exact build.
The diagnostic console, development clients, guides and Skills stay on the
Harness. Never replace the installed GUI-subsystem Capture executable with
`windows-capture-agent-console.exe`.

AssistGUI can show addresses before installation, open one temporary
pairing connection, copy a prompt and report installed health. It retains
local start, stop and Tailscale controls. The Harness selects the revision,
builds and transfers the verified inventory. Windows asks for local consent
and UAC before running the installer. See the
[setup design](docs/design/assist-gui-release-distribution.md) and
[Harness deployment workflow](.agents/skills/deploy-windowsagent-runtime/SKILL.md).

### Validate Action dependencies

`windows-action-check` is an offline development and release tool. It compiles
composite and streaming Starlark entrypoints, extracts static Action
dependencies, and rejects missing, cross-Rule, streaming-child, self, dynamic,
or cyclic calls.

```bash
go run ./cmd/windows-action-check --rules-dir Rules
go run ./cmd/windows-action-check --rules-dir Rules --json
```

Exit code `0` means valid, `1` means validation issues were found, and `2`
means the check could not run or write its report. The Capture Agent does not
run this checker at startup.

### Test the Windows runtime across processes

The Windows CI job runs a real Event Stream executable, interrupts its
writer and verifies recovery, cursor expiration and conditional appends.
The additional desktop test requires a signed-in interactive user and the
matching Capture Agent, WGC worker, Event Stream, Observation Job, Observer
and Script Runner binaries from the same build. Keep the named executable
in the foreground for the duration of the test.

```powershell
$bin = (Resolve-Path .build).Path
go test -v -count=1 -timeout=2m ./internal/runtimeacceptance -args "-windowsagent-bin=$bin" "-interactive-foreground=WindowsTerminal.exe"
```

Substitute the current foreground executable for the example. With no
`-interactive-foreground`, the desktop case is skipped. With neither flag,
both tests skip. Desktop acceptance requires **both** named tests to pass.
The tests use temporary copies, loopback listeners, an isolated event token
and a synthetic Rule with no Observer permissions. They exercise lost
acknowledgements, cancellation of a test child, competing ownership, Rule
hot replacement and revocation, and two forced restarts. They leave installed
binaries, Rules, settings and Scheduled Tasks untouched and send no input.

### Build DirectML runtime bundles

Build the ScreenParser runtime:

```bash
python3 tools/screenparser-runtime/publish.py \
  --dotnet "$(command -v dotnet)" \
  --output-dir "$PWD/.build/screenparser-directml"
```

Prepare the pinned PP-OCRv6 Small and PP-OCRv5 English Mobile artifacts and runtime:

```bash
python3 -m pip install -r tools/ppocr-model/requirements-build.in
python3 tools/ppocr-model/prepare.py \
  --output-dir "$PWD/.build/ppocr-w480-bundle" \
  --recognition-input-width 480
python3 tools/ppocr-runtime/publish.py \
  --dotnet "$(command -v dotnet)" \
  --output-dir "$PWD/.build/ppocr-directml"
cp "$PWD/.build/ppocr-directml/PpOcr.DirectML.exe" "$PWD/.build/ppocr-w480-bundle/"
```

PP-OCR Actions can opt into [Rule-owned FX filters](docs/design/ppocr-directml-runtime.md#rule-owned-fx-preprocessing).
Use the [example manifests and filters](docs/examples/ocr-fx/) to preview a
detection mask or the contrast of a single line with
`go run ./tools/ppocr-runtime/preview -help`. Each pass declares its own
image-processing backend. Inference stays on DirectML.

Production PP-OCR and ScreenParser paths validate pinned model/runtime
artifacts and disable CPU execution-provider fallback. See the
[PP-OCR design](docs/design/ppocr-directml-runtime.md) and
[ScreenParser design](docs/design/screenparser-action.md).

## Install and operate

### Capture Agent

For first installation from a Harness, use the [quick start](#quick-start).
For a local developer installation with prebuilt assets, run the following
in the signed-in user's interactive session. WGC requires that session.

```powershell
.\scripts\install-windows-capture-agent.ps1 `
  -ExecutablePath .\.build\windows-capture-agent.exe `
  -RulesPath .\Rules `
  -OCRRuntimeBundlePath .\.build\ppocr-w480-bundle `
  -AgentRunLevel Limited
```

The installer creates interactive-user Scheduled Tasks, copies required
observation processes and Rule-declared runtime assets, verifies GUI PE
subsystems, and checks the Capture Agent and Event Stream health endpoints. It
does not create an SCM service or change Windows Firewall.
`-RulesPath` supplies source descriptors for OCR dependencies. Fresh installs
initialize an empty `Rules/active.json`. Use [Rule deployment](#deploy-one-rule)
for executable payloads. Existing versioned installations keep their selection.

Use `-AgentRunLevel Highest` only when the installation intentionally requires
the installing user's elevated token. Packages cannot elevate themselves. For
an explicit development installation without Watchdog ownership, pass
`-StartupMode Standalone`.

A paired installation uses an elevated interactive Capture task after
operator approval. Its execution surface can run administrator operations.
The local installer checks process identity, elevation, user and session
and attempts rollback on failure. SFTP requires a separate opt-in. Recovery
retains the existing Rule store and Watchdog configuration. See
[the authorization model](docs/authorization.md).

Update only the installed Capture Agent binary set with the transactional
updater:

```powershell
.\scripts\update-windows-capture-agent.ps1 `
  -ExecutablePath .\.build\windows-capture-agent.exe
```

Keep the WGC worker, observation job, script runner and Observer from the
same build beside the Agent. Keep `windows-intent-deployment.ps1` beside
the updater for [F9 worker coordination](docs/design/windows-watchdog.md#f9-and-the-shared-wgc-worker).
The updater includes all three observation
executables when the installed Agent has observation support. It leaves
installed Rules unchanged.
The updater verifies subsystems and hashes before replacement, retains the
previous binaries, probes the interactive listener, and restores the previous
set if the new runtime does not become healthy.

### Standalone controller navigation

Extract the full `Navshift-win-x64.zip` and run `Navshift/navshift.exe` as a
normal user. Press **View + Menu**, release both buttons and select App, Game
or Off. See the [controls and build steps](apps/navshift/README.md) or
[繁體中文快速指南](apps/navshift/docs/QuickStart.txt).

Navshift has its own [build and release workflow](.github/workflows/navshift.yml)
and `navshift-v*` tags. Its ZIP includes the detector and pinned model. The
AssistGUI download and private runtime installer remain independent.
Pause other input automation while mapping a controller to the same desktop.

### Optional gamepad acceptance tool

[windows-gamepad](tools/gamepad/README.md) can publish private 12-byte
controller reports to one local consumer or create a temporary Xbox 360
controller with an existing ViGEmBus installation. Both modes check the
foreground and bound each press. Build and start the Windows x64 CLI separately.

### Local application guidance

Work from a trusted checkout. Match the foreground executable to its
`Rules/<Executable.exe>/` workspace, read `AGENTS.md` there and follow the
local `Skills/<name>/SKILL.md` routes. The Harness manages dependencies,
accounts and working profiles. Offline analysis uses this same checkout.

When upgrading an installation with the retired Companion, preview
`scripts/retire-windows-companion.ps1` in the interactive session. Verify
the installed hash against the previous build and use
`-Apply -ExpectedSha256 <hash>` during an authorized maintenance window.
This backs up the owned artifacts, removes the old task and binary,
restarts Watchdog if configured and verifies its remaining targets. Do
this before replacing the binary set. A repeated preview should report
`previouslyEnabled=false` and no binary hash.

[Realtime Action](tools/realtime_action/README.md) defaults to local Qwen4 Streaming
on the Harness. The [Go launcher](cmd/realtime-action/README.md#inference-profiles)
also accepts explicit OpenAI Realtime, Responses and compatible Chat
Completions profiles. An optional `tools` map selects each inference stage's
API, model, resolution, effort and token budget. Astra writes
a shared `task.guide` and [per-stage prompts](cmd/realtime-action/README.md#per-stage-task-prompts). Stability compares four
fresh frames in time order to check whether the screen is stable enough
to act on. `WAIT` ends that turn immediately. On `READY`, Observe reads the fourth frame,
Decide chooses one operation and Locate finds each required pointer target on that
same frame. The next turn checks a fresh capture after the receipt.
The [Go episode runner](cmd/realtime-action/README.md) keeps pulling
Evidence v1 during inference
and Windows input. The same executable also accepts an independent
[local device](cmd/realtime-action/device-protocol.md), including the
[Arc bridge](tools/realtime_action/arc_bridge/README.md), via
`--device-socket` without Windows. Read-only is the default. Input requires explicit
foreground, operation and action grants plus `--enable-input`. Left and
right clicks require a screen region or explicit full-screen access.
`CLICK` and `RIGHT` take optional ordered modifier keys. Explicit scopes
list allowed combinations in `scope.modifiedClicks`.
Keyboard grants separately limit single keys, ordered chords, timed
holds and Unicode text.
Astra checks the original goal after `DONE`. The experimental [Python CLI](tools/realtime_action/streaming/README.md)
uses the capture helper separately. The original GPT-Realtime prototype
is retired.

The optional [PoE2 Harness tools](Rules/PathOfExileSteam.exe/Tools/README.md) live in the source
checkout, outside the portable PC Skill. They combine supplied character exports
with backpack and stash scans, screen readings and an Act 1 Ice
Shot checklist. A separate command pairs a native PNG with the foreground
Rule's Currency tab layout for visual quantity reading. These reads need
no desktop input. The [snapshot](Rules/PathOfExileSteam.exe/Tools/README.md#take-a-snapshot) and
[item](Rules/PathOfExileSteam.exe/Skills/poe2-items/SKILL.md) commands use bounded
foreground input and overwrite the shared clipboard. The supervising model
selects items. A withdrawal ends in the backpack. The authorized
[merchant workflow](Rules/PathOfExileSteam.exe/Tools/README.md#doryani-and-a-single-approved-gold-sale)
opens Doryani, audits the backpack and verifies each sale against its quote.

Install the Action OSD after Event Stream is healthy:

```powershell
.\scripts\install-windows-action-osd.ps1 `
  -ExecutablePath .\.build\windows-action-osd.exe
```

The OSD is display-only, click-through, non-activating, and excluded from
capture by default. Its capture, recording, and Action indicators disclose
activity; they do not prove success.

Install the browser projection:

```powershell
.\scripts\install-windows-event-web.ps1 `
  -ExecutablePath .\.build\windows-event-web.exe
```

Event Web defaults to `0.0.0.0:8790` on a trusted LAN. The listener follows
IPv4 address changes without waiting for a particular DHCP lease. The
installer returns a hostname-based `web_url` for LAN clients and a local
`web_probe_url` for health checks. Open `http://127.0.0.1:8790/` on the
PC. Pass `-WebListen 127.0.0.1:8790` to limit access to that PC. Rerun
the Event Web installer to change an existing Scheduled Task. Binary
updates preserve its saved arguments.

Every client that can reach Event Web can read projected events and OSD
state without a browser token or TLS. Use it only on a trusted network.
The backend retains the Event Stream token. The installer leaves Windows
Firewall unchanged.

Install the elevated SFTP-only filesystem process:

```powershell
.\scripts\install-windows-sftp.ps1 `
  -ExecutablePath .\.build\windows-sftp.exe
```

Connect with the fixed protocol username. The maintained Harness client records
the first observed Ed25519 host key and rejects later changes:

```bash
sftp -P 2022 windowsagent@<windows-host>
```

The username does not select or impersonate a Windows account. Filesystem
permissions come from the dedicated Scheduled Task's Windows token. Shell,
exec, PTY, and forwarding requests are rejected.

Install the Evidence Recorder and Visual Log as independent resident control
processes. Select an installed Rule with both `Evidence/config.json` and
`VisualLog/config.json`. Both must name the same frame tap and identify the
owning executable. Replace the example Rule ID with that installed name.

```powershell
.\scripts\install-windows-observation-processes.ps1 `
  -RuleId "Example.exe" `
  -EvidenceExecutablePath .\.build\windows-evidence-recorder.exe `
  -VisualLogExecutablePath .\.build\windows-visual-log.exe `
  -VisualLogModelBaseURL http://<model-host>:8001/v1
```

The Rule selects settings at process startup. During a run the entire primary
monitor is recorded, including launchers, crash reports, the desktop and other
applications. Visual Log may send these frames to the configured model endpoint.
The recording profile stays fixed. Each observation tracks the actual foreground
and its installed Rule. Input still requires independent authorization.

Evidence remains idle until an authenticated finite run is requested. The
shipped profiles record 1080p H.264 at 1 FPS for 20 minutes by default.
`POST /v1/evidence/runs` accepts `durationSeconds` from 1 through 3600 and an
optional `recordingFps` from 1 through 30. A PC-local reader can subscribe to
`GET /v1/evidence/runs/{runId}/stream?fps=15` for native pixels or request a
short diagnostic history configured at run start. These requests share one
WGC session. WGC includes the visible system cursor in the native stream,
recording, history and 1 Hz event tap. Existing schema 3 profiles with
`recording.includeCursor: false` remain compatible. This field is retired.
The recorder uses a [D3D12 COPY queue](docs/design/evidence-recorder-runtime.md#gpu-readback)
for GPU readback on supported adapters and D3D11 staging on D3D11-only
adapters. A requested cadence still depends on fresh compositor frames
and reader throughput.

For [on-demand native pull](docs/design/evidence-pull-transport.md), attach
to a recording with `POST /v1/evidence/runs/{runId}/readers?fps=15`. GET the
returned `frame` path once per observation. Add `?fresh=1` after an input
receipt to require both a later capture start and a later compositor
timestamp. DELETE the reader's `Location` to release demand. Windows
encodes only on request. The reader may supply `knownSha256` to skip
transferring identical pixels.

Remote pull is opt-in. The observation installer accepts
`-EvidencePullConfig <absolute-path>` for a private mutual TLS profile.
Choose a dedicated listener or a Windows-initiated connection to a fixed
Harness endpoint. In the latter case the owner calls the authenticated
loopback `POST /v1/evidence/runs/{runId}/connect` once the Harness is ready.
The Harness requests each image in both modes.

To end one run early, send an authenticated,
bodyless `POST /v1/evidence/runs/{runId}/stop` to Evidence and follow that
run until finalization. See the [recording contract](docs/design/evidence-recorder-runtime.md).
Runs cannot be extended, paused or deleted. Visual Log passively consumes fresh
PC-local Evidence frames and appends untrusted descriptions. It cannot start,
extend, or stop Evidence. Gemma indexing is optional. Installation and repair
validate local configuration without contacting the model. An offline model
can leave the entire index empty while the producer is healthy and Evidence
records every frame. Verify coverage against the Evidence manifest.

After installing all managed components, install an operator-authored Watchdog
configuration:

```powershell
.\scripts\install-windows-watchdog.ps1 `
  -ExecutablePath .\.build\windows-watchdog.exe `
  -ConfigPath .\watchdog-config.json
```

The Watchdog owns process availability and dependency order only. Its own
Scheduled Task has no automatic restart. A Watchdog crash leaves other modules
running and requires explicit diagnosis.

On an existing installation, run `scripts/repair-windows-watchdog-startup.ps1`
to preview competing sign-in triggers. `-Apply` removes only verified targets'
redundant logon triggers. Save the returned backup ID for `-Restore <id>`.
The Watchdog's own sign-in preference is preserved. Install and binary update
reject competing startup owners before replacing the runtime.

Each recovery checks its declared dependencies and probes readiness within a
per-target startup budget before applying normal failure thresholds. See the
[Watchdog contract and interactive acceptance](docs/design/windows-watchdog.md).

### OCR on a stored capture

To recognize and recheck text on the same frame, request a native PNG once.
Send `POST /v1/captures/{id}/ocr` with its SHA-256, foreground process ID,
matched Rule ID and generation, a declared OCR runtime profile and a rectangle
in native pixels. Use the same capture ID for every line confirmation. A
profile may expose a named filter preset. Omitting the preset uses the
original pixels. The Agent checks the active Rule and foreground on each read.
The [capture OCR contract](docs/design/ppocr-directml-runtime.md#ocr-on-a-stored-capture)
describes limits, errors and returned evidence.

### ScreenParser capture analysis

Send an empty `POST /v1/captures/{id}/ui-elements` for one stored capture.
This endpoint works without a matching Rule. It requires the model in
[`profile.json`](internal/screenparser/profile.json) and the exact win-x64
console worker pinned by `runtimeHash` in [the launcher](internal/screenparser/parser.go).
The launcher resolves the worker under
`screenparser/runtimes/screenparser-onnx-dml-v1/<sha256>/` in the agent data
directory next to `bin`. Stage a new build side by side, verify its digest
and run one complete inference with `kind=action` before changing the pin.
Earlier builds shared the runtime ID. Some reject `--request` and others
require `kind=preprocessor`. The launcher never retries with a different
worker or CPU provider.

### ScreenParser Action

Install the finite ScreenParser runtime and pinned model for the owning Rule:

```powershell
.\scripts\install-windows-screenparser.ps1 `
  -RulePath .\Rules\Palworld-Win64-Shipping.exe `
  -ModelPath C:\absolute\path\to\screenparser-v2.onnx `
  -RuntimeBundlePath C:\absolute\path\to\screenparser-directml
```

The Action catalog marks `screenparser-onnx-dml-v1` as external. The offline
checker verifies the declared Action, target, model digest format, FP16 and
DirectML device. The separate process validates the full manifest, model
bytes and caller-supplied, hash-pinned RGB24 frame on each invocation and
exits. The installer removes owned legacy ScreenParser and scene reducer tasks
during an upgrade.

## Deploy from macOS

### Deploy binaries

Use [the configured PC](.agents/skills/use-windows-pc/references/pc-env.md)
with Windows Execution and SFTP enabled. Build a private candidate on the
Harness, then preview it without stopping the runtime.

```bash
work=$(mktemp -d)
go run ./cmd/windows-runtime build --out "$work/runtime"
go run ./cmd/windows-runtime verify --dir "$work/runtime"
./scripts/deploy-windows-agent.sh --dir "$work/runtime" --validate-only
```

Review the result and arrange an authorized restart window before applying
the same verified candidate.

```bash
./scripts/deploy-windows-agent.sh --dir "$work/runtime" --apply
```

The [Windows coordinator](scripts/deploy-windows-binaries.ps1) maps installed
tasks, verifies hashes and health, preserves task actions and attempts a
verified restore on failure. The Harness checks the transaction ID,
inventory, live version and Rule generations. Use `--receipt-dir` with a
private directory outside the checkout to retain receipts. A lost connection requires checking the same
receipt before any new submission. Keep failed staging data private.

If F9 holds the installed WGC worker, the preview reports `f9=planned`.
Apply asks the idle listener to quit and restores it after the update or
rollback. A busy listener or an unverified owner blocks the update before
task shutdown. A stopped listener stays stopped. See
[F9 recovery evidence](docs/design/windows-watchdog.md#f9-and-the-shared-wgc-worker).

Preflight reports the installed startup budgets and suggested increases in
`previous_plan.recommended_changes`. `--migrate-startup-grace` raises short
budgets, including the 120-second Evidence Recorder allowance, and preserves
longer values. `--migrate-projection-health` adds missing loopback readiness
probes to configured Action OSD and Event Web targets. Either option can be
used independently. Preview both changes before applying them.

```bash
./scripts/deploy-windows-agent.sh --dir "$work/runtime" --migrate-startup-grace --migrate-projection-health --validate-only
./scripts/deploy-windows-agent.sh --dir "$work/runtime" --migrate-startup-grace --migrate-projection-health --apply
```

Migration backs up the original bytes and restores them if publication fails.
Ordinary binary updates
preserve the operator's configuration. Neither path registers Tasks, changes
triggers or model endpoints, or starts an Evidence or Visual Log run.

The deployer waits for a completed healthy cycle from the new Watchdog before
independently verifying the runtime. The dependency graph determines the
startup deadline. `--timeout-seconds` sets the minimum startup allowance and
the per-operation stop and copy timeout. See [startup and rollback evidence](docs/design/windows-watchdog.md#binary-deployment).

### Repair installed companions

If an unhealthy companion blocks a full deployment, select just the affected
components with repeated `--repair-target` flags. Supported names are
`action-osd`, `event-web`, `visual-log` and `watchdog`. Use a verified private
runtime and the last successful full deployment receipt for this PC, or the
latest successful component repair receipt based on it. Keep both copies of
the receipt, on the Harness and PC. A preview receipt cannot be used as a
baseline.

```bash
repair=(--dir "$work/runtime" --receipt-dir "$private/receipts"
        --repair-baseline "$private/last-success.json"
        --repair-target action-osd --repair-target event-web)
./scripts/deploy-windows-agent.sh "${repair[@]}" --validate-only
# Review the selected files and confirm the restart window before applying.
./scripts/deploy-windows-agent.sh "${repair[@]}" --apply
```

The [repair coordinator](scripts/repair-windows-components.ps1) checks the
receipt digest, installed hashes, interactive task identities, idle Evidence
and Rules, unselected target health and a current Microsoft Defender scan.
It pauses Watchdog and the selected running companions, verifies their
replacements and checks a full Watchdog cycle. It attempts rollback on error.
Only a missing Visual Log task can be recreated, using the previous reviewed
arguments and no triggers. Repair preserves Rules, endpoints, Defender
settings and the original full inventory. Retain the new receipt for the next
repair. If a baseline is missing or the scan reports a detection, investigate
before proceeding.

### Build a Rule

Use a trusted Git checkout. Validate the local guide, Skills, source
contracts and projected dependencies before publishing. These commands
only touch the local machine.

```bash
go run ./cmd/windows-rule check --all --json
go run ./cmd/windows-rule check PathOfExileSteam.exe --json
mkdir -p .build
go run ./cmd/windows-rule build PathOfExileSteam.exe --out .build/poe2-v7 --json
go run ./cmd/windows-rule verify PathOfExileSteam.exe --candidate .build/poe2-v7 --json
go run ./cmd/windows-rule diff PathOfExileSteam.exe --base .build/poe2-v7 --json
```

Build requires a new output directory. Keep its `manifest.json` beside
`payload/`. The manifest records the source Git revision and scoped dirty
flag. The generation covers the emitted files. A local guide, Skill or
`TASK.md` edit alone transfers zero runtime bytes. See the
[projection and version contract](docs/design/repository-first-rule-workspaces.md#build-the-windows-payload).

### Compare local and installed Rules

```bash
go run ./cmd/windows-rule list --json
go run ./cmd/windows-rule status PathOfExileSteam.exe --json
```

These commands only read Capture HTTP and the local checkout. `list` shows
the union of workspaces and installations. `status` reports `matched`,
`different`, `local_only`, `remote_only` or `absent`. A generation match
compares runtime bytes, independent of Git revision and deployment time.
A guide-only update can change local provenance while the installed
generation stays current.

### Deploy one Rule

Use the configured [PC environment](.agents/skills/use-windows-pc/SKILL.md)
and the [Rule deployment workflow](.agents/skills/deploy-windowsagent-rule/SKILL.md).
Compare the frozen candidate with the installed generation. A no-op transfers
no payload and writes no plan. Review the source revision, scoped dirty flag,
changed paths, transfer bytes and both base identities before publishing.

```bash
go run ./cmd/windows-rule diff PathOfExileSteam.exe --candidate .build/poe2-v7 --plan .build/poe2-plan.json --json
go run ./cmd/windows-rule deploy PathOfExileSteam.exe --candidate .build/poe2-v7 --plan .build/poe2-plan.json --json
go run ./cmd/windows-rule verify PathOfExileSteam.exe --json
go run ./cmd/windows-rule history PathOfExileSteam.exe --json
```

SFTP transfers the plan, inventory and changed files. Windows Execution runs
`windows-rule-install.exe` once. The installer verifies the full candidate,
checks the latest generation and deployment ID under a lock, then atomically
replaces `Rules/active.json`. Capture and Watchdog stay running. A stale
plan requires a new diff. A lost response requires `windows-rule reconcile
--transaction <deployment-id>`. Verify a retained rollback with
`windows-rule rollback <exe> --to <deployment-id>` followed by `verify`.
Rollback creates a new deployment ID. Check the live foreground and observe
the requested outcome independently.

Use this same workflow to add, edit, remove or roll back Evidence and Visual
Log configurations. Visual Log requires Evidence for the same executable
and frame tap. The next Rule match sees the new generation. Each running
observation process keeps the configuration it loaded at startup, even
when a new recording starts. At its next launch it reads the selected Rule
again and fails explicitly if its required configuration has been removed.
Rule publication leaves Scheduled Tasks and resident processes alone.

### Upgrade a legacy Rule store

Coordinate a v6 upgrade with a binary maintenance window. From the matching
checkout run `go run ./cmd/windows-rule migrate --installer
.build/windows-rule-install.exe --json`. This prepares a sibling tree from
the installed dependencies. It refuses descriptor, dependency or Rule-set
drift. It leaves the running installation unchanged.

Supply the reviewed `migration.deploymentId`, `planSha256` and
`migration.result.indexSha256` as `-RuleMigrationId`, `-RulePlanSha256` and
`-RuleIndexSha256` to [the binary coordinator](scripts/deploy-windows-binaries.ps1)
alongside its normal payload root, deployment ID and checksum manifest digest.
Keep `windows-intent-deployment.ps1` alongside the coordinator and include
that exact installer binary. The coordinator rechecks the preparation,
stops readers, switches both trees and verifies all live catalogs. It restores
the previous installation on failure. Retain the migration backup under
`RuleDeployments/migrations/<migration-id>/previous`. Fresh installations
and ordinary hot updates skip this migration.

## HTTP API

The Capture Agent surface on port `8787` is:

```text
GET  /healthz
GET  /v1/status
GET  /v1/processes
POST /v1/captures
GET  /v1/captures/latest
GET  /v1/captures/latest/content
GET  /v1/captures/{id}
GET  /v1/captures/{id}/content
POST /v1/captures/{id}/ocr
POST /v1/captures/{id}/ui-elements

GET  /v1/rules
GET  /v1/rules/{rule-id}/status
GET  /v1/rules/{rule-id}/scripts
GET  /v3/rules/{rule-id}/actions
GET  /v3/rules/{rule-id}/registrations
GET  /v3/rules/{rule-id}/action-sequence-tool
GET  /v4/rules/{rule-id}/runtimes

POST /v1/scripts/run
POST /v1/actions/invoke
POST /v1/action-sequences/invoke
POST /v1/reaction-actions/register
POST /v1/starlark-actions/invoke
POST /v1/executions/invoke
POST /v1/key-inputs/invoke
POST /v1/pointer-inputs/invoke
GET  /v1/action-invocations/{invocation-id}
GET  /v1/action-invocations/{invocation-id}/events?after={cursor}
POST /v1/action-invocations/{invocation-id}/stop
```

### Process inventory

Read the current process and Service Control Manager snapshots without
parameters:

```powershell
curl.exe http://127.0.0.1:8787/v1/processes
```

Rows are generated on demand and are not cached or written to the event
journal. Services relate to processes only through matching nonzero PIDs. Zero
means that the service has no current hosting process; it is not joined to a
PID 0 process row. Unavailable enrichment fields are `null`, not guessed from
another provider.

### Capture and Rule discovery

Create a lossless capture and download its content:

```powershell
curl.exe `
  -H "Content-Type: application/json" `
  --data-binary '{"profile":"native-png","include_cursor":false}' `
  http://127.0.0.1:8787/v1/captures

curl.exe `
  -o capture.png `
  http://127.0.0.1:8787/v1/captures/latest/content
```

Every capture samples foreground identity after WGC produces the frame and
resolves the executable against one selection in `Rules/active.json`. A
matched response supplies `rule.id`, `rule.schemaVersion`, `rule.generation`
and links to the Script, Action, registration and runtime catalogs. Read the
corresponding `AGENTS.md` and Skills in the local checkout. An unmatched
foreground remains valid. Missing foreground identity and an invalid active
Rule fail explicitly. Previously committed captures retain their original
metadata and can lack version information.

One full capture runs at a time. Up to two additional requests wait within
their original capture deadlines. Further requests receive `409 capture_busy`.

### Check a Rule version before acting

`GET /v1/rules` returns `{"rules":[...]}` and `GET /v1/rules/{rule-id}/status`
returns a single installation. They report schema, generation, deployment ID,
installation time, source provenance, total and public Action counts,
`supportsExpectedRule` and active invocation references. Each reference
records the invocation ID and its pinned generation, which can predate a
hot update. These endpoints work with the application closed. Only a fresh
capture establishes foreground identity.

Compare the capture with the top-level `generation` on each catalog.
The Sequence tool uses `X-Rule-Generation` and binds the same generation in
its strict argument schema. On an Action, Script, Sequence or Reaction that
depends on earlier evidence, include the following field alongside the normal
request fields. Substitute the exact identity from that evidence.

```json
{"expectedRule":{"id":"Example.exe","generation":"<64 lowercase hex digits>"}}
```

Require `supportsExpectedRule: true` for version-sensitive work. The host
checks the pinned snapshot before admission. HTTP 409
`rule_generation_conflict` includes `error.expected`, `error.actual` and
`error.request_id`. Stop, refresh the evidence and repeat any required review
and approval. Never automatically replay input. Independent requests may
omit the field. Keep foreground, freshness and domain checks in either case.

### Invoke Actions

Each entry in `GET /v3/rules/{rule-id}/actions` has an `invocation` object.
Select entries with `actionApi: true` for `/v1/actions/invoke`. Only public
finite observations also have `scriptApi: true`. The `sequenceEligible` flag
separately reflects the Rule's allowlist. These flags describe supported
routes and do not establish runtime health or model availability.

The static runtime registry matches each package inspector to its execution
handler and supported completion. A mode of `agent` indicates a hosted
runtime. Calling an `external` or `unsupported` entry returns HTTP 422 with
`action_runtime_external` or `action_runtime_unsupported` before admission.
The offline checker rejects unknown runtimes, incompatible completions and
calls to external children. Internal Actions remain hidden from public routes.

Discover the current catalog and invoke one schema-valid Action:

```powershell
curl.exe http://127.0.0.1:8787/v3/rules/CrimsonDesert.exe/actions

curl.exe `
  -H "Content-Type: application/json" `
  --data-binary '{"actionId":"crimson-desert/inventory","inputs":{}}' `
  http://127.0.0.1:8787/v1/actions/invoke
```

A finite Action returns HTTP `200` with terminal output. A streaming Action
returns HTTP `202`, a durable invocation ID, and watch information. Follow the
returned NDJSON event URL until completion, failure, or cancellation. A stop
target is present only when the Action declares itself interruptible.

Register a [one-shot visual watch](docs/design/reaction-action.md) with
`POST /v1/reaction-actions/register` while Visual Log is active and Evidence is
recording to the shared frame tap. Follow the returned invocation for the watch
result and the target's invocation after a match.

For an ephemeral plan, fetch
`/v3/rules/{rule-id}/action-sequence-tool` and send its schema-valid arguments
to `/v1/action-sequences/invoke`. All steps are preflighted before the first
Action starts.

### Invoke general Windows operations

Upload and invoke one ephemeral Starlark package:

```bash
go run ./cmd/windows-starlark-invoke \
  --url http://<windows-host>:8787 \
  --package docs/examples/windows-starlark-hello \
  --inputs /absolute/path/to/inputs.json
```

The local client validates and packages the request, then prints the remote
JSON unchanged. An accepted HTTP `202` proves only that Windows accepted the
invocation; inspect the durable terminal result and declared postconditions.

Run one structured process operation without a Starlark package:

```bash
go run ./cmd/windows-exec run \
  --url http://<windows-host>:8787 \
  --executable whoami.exe
```

Arguments remain individual CLI and JSON array elements. The client does not
insert a command string, switch to SSH or another runtime, or interpret a
nonzero child exit as transport failure. Captured stdout and stderr are each
limited to 65,536 bytes by default and may only be configured lower; exceeding
the limit terminates the owned process tree with an explicit
`EXEC_OUTPUT_LIMIT_EXCEEDED` failure. Large logs belong in an explicitly named
Windows file retrieved through the separate SFTP data plane, while the process
result returns only bounded metadata.

Send one foreground-pinned scan-code press using identity from a fresh capture:

```bash
go run ./cmd/windows-key press \
  --url http://<windows-host>:8787 \
  --key Key_Home \
  --hold 180ms \
  --expected-process-id 1234 \
  --expected-executable-name Game.exe \
  --expected-executable-path 'C:\Games\Game.exe'
```

Use the same URL and three foreground flags for each keyboard operation.
The Go CLI uses durations. The portable Skill client uses `key <operation>`
and integer `--hold-ms`. Both submit `POST /v1/key-inputs/invoke` with
`schemaVersion: 1` and an exact `expectedForeground`.

| Go CLI arguments | Additional JSON fields | Limits |
| --- | --- | --- |
| `press --key Key_Home --hold 40ms` | `"key":"Key_Home","holdMs":40` | 1–1000 ms, legacy default |
| `chord --keys Key_Win,Key_D --hold 40ms` | `"operation":"chord","keys":["Key_Win","Key_D"],"holdMs":40` | 2–8 keys, 1–1000 ms |
| `hold --keys Key_LeftShift,Key_W --hold 3s` | `"operation":"hold","keys":["Key_LeftShift","Key_W"],"holdMs":3000` | 1–8 keys, 1–30000 ms |
| `text --text '你好 😀'` | `"operation":"text","text":"你好 😀"` | 1–256 Unicode code points, no NUL |

[Keyboard behavior and keys](docs/design/windows-action-runtime.md#direct-keyboard-operations)
cover release order, foreground changes and Unicode support. Use the returned
stop target to interrupt a hold. Never send secrets over the unauthenticated
listener or in command arguments.

Foreground mismatch or drift, key conflicts, injection failure, and release
failure remain explicit `INPUT_*` errors. Completion is evidence of the key
operation only.

Literal pointer input also works with an unmatched foreground executable:

```bash
python3 .agents/skills/use-windows-pc/scripts/windowsagent_client.py \
  --url http://<windows-host>:8787 pointer click \
  --x 800 --y 400 --hold-ms 40 \
  --expected-process-id 1234 \
  --expected-executable-name Game.exe \
  --expected-executable-path 'C:\Games\Game.exe'
```

These example coordinates are native primary-monitor pixels; select real
coordinates from a fresh native-density capture. The request is sent to
`POST /v1/pointer-inputs/invoke` and follows the same durable status, watch,
stop, and terminal-result contract as direct key input. Use
`pointer click-current-position` to click without moving the cursor.
Coordinate clicks wait 40 ms after moving so message-driven UI can update its
position and hover state, then check the foreground again before pressing.
`holdMs` remains the duration of the button hold.

For one [modified click](docs/design/windows-action-runtime.md#modified-clicks),
the Go runner sends `operation: "modified-click"` to that endpoint with
`chord`, the point and the hold time. The host owns the button and keys
through release. Separate key and pointer requests cannot express this gesture.

The same foreground flags are required for each of these commands. Substitute
the appropriate command and coordinates in the example above.

| Command | Behavior |
| --- | --- |
| `pointer state` | Read cursor and button state without injecting input. |
| `pointer move --x 800 --y 400` | Move the cursor without pressing a button. |
| `pointer right-click --x 800 --y 400 --hold-ms 40` | Press and release the right button for a 1–2000 ms hold. |
| `pointer drag --x 800 --y 400 --to-x 960 --to-y 450 --duration-ms 240` | Drag with the left button to the requested endpoint over 32–2000 ms. |
| `pointer scroll --x 800 --y 400 --notches -2` | Scroll vertically by 1–12 wheel steps. Positive scrolls up, negative down. |

These five operations return an `observed` sample with `x`, `y`, `leftDown`,
`rightDown`, `middleDown` and UTC `sampledAt`. Compare it with the commanded
`screenX` and `screenY` (the endpoint for drag, the sample itself for state).
The cursor must be on the primary screen. A pressed button blocks these new
gestures except for read-only `state`. A drag rechecks foreground while moving
and attempts release even on cancellation or failure. A fresh capture is
needed to verify any application effect.

Direct move, left and right click (including modified clicks), and drag requests
accept optional `springMove: true` for a critically damped approach from the
current native cursor position. The result echoes this flag. Omission keeps
immediate positioning. For a drag this applies only before button-down.

Direct drag requests accept optional `springDrag: true` for critically damped
travel over the supplied `durationMs`. The result echoes the flag. Omission
keeps constant-speed playback.

Direct drag terminal statuses also carry optional `diagnostics.drag` in
the journal and HTTP response. This evidence survives failure and cancellation
independently of successful output. The bounded trace records Windows calls
and cursor/button samples. It cannot establish which events an application
processed. See [drag diagnostics](cmd/realtime-action/README.md#drag-diagnostics).

For a bounded sequence of literal inputs and waits, a caller-authored
`windows-starlark-action-v1` package can use `windows.input.press`,
`windows.input.chord`, `windows.input.hold`, `windows.input.text`,
`windows.pointer.click`, `windows.pointer.click_current`, and `task.sleep`.
Neither adapter resolves a Rule. Each input revalidates the caller's exact
foreground PID/name/path. See the
[two-point example](docs/examples/windows-starlark-pointer-cycle/TASK.md).
Rule Actions continue to own domain bindings, classifiers, and postconditions.

### Companion APIs

Companion services keep separate control endpoints.

| Process | Default listener | Authentication | Surface |
| --- | --- | --- | --- |
| Event Stream | `127.0.0.1:8788` | Bearer token except health | append, replay, time range, NDJSON stream |
| Event Web | `0.0.0.0:8790` | none; trusted-network reachability | read-only browser timeline and exact OSD projection |
| Action OSD readiness | `127.0.0.1:8794` | loopback only | `GET /healthz` for stream, projection and window progress |
| Event Web readiness | `127.0.0.1:8795` | loopback only | `GET /healthz` for stream and projection health |
| Visual Log | `127.0.0.1:8789` | bearer token except health | read-only status |
| Evidence Recorder | `127.0.0.1:8792` | bearer token except health | finite runs, status, native stream and pull, freshness barrier, optional outbound connection, diagnostic history, UTC range ZIP, contact sheet |
| [Evidence remote pull](docs/design/evidence-pull-transport.md) | disabled | mutual TLS 1.3 | reader lifecycle, native frame requests and clock barrier |
| SFTP health | `127.0.0.1:8793` | none | health only |
| SFTP | `0.0.0.0:2022` | SSH `none`; persistent host identity | filesystem operations only |

[Event Stream](docs/design/event-stream-runtime.md) keeps segmented JSONL
and a rebuildable bbolt index. Upgrade Event Stream with the Agent, OSD and
Event Web. Preserve the entire journal directory. Replay is unlimited by
default. Old Action statuses remain available after eviction and restart.

Event and Evidence token files, journals, captures, video, OCR results, model
keys, and logs are private operator state. Do not commit
or publish them.

## Rules and Actions

`Rules/<Executable.exe>/rule.json` is the source of truth for that executable's
current Actions, runtime profiles, sequence allowlist and registrations.
The [workspace contract](docs/design/repository-first-rule-workspaces.md)
defines local guidance and Skill routing. Each Action package owns its `TASK.md`, schemas, manifest,
implementation, coordinates, binding source, classifier, and postcondition.

The repository currently ships Rules for:

| Executable | Responsibility |
| --- | --- |
| `CrimsonDesert.exe` | finite inventory observation |
| `Cyberpunk2077.exe` | foreground-bound pointer operations |
| `EliteDangerous64.exe` | finite observations, resident OCR, binding-resolved input, and supervised streaming workflows |
| `Palworld-Win64-Shipping.exe` | finite ScreenParser UI-element inference |
| `PathOfExileSteam.exe` | [PoE2 inventory scan](Rules/PathOfExileSteam.exe/Actions/inventory-scan/TASK.md), [backpack audit](Rules/PathOfExileSteam.exe/Actions/backpack-audit/TASK.md), [stash withdrawals](Rules/PathOfExileSteam.exe/Actions/stash-withdraw/TASK.md), [quick or positioned uncut gem withdrawals](Rules/PathOfExileSteam.exe/Actions/withdraw-gems/TASK.md), [verified returns](Rules/PathOfExileSteam.exe/Actions/return-gem/TASK.md), [bottom-row inspection and compaction](Rules/PathOfExileSteam.exe/Actions/compact-bottom-row/TASK.md) with optional [Dexter visual targets](tools/dexter/README.md) |

Do not treat this table as an Action catalog. Read the files on disk during
development or the live Rule endpoints while operating an installed Agent.
Request-time Rule loading means a valid Rule-tree publication does not require
an Agent restart.

New or changed observation packages must follow the
[Script Package development contract](docs/script-development-contract.md).
New or changed Actions require loader, behavior, negative-path, schema,
manifest, and dependency validation. Agent-facing Rule guidance must also pass
the [OpenCode black-box acceptance contract](docs/testing/opencode-black-box-acceptance-contract.md).

## Security boundaries

- Bonjour only advertises an open setup session on the selected LAN.
  Treat discovery results as untrusted hints. Verify the PC certificate
  fingerprint from the operator and approve the matching Harness code locally.
  Setup encryption ends with that connection.

- Network reachability is the trust boundary for port `8787`. Structured
  requests and foreground validation improve correctness; they do not provide
  authentication or authorization.
- SFTP accepts no client credential. Clients persist the first observed host
  key and reject later key changes; restrict network reachability independently.
- Event, Visual Log, and Evidence processes use separate
  authenticated control planes. Do not reuse their tokens or expose loopback
  listeners through the Capture Agent.
- Evidence remote readers use dedicated client certificates. They can
  observe the entire primary display across foreground changes. Keep the
  local control token, TLS keys and trust configuration private.
- Event Web is an unauthenticated read-only projection. It listens on all
  IPv4 interfaces by default. Keep it on a trusted network.
- The installers do not alter Windows Firewall.
- Do not run the Capture Agent as a traditional Windows service.
- Captures and logs may disclose process paths, usernames, window titles,
  visible documents, game state, or account information.
- Crash dumps can contain process memory. Keep them local and bounded.
- Rules are trusted local packages. The public repository must not contain
  credentials, private hosts, screenshots, save files, memory dumps, OCR
  results, event journals, or operator configuration.
- There is no silent fallback to another capture backend, execution provider,
  model, precision, Rule, Action, decoder, binding, or algorithm.

Read [SECURITY.md](SECURITY.md) before deployment or vulnerability reporting.

## Project map

This is an ownership map rather than an exhaustive directory inventory:

```text
apps/navshift/                standalone gamepad navigation app, HUD, worker and profiles
cmd/                          thin executable composition and client entrypoints
internal/capture*/            capture contracts, activity signal and frame-bound OCR
internal/wgc*/                persistent WGC worker and versioned worker protocol
internal/foreground/          foreground process observation
internal/codexremote/         Paired Windows Remote controller and bounded Desktop RPCs
internal/intent/              F9 capture, retained snapshots, forwarding and OSD
internal/osdxml/              display-only scene format for annotations
internal/screenosd/           protected drawing, visual verification and standalone host
tools/windows_companion/      shared Mac artifacts, capture helper and transport
tools/windows_intent/         F9 build, setup, EXE policies and Desktop file reads
tools/windows_osd/            standalone build and per-conversation display client
internal/rules/               Rule loading and live navigation
internal/ruleworkspace/       local Skill metadata and workspace validation
internal/rulepackage/         runtime projection and payload verification
internal/ruleinventory/       portable generation and package digests
internal/observation*/        finite observation Job, launcher, and protocols
internal/scriptrunner/        isolated Starlark and generic native-library FFI
internal/puredecision/        permission-free JSON decision runtime
internal/invocation/          shared admission, cancellation, journal and recovery
internal/action*/             Action loading, adapters, checks, and sequences
internal/*input*/             foreground-bound keyboard input ownership
internal/*pointer*/           foreground-bound pointer operations
internal/ocr*/                raw OCR Action and resident-worker contracts
internal/event*/              event journal clients, HTTP API, and Web projection
internal/evidence*/           finite recording, shared live readers and native pull transport
internal/visuallog*/          passive visual-log producer and status API
internal/sftpruntime/         SFTP-only server, host identity, and health
internal/watchdog/            external process probes and bounded recovery
internal/windowsautomation/   ephemeral general Windows Starlark runtime
internal/windowsexec/         structured process and PowerShell-file runtime
cmd/windows-runtime/          Harness build, verify, discovery and pairing
internal/bootstrap/           DNS-SD, one-time TLS setup and closed inventory transfer
internal/releasecatalog/      private runtime catalog and PE verification
internal/assistgui/           AssistGUI access-information model
internal/assistlifecycle/     verified installed Watchdog start/stop lifecycle
ui/windows-assist-gui/        unpackaged framework-dependent C# WinUI 3 frontend
Rules/<Executable.exe>/       local Rule v7 workspaces and guidance
runtimes/                     self-contained external inference and Tailscale runtimes
tools/                        model preparation, publishing, and diagnostics
scripts/                      install, update, deploy, and operator helpers
docs/design/                  maintained maturity registry and design documents
docs/protocol/                runtime protocol usage
docs/testing/                 black-box and external acceptance contracts
```

Core capabilities belong in distinct `internal` packages with explicit API and
runtime contracts. Game or application semantics remain in the owning Rule.

## Contributing and license

See [CONTRIBUTING.md](CONTRIBUTING.md) for development and validation rules and
[SECURITY.md](SECURITY.md) for private vulnerability reporting. WindowsAgent is
available under the [MIT License](LICENSE).
