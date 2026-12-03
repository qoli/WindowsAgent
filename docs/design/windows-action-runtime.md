# Windows Action Runtime

## Status

**Partially landed.** The game-neutral `windows-key-action-v1` runtime
implements serialized, foreground-bound keyboard presses and one non-blocking
held-key lease through Windows scan-code `SendInput`. A host-owned direct press
surface is implemented for callers that already hold a fresh exact foreground
identity. Direct pointer clicks and ephemeral Starlark composition are
implemented and passed the signed-in Windows acceptance below. Direct leases
and chords remain deferred.

## Boundary

The keyboard runtime has two adapters over one controller, lock, foreground validator,
lease-conflict table, scan-code driver, and release behavior:

- a Rule-owned package maps a schema-valid selection to one
  manifest-declared binding; the caller cannot provide an undeclared physical
  key;
- `POST /v1/key-inputs/invoke` accepts one literal canonical key and bounded
  hold from an operator that supplies the exact process ID, executable name,
  and absolute executable path from a fresh foreground observation.

A Rule package selects one of two binding sources:

- `literal-key-v1` declares a canonical key directly in each binding;
- `frontier-active-preset-v1` declares an Elite logical control such as
  `SetSpeed100` or `UI_Select` and resolves its physical key from the active
  Frontier preset.

Both adapters use the same `windowsinput` driver. The manifest declares either
a `press` gesture or a `lease` gesture. A press has a default hold time from 1
to 1000 milliseconds. A
package may expose one schema-validated integer input as an explicit hold-time
override within manifest-declared minimum and maximum bounds; physical keys
remain non-callable input. Lease packages expose explicit `START`, `RENEW`, and
`STOP`. Only one lease is active in the controller at once. A lease normally
owns one resolved key; a compound Frontier binding may own exactly two
distinct controls for overlapping diagonal input under the same lease ID. A
package-declared one through ten second duration bounds each renewal; the
shipped Elite attitude hold uses 2500 ms. A press Action may run while a lease
remains active only when its resolved physical key differs from every held key;
an exact key conflict fails before injection. Explicit stop, expiry, streaming failure compensation,
and Agent shutdown release the same resolved key or key pair.
Literal-key packages do not require Frontier configuration; a missing Frontier
root fails only a package that explicitly selects the Frontier binding source.

The direct request schema is deliberately narrow and all fields are required:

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

It creates the host-owned Action identity `windows/direct-key-input` using the
existing durable status, watch, stop, and terminal event contract. A successful
result reports the second foreground snapshot actually used for injection plus
the scan-code evidence. It proves only that the input runtime completed, not
that the application accepted the key or that a visual goal was reached.

For a Frontier binding, every invocation reads `StartPreset.4.start`, locates
the unique regular `.binds` file whose XML `PresetName` matches, and requires
one supported Keyboard binding for the declared logical control. A literal
binding performs no game-specific filesystem lookup. Both paths snapshot the
owning foreground process before resolution, revalidate the same PID/name/path
immediately before injection, and serialize all injected input.

The driver converts the canonical Windows key to an extended scan code with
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
provider, virtual-key injection path, or window-message path.

Canonical keys currently include `Key_A` through `Key_Z`, `Key_0` through
`Key_9`, `Key_F1` through `Key_F24`, navigation keys, Space, Enter, Escape,
Tab, Backspace, Insert/Delete, and explicit left/right Shift, Control, and Alt.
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

- chords and multiple independent held-key leases;
- direct operator leases; lease ownership, renewal, expiry, restart recovery,
  and release are not approximated with repeated direct presses;
- authenticated remote Action invocation and a complete durable finite-action
  lifecycle journal.

## Direct pointer and ephemeral composition

`POST /v1/pointer-inputs/invoke` accepts `schemaVersion: 1`, an exact
`expectedForeground` identity, `holdMs` from 1 through 2000, and either:

- `operation: "click"` with nonnegative integer `x` and `y` in native
  primary-monitor pixels; or
- `operation: "click-current-position"` without coordinates.

The driver rejects coordinates outside the current primary monitor. No
1920x1080 reference mapping is applied to direct clicks. Both adapters use the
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

The host-owned identity is `windows/direct-pointer-input` with the existing
`windows-pointer-action-v1` runtime and common status, watch, stop, replay, and
terminal events. Release failure takes precedence over cancellation and stays
`INPUT_RELEASE_FAILED`; cancellation never claims a failed release was safe.

Ephemeral `windows-starlark-action-v1` packages call those same controllers
through `windows.input.press`, `windows.pointer.click`, and
`windows.pointer.click_current`. `task.sleep(milliseconds=...)` is interruptible
and shares the package wall-time deadline. Each input validates its own exact
expected foreground, including after a wait. The script owns ordering and may
report durable activity, while injection receipts prove only input completion.

The threat boundary remains the existing trusted-network Agent listener and
installed interactive-user token. This change permits literal operator-chosen
input without Rule installation; it does not select a background process,
activate a window, elevate the caller, or provide an alternate input backend.

## Interactive acceptance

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
