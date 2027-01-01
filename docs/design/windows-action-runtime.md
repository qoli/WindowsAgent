# Windows Action Runtime

## Status

**Partially landed.** The game-neutral `windows-key-action-v1` runtime
implements serialized, foreground-bound keyboard presses and one non-blocking
held-key lease through Windows scan-code `SendInput`. A host-owned direct keyboard
surface is implemented for callers that already hold a fresh exact foreground
identity. Signed-in Windows tests cover direct clicks, pointer readback,
modified left and right clicks, selected keyboard operations and ephemeral
Starlark composition. See [interactive acceptance](#interactive-acceptance)
for the cases and remaining checks. Renewable direct leases remain deferred.

## Boundary

The keyboard runtime has two adapters over one controller, lock, foreground validator,
lease-conflict table, scan-code driver, and release behavior:

- a Rule-owned package maps a schema-valid selection to one
  manifest-declared binding; the caller cannot provide an undeclared physical
  key;
- `POST /v1/key-inputs/invoke` accepts a press, chord, bounded hold or Unicode text from an operator that supplies the exact process ID, executable name,
  and absolute executable path from a fresh foreground observation.

A Rule package selects one of two binding sources:

- `literal-key-v1` declares a canonical key directly in each binding;
- `frontier-active-preset-v1` declares an Elite logical control such as
  `SetSpeed100` or `UI_Select` and resolves its physical key from the active
  Frontier preset.

The host assembles trusted control resolvers in `internal/keybinding/builtin`.
A resolver declares one source and its owning executable. The offline
checker, preflight and input controller check that pairing before reading
any user files. A Rule cannot provide a resolver or a filesystem root.
The Frontier adapter owns the existing `--frontier-bindings-root` option
and its LocalAppData default. Only `EliteDangerous64.exe` may select it.

Both adapters use the same `windowsinput` driver. Regular input packages
declare a `press` or `lease` gesture. Internal copy packages are described below. A press has a default hold time from 1
to 1000 milliseconds. A
package may expose one schema-validated integer input as an explicit hold-time
override within manifest-declared minimum and maximum bounds; physical keys
remain non-callable input. Lease packages expose explicit `START`, `RENEW`, and
`STOP`. Only one lease is active in the controller at once. A lease normally
owns one resolved key; a compound Frontier binding may own exactly two
distinct controls for overlapping diagonal input under the same lease ID. A
package-declared one through ten second duration bounds each renewal; the
shipped Elite attitude hold uses 2500 ms. A press Action may run while a lease
remains active only when its resolved physical key differs from every held
key. Aliases of the same Windows virtual key also conflict before injection.
Explicit stop, expiry, streaming failure compensation and Agent shutdown
release the same resolved key or key pair.
Literal-key packages do not require Frontier configuration; a missing Frontier
root fails only a package that explicitly selects the Frontier binding source.

### Private copy-fields gesture

An installed internal literal-key Action may bind only Key_C to CTRL or
WIN_AS_CTRL with a Rule-owned anchored fieldPattern. This gesture has no
direct HTTP or generic clipboard-read adapter. It runs under the key lock,
rejects an active lease, pins foreground PID, checks cursor and released
buttons, and samples logical left Ctrl three times before pressing C.
Only private copy and Ctrl-click gestures use the Rule-specific
`WIN_AS_CTRL` selector. Direct modified clicks use literal physical keys.
All exits after modifier down attempt
release, including cancellation.

The system clipboard is shared. Callers must exclude concurrent writers.
One copy overwrites it. Never read a pre-existing value. Poll a changed
nonzero sequence up to 20 times, 15 ms apart. Pin the first fresh sequence.
Only an OpenClipboard failure with Win32 error 5 or 170 permits another
acquisition attempt within those same polls (five opens total). Recheck
foreground, input state and sequence before each attempt. Never send C again
or retry a read after acquisition. Report exhausted opens as errors with
the code and attempt count. Reject foreign owners,
changed sequences, invalid Unicode allocations and unexpected headers.
Ownerless copies are possible, so field matching limits disclosure but
cannot prove provenance against a concurrent matching writer. The default
projection returns 1–6 bounded single-line captures or NO_UPDATE. No gesture
returns the raw clipboard. Selected fields can appear in child events and
terminal results. Treat the local network and installed Rule as trusted.

An internal copy manifest can additionally declare both `linePattern` and
`sectionDelimiter`. These are static gesture properties. An input cannot
select a pattern or separator. After a fresh header ending at LF, normalize
CRLF and consume the rest of that same copy. A nonempty literal delimiter
of at most 32 bytes splits groups. Preserve empty groups and skip blank
layout lines. Every other line must match the complete anchored expression
with exactly one nonempty capture. Require at least one delimiter. The
limits are 16 groups, 48 lines total, 128 Unicode characters per field
and 4,096 bytes for the canonical projection. Reject any violation without
truncation or another copy. NO_UPDATE never carries fields or a digest.

For this opt-in form, FRESH includes `fields`, `sections` and `fingerprint`.
The fingerprint is lowercase SHA-256 of the UTF-8 header group followed by
all projected groups. Join fields within each group with NUL and groups
with LF. Neither separator is allowed inside a field. The digest detects
changes in projected content. It conveys no authority or object identity.
Signed-in acceptance with real foreground input is pending for this form.

## Direct keyboard operations

Every operation requires schema version 1 and a fresh exact foreground identity.
A legacy request without `operation` selects `press`, as shown below.

```json
{
  "schemaVersion": 1,
  "expectedForeground": {
    "processId": 1234,
    "executableName": "Game.exe",
    "executablePath": "C:\\Games\\Game.exe"
  },
  "key": "Key_Home",
  "holdMs": 180
}
```

Keep the common fields above and select one operation.

- `press` takes one `key` and `holdMs` from 1 to 1000.
- `chord` takes an ordered `keys` array of 2–8 distinct virtual keys and
  `holdMs` from 1 to 1000. For Win+D use `["Key_Win","Key_D"]`. The last
  key may intentionally switch foreground.
- `hold` takes 1–8 ordered `keys` and `holdMs` from 1 to 30000. The controller
  samples foreground every 25 ms and at expiry. A mismatch interrupts the hold.
  The invocation owns the keyboard until release. Stop it via its stop target.
- `text` takes only `text`, 1–256 Unicode scalar values excluding NUL.
  Each scalar is foreground-checked and sent as paired UTF-16 down/up events
  via `KEYEVENTF_UNICODE`. The receipt reports `characters` and
  `sendinput-unicode`. The direct journal omits both text and its digest.
  There is no clipboard access. A failure can leave a partial prefix in the
  target. Inspect the target before any retry. Raw-input apps may ignore text.

These three new operations reject an active Rule lease. Chords and holds
pre-map all keys, check foreground before each down, then release all accepted
downs in reverse order using the original mappings even on cancellation,
partial injection or foreground loss. Each key has its own backend and scan
evidence in `keys`. Duration begins after the final down. These are bounded
operations without cross-request key ownership. A process crash can prevent
cleanup. Do not use unrelated concurrent physical input during a gesture.

The host-owned Action `windows/direct-key-input` uses the existing durable
status, watch, stop and terminal events. Its receipt reports foreground and
operation-specific evidence. Verify the application effect separately.

For a Frontier press or lease start, the adapter reads `StartPreset.4.start`
and locates the unique `.binds` file whose XML `PresetName` matches. Both
files must be regular, non-symlink files of at most 1 MiB. Each resolution
uses one copy of the selected XML document for all controls and requires
a single supported Keyboard key per control. The controller rechecks the
keys and source evidence before injection. Lease release uses the keys
recorded at start, even if the preset has since changed or disappeared. A literal
binding performs no game-specific filesystem lookup. Both paths snapshot the
owning foreground process before resolution, revalidate the same PID/name/path
immediately before injection, and serialize all injected input.

For ordinary physical keys the driver converts the canonical Windows key to an extended scan code with
`MapVirtualKeyW(MAPVK_VK_TO_VSC_EX)`, sends separate key-down and key-up records,
and returns `backend`, `key`, `scanCode`, `extended`, and `holdMs` evidence. A
Frontier result additionally returns the preset, binding file, and logical
control provenance.

Missing or ambiguous preset files, no/ambiguous Keyboard binding, unsupported
key names, invalid hold duration, failed scan-code mapping, foreground drift,
partial `SendInput`, cancellation, and schema errors fail explicitly. The
Windows driver attempts key release after an accepted key-down even when the
hold is cancelled. A failed release is terminal `INPUT_RELEASE_FAILED`,
including during cancellation; it is not reported as a safe `CANCELLED`.
Direct foreground, conflict, and injection failures retain stable `INPUT_*`
codes in the durable terminal result. The runtime does not choose a substitute
preset, key, device, input
provider or window-message path. Pause explicitly uses `sendinput-vk-pause`
because its E1 sequence cannot be represented by the E0 extended flag.

Canonical keys currently include `Key_A` through `Key_Z`, `Key_0` through
`Key_9`, `Key_F1` through `Key_F24`, navigation keys, Space, Enter, Escape,
Tab, Backspace, Insert/Delete, and explicit left/right Shift, Control, and Alt.
`Key_Win` uses the extended right Windows key (`VK_RWIN`). Explicit
`Key_LeftWin` and `Key_RightWin` select the respective physical sides.
Private `WIN_AS_CTRL` gestures still own their logical modifier checks.
See the [full key list](../../.agents/skills/use-windows-pc/references/operations.md#keyboard-names)
for punctuation, locks, keypad, media and browser keys.
Frontier's `Key_LeftArrow`, `Key_UpArrow`, `Key_RightArrow`, and
`Key_DownArrow` names resolve to the same directional Windows virtual keys as
the canonical navigation names.

The HTTP Action surface currently shares the agent's unauthenticated network
trust boundary. This is an explicit deployment limitation, not an
authorization mechanism.

The persistent host is built and deployed only as a Windows GUI-subsystem
executable. The canonical build script verifies its PE header, while both the
full installer and transactional updater reject console-subsystem candidates
before stopping the running task. The console artifact has a separate
diagnostic-only filename.

## Shipped Actions

- `elite-dangerous/ui-control`: one higher-model-selected `UP`, `DOWN`, `LEFT`,
  `RIGHT`, `SELECT`, or `BACK`; it does not autonomously navigate a menu.
- `elite-dangerous/set-throttle`: exact logical 0% or 100% throttle commands
  using the player's active binding preset.
- `elite-dangerous/ship-attitude-control`: one pitch, yaw, or roll pulse using
  the player's active binding preset and an optional bounded hold override.
- `elite-dangerous/ship-attitude-hold`: one leased pitch, yaw, or roll key hold
  with explicit start, renewal, and release evidence.
- `cyberpunk-2077/pointer-click`: one foreground-validated left click at a
  caller-supplied centered 1920x1080 reference point.
- `cyberpunk-2077/click-current-pointer`: one foreground-validated 40 ms left
  click at the current primary-screen pointer position without moving it.

## Deferred

- multiple independent held-key leases;
- direct operator leases; lease ownership, renewal, expiry, restart recovery,
  and release are not approximated with repeated direct presses;
- authenticated remote Action invocation and a complete durable finite-action
  lifecycle journal.

## Rule pointer movement

A schema v2 pointer manifest can select `move-screen` for a single
button-free move in native primary-monitor pixels. The input schema
bounds x and y. The driver requires released buttons, revalidates foreground
and returns independent position and button evidence. The adapter checks
that the cursor reached the requested point with buttons up before returning
the requested and observed coordinates. No click or hold is implied.
A Rule pointer package may require `expectedProcessId` to bind an operation
to its preceding observation. The process must match the current foreground
and the owning executable. This value never selects a background process.

The Rule adapter sends one move. If the requested destination differs from
the start but the first native sample still shows exactly the starting
position with all three buttons up, the driver waits 20 ms and samples once
more under the same lock. It checks cancellation and foreground around the
wait and after sampling. The second sample must have a later timestamp and
show the exact target with all buttons up. No input is sent again. Drift,
button activity and sampling errors stop the operation without a wait.
Direct pointer requests, clicks, drag and wheel input retain their existing
sampling behavior.

On a position or button mismatch the error preserves the requested point,
preflight and observed coordinates, UTC sample times, final button bits and
the first observation if a second sample was taken. A later cleanup gesture
cannot replace these samples.

| Readback reason | Input error code |
| --- | --- |
| `missing` | `INPUT_POINTER_STATE_UNAVAILABLE` |
| `position` | `INPUT_POINTER_MOVED` |
| `buttons` or `position+buttons` | `INPUT_POINTER_BUSY` |

For an unhandled failure in a streaming Rule, the terminal event and
invocation record include `errorCode` and `errorStage` (`verifying-move-screen`).
The nested error text retains the sample details. If cancellation coincides
with a child failure in `action.call` or `action.try_call`, a failed input
release takes priority, even when joined after the readback error. Both
causes remain in the terminal failure. Ordinary cancellation keeps its
usual terminal state. Driver and foreground errors keep their original
cause and stage. Successful Rule outputs and the direct pointer API keep
their existing contracts.

### Internal wheel input at a native point

A schema v2 `scroll-screen` package requires internal exposure and exactly
four integers. A positive `expectedProcessId` pins the foreground Rule.
`x` and `y` select primary-screen pixels. Signed `notches` selects 1–12
vertical detents up (positive) or down (negative). The package can restrict
the gesture further. It cannot alter the public direct pointer API.

With the pointer and idle keyboard guards held, the driver moves once,
checks foreground, exact position, released buttons and modifiers before
one wheel input, then verifies the cursor and buttons. A failed check
stops the operation without repeating the wheel input. The result records
commanded notches and observed pointer coordinates. A Rule needs a separate
observation to prove the application scrolled. Post-input readback failures
use the same reasons as movement with stage `verifying-scroll-screen`.

### Internal Ctrl-click at the observed cursor

A schema v2 pointer manifest may select `ctrl-click-current` with internal
exposure only. Inputs are `expectedProcessId`, asserted native cursor `x`
and `y`, and an explicit `modifier` of `CTRL` or `WIN_AS_CTRL`. The latter
is for a physical left Windows key already mapped to left Ctrl. This operation
does not change system mappings, move the cursor, or expand direct input.

The controller holds the pointer lock and then the keyboard lock. It
rejects an active key lease and requires released controls and unchanged
foreground identity. The shared Ctrl guard samples logical left Ctrl three
times 12 ms apart. The driver checks the guard again just before left down.
A single 40 ms click is followed by modifier release and a released-state
check. Cancellation still attempts both required releases. Missing mapping,
changed cursor or foreground, and release errors are terminal. A successful
result reports the sampled position, button, backend, modifier and verified
control states. The owning Rule must independently observe the effect.

## Direct pointer and ephemeral composition

`POST /v1/pointer-inputs/invoke` accepts `schemaVersion: 1`, an exact
`expectedForeground` identity, and one of the following operations. All
coordinates are nonnegative integers in native primary-monitor pixels.

| `operation` | Additional request fields |
| --- | --- |
| `click`, `right-click` | `x`, `y`, `holdMs` (1–2000) |
| `modified-click` | `x`, `y`, `holdMs` (1–2000), one exact `chord` |
| `click-current-position` | `holdMs` (1–2000) |
| `state` | None |
| `move` | `x`, `y` |
| `drag` | `x`, `y`, destination `toX`, `toY` (may equal the start), `durationMs` (32–2000) |
| `scroll` | `x`, `y`, signed nonzero `notches` (−12 to 12, positive up) |

The driver rejects coordinates outside the current primary monitor. No
1920x1080 reference mapping is applied to direct input. All operations use the
same pointer controller and driver as Rule Actions. Pointer operations are
serialized so another invocation cannot move the pointer between a move and
its click. The controller checks exact foreground PID/name/path twice before
movement. After moving, coordinate clicks allow a cancellable 40 ms interval
for message-driven UI position and hover state to update, then revalidate the
foreground again immediately before button-down. The requested `holdMs` still
measures only the button hold. A failed post-move foreground check sends no
button-down and preserves its `INPUT_FOREGROUND_*` error. Current-position
clicks do not move or add this interval. Rule reference-coordinate clicks use
the same movement interval and post-move foreground check. No Rule, manifest,
or executable allowlist is required for direct input.

Native clicks and current-pointer sampling temporarily use per-monitor-v2 DPI
awareness on a pinned OS thread, then restore its previous context. Their
coordinates therefore use WGC's physical-pixel space even with display scaling.

`state`, `move`, `right-click`, `drag` and `scroll` sample the cursor on the
primary screen with `GetCursorPos` and physical left, right and middle button
high bits with `GetAsyncKeyState`. The terminal `observed` object includes
these readings and UTC `sampledAt`. Button readings are best effort because
Windows can also return zero for an inaccessible desktop. The sample can
differ from the commanded `screenX` and `screenY` (drag destination). For
read-only `state`, these fields mirror the sample. Foreground is checked
again after sampling.

The four new mutating operations reject an already pressed button. After
moving, right-click, drag and scroll wait 40 ms and verify the foreground,
cursor position and button state before injecting. Drag owns the entire left
button lifecycle. It revalidates foreground at each interpolated step along
the straight path, then waits 16 ms at the endpoint before releasing. The
requested duration covers movement only. Every successful down schedules
release even on cancellation, foreground loss or movement failure. No API
returns a caller-owned button hold. Scroll sends a single vertical wheel
event with `notches * 120` as the signed delta.

### Modified clicks

Send one `operation: "modified-click"` through the same direct pointer
endpoint. In addition to the normal native point, button hold and foreground,
specify e.g. `"chord":{"button":"LEFT","keys":["Key_LeftControl","Key_LeftShift"]}`.
The button is `LEFT` or `RIGHT`. Supply 1–8 distinct physical modifier keys
in press order, using the `Key_Left` or `Key_Right` variant of Control,
Shift, Alt or Win. The Harness resolves local bindings once when writing
the guide and its grants. The model and Windows use those exact key names.
There is no logical modifier field or translation step. No ordinary click
accepts a chord. A host without this operation rejects the request.

The pointer controller acquires the pointer lock, then the idle keyboard
guard. It rejects active key leases, pins every scan code and requires
released modifiers and buttons. After one move and the normal 40 ms settle,
the host checks the cursor, foreground and buttons before each down.
It presses the listed keys and clicks once. It releases the button first, then its
own keys in reverse order even on partial failure or cancellation. A
missing or failed release check is an input release failure. Completed
output adds ordered `modified.keys` scan-code
receipts and `modified.released=true` to the button and pointer readback.

**Threat model.** A modifier can turn an ordinary click into a destructive
shortcut. A held user key, an unexpected OS remap, cursor drift or focus
change can redirect the effect. This operation stays on the existing trusted
private input surface with its PID, path and executable checks. It grants no
background targeting, caller-owned down state, programmatic gesture sequence
or new listener. Modifier conflict and release checks cannot exclude
concurrent human input. Reserve the desktop for the operation. The caller
must authorize the combined effect, inspect fresh evidence and never
replay an uncertain submission. Release does not undo a click.

### Lifecycle and composition

The host-owned identity is `windows/direct-pointer-input` with the existing
`windows-pointer-action-v1` runtime and common status, watch, stop, replay, and
terminal events. Release failure takes precedence over cancellation and stays
`INPUT_RELEASE_FAILED`; cancellation never claims a failed release was safe.

Ephemeral `windows-starlark-action-v1` packages call those same controllers
through `windows.input.press`, `windows.input.chord`, `windows.input.hold`,
`windows.input.text`, `windows.pointer.click`, and
`windows.pointer.click_current`. `task.sleep(milliseconds=...)` is interruptible
and shares the package wall-time deadline. Each input validates its own exact
expected foreground, including after a wait. The script owns ordering and may
report durable activity, while injection receipts prove only input completion.

The threat boundary remains the existing trusted-network Agent listener and
installed interactive-user token. This change permits literal operator-chosen
input without Rule installation; it does not select a background process,
activate a window, elevate the caller, or provide an alternate input backend.

## Interactive acceptance

On 2026-12-31 a signed-in [isolated panel](../../cmd/realtime-action/testdata/keyboard/README.md)
observed Shift + left, Control + left and Control + Shift + right at both
mouse edges. A separate pre-install driver test cancelled a 1500 ms hold
after the button went down. The button and key were released in order,
with no completed result. All three combinations subsequently passed the
[installed adapter tests](../../cmd/realtime-action/README.md#modified-clicks).
The [keyboard tests](../../cmd/realtime-action/README.md#keyboard-and-mixed-input)
cover a chord, a timed hold, cancellation, text and a mixed editing task.

For additional keyboard cases use a controlled foreground test window with
independent key-down/up logging and a Unicode edit control. Capture its identity
before each case. Verify Ctrl+Shift+F8 down order and reverse release, keypad
Enter versus main Enter, and exact text including Chinese and a supplementary
character. Cancel a long hold and separately change foreground during a hold.
Confirm terminal state, observed key-up and no stuck modifiers in both cases.
Use fresh captures to check foreground-changing shortcuts. Keep test output
private. Historical acceptance below predates these cases.

On 2026-10-31 the installed Agent passed a controlled Session 1 acceptance with
an unmatched foreground executable at 2560x1440 and 175% display scaling.
Direct coordinate clicks, current-position clicks, and Home presses changed
the test window's independently recorded counters and visible labels. A
mismatched foreground PID failed with `INPUT_FOREGROUND_MISMATCH` and left
those counters unchanged.

A two-point ephemeral Starlark Action completed both clicks and replayed
exactly one terminal event. Cancelling another Action during `task.sleep`
produced one `action.cancelled`; the second-click counter remained unchanged
beyond the original wait. These cases validate literal input and workflow
cancellation, not a game objective or native release-failure injection.

On 2026-12-04 the installed Agent passed ReShade 6.8.0 acceptance in Forza
Horizon 6, with an unmatched foreground executable in Session 1 at 2560x1440,
175% scaling, and approximately 120 FPS. Six coordinate clicks through the
formal `windows-pointer-action-v1` API, each with a 40 ms button hold, changed
the requested tab on the first click, including the RenoDX add-on tab. Fresh
WGC captures independently confirmed each transition. The ReShade configuration
file remained byte-identical and the overlay was closed after acceptance.
This validates those observed UI transitions, not other frame rates or games.
