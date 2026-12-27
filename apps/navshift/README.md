# Navshift

A Windows x64 controller layer for desktop navigation and games.
Extract the complete portable archive and launch `Navshift/navshift.exe` as a
normal user. No service, administrator account or startup task is required.
The package includes the [繁體中文 guide](docs/QuickStart.txt) and
[Game macro reference](docs/GameMacros.md).
Navshift is maintained in [WindowsAgent](../../README.md) under `apps/navshift/`.
It has its own process, profiles and release archive. Avoid concurrent
controller mapping and automated mouse or keyboard operations on the same
desktop. There is no shared input lease between the two processes.

## Controls

Release the sticks and buttons once after launch, focus changes, reconnects or
mode changes. Press **View + Menu** together, then release both. Select a mode
with the D-pad and A. B cancels. The tray icon also switches modes and quits.
After opening Navshift’s tray menu, release the buttons and center the sticks.
Use D-pad up/down to highlight an item, A to confirm or B to cancel. In App
and Game you can also point with the left stick and confirm with A or RT.
Off keeps the mode chord active and emits no mouse or keyboard actions.
Launch with `--start-off` to start in the tray with mapping disabled or
`--start-game` to go straight to Game.
By default Navshift reads controllers non-exclusively. See below for Steam
coexistence on an 8BitDo Ultimate 2.

Tap View once in App or Game to show the controls for 3 seconds. Tap again
to restart the timer. A small APP or GAME badge stays in the bottom-left
corner after the 1.5-second status panel fades. Off shows a brief 0.8-second
confirmation and no badge. App shows the bottom guide for 2 seconds. Scan results display
for 1 second and errors for 3 seconds, including a 150 ms fade. The timers
leave menus, the keyboard, the pointer and navigation targets intact.

| Control | App | Game (default RTS profile) |
| --- | --- | --- |
| Left stick | Move pointer | Move pointer |
| LB | Hold 180 ms for 1/5 speed within a 1/3 width × 1/3 height box. Double tap within 300 ms to center | Same |
| A / RT | Left mouse, hold to drag | Select or drag a rectangle |
| B / LT | Right mouse | Context command |
| Right stick | Vertical scroll, horizontal arrow keys | Arrow keys, hold View for wheel zoom |
| D-pad | Jump the actual pointer between targets | Up/right/down/left = groups 1/2/3/4 |
| X | Show keyboard | Hold Ctrl to assign a group |
| Y | Scan or rescan | Keyboard A |
| RB | Browser back | Hold Shift |
| View + RB | Open the Windows task switcher | — |
| Menu alone | Open Start on release | — |
| LS / RS click | Left mouse / browser forward | Esc / Space |

In App, press Y on a browser page, jump with the D-pad, fine-tune with the
left stick and click. Press Y again after opening a context menu or changing
the page. Click release, scrolling, focus changes and switching modes clear
the targets. Typing requires a focused field. X opens the keyboard in App.
In either mode, use View + Menu → Keyboard. Choose with the D-pad and
press A. LB toggles case and symbols, X sends Backspace, Y sends Space,
LS sends Esc and RB sends Enter. Releasing LS or RB closes the keyboard.
B closes without sending a key. App uses Unicode for printable characters.

Game opens the keyboard on Esc. Hold A to hold the selected key. Game uses
scan codes with US key positions, including for letters and digits. Both
modes include F1–F12, arrows and editing keys. With the keyboard closed,
the default Game profile maps LS to Esc and RS to Space for skipping intros.

### App shortcuts

Hold View and tap RB to open the window picker. Use the left stick and A
to click a window. Tap Menu by itself for Start. View + Menu still opens
Navshift's mode selector in either press order. The two shortcuts are inactive
in Game, Off, the mode selector and the on-screen keyboard.

Edit [profiles/app.ini](profiles/app.ini) beside the installed executable.
Navshift reads it each time you use a shortcut. The defaults are
`TaskSwitcher=Ctrl+Alt+Tab` (the picker stays open after release) and
`StartMenu=Win`. Use `Alt+Tab` for an immediate switch or `Ctrl+Esc` for
another way to open Start. Enter the physical keys you would press **before**
keyboard remapping. For example, if Win sends Ctrl, Ctrl sends Alt and
Alt sends Win, set `TaskSwitcher=Win+Ctrl+Tab` and `StartMenu=Alt`.

Use one key or join distinct modifiers (Ctrl, Alt, Shift, Win) and a final
key with `+`. Keys include A–Z, 0–9, F1–F12, Esc, Space, Tab, Enter and
Left, Right, Up, Down. Names are case-sensitive. Set either entry to `None`
to disable it. Missing entries use the defaults. A malformed file blocks both
shortcuts and shows the line number on the HUD. Release any keyboard modifiers
before using a shortcut.

### Game profiles

Game reads [profiles/default.ini](profiles/default.ini), then an optional
`profiles/<foreground executable>.ini` (e.g. `strategy.exe.ini`). Copy only the
keys to change, see [the WASD example](profiles/wasd.example.ini). Enter Game
again to reload. The flat defaults take A–Z, 0–9, F1–F12, LeftMouse, RightMouse, Shift,
Ctrl, Esc, Space, Tab, Enter, Left, Right, Up, Down or None. Speed is 10–400
percent. Duplicate keys, unknown names and invalid values reject the profile
with a HUD error. Use exact case and one key=value per line.

#### Controller macros

Only the controller triggers bindings. Game can output keyboard, mouse and
optional virtual Xbox actions within a single sequence. App stays independent.
Copy [macros.example.ini](profiles/macros.example.ini) to
`profiles/strategy.exe.ini` for a game whose foreground process is
`strategy.exe`. Check it with `navshift.exe --check-profile strategy.exe.ini`
and preview with `navshift.exe --observe --start-game`.

```ini
[Gamepad]
Y.Tap=A
Y.Long=Macro.AttackMove
RB+A=Shift+Mouse.Left
X=Turbo(Q,48,102)

[Macro.AttackMove]
Steps=Key(A), Wait(80), Click(Left)
```

The [macro guide](docs/GameMacros.md) covers double presses, layers, cycles,
timing, stick routes, cancellation and validation. View stops active macros.
The engine also clears held outputs and pending actions on focus, device,
menu or mode changes. A bad profile switches mapping Off. The optional
[Xbox example](profiles/xbox.example.ini) requires an installed ViGEmBus,
a trusted x64 ViGEmClient.dll next to the EXE and its SHA-256 supplied by
`--vigem-sha256`. Neither dependency ships with Navshift. Shared input can
leave both physical and virtual devices visible to a game.

Game suppresses keyboard output while Windows reports either Win key down.
Release Win (or its remapped equivalent) and the affected controls, then
retry. Mouse movement and dragging still work. Navshift never releases a
Win key owned by another input source.

## Company of Heroes 3

Game loads [the CoH3 profile](profiles/RelicCoH3.exe.ini) when `RelicCoH3.exe`
has focus. Tap View for the guide. In a battle, use the following controls.

| Control | Effect |
| --- | --- |
| Y | Jump to Q in the lower-right command grid |
| D-pad in the grid | Move through the 4 × 3 grid. Left from Q reaches T |
| View + Left | Jump to the minimap |
| Left stick in either area | Fine-tune the pointer |
| A or RT | Left-click and return to the previous battlefield position |
| LT on the minimap | Right-click and return |
| B, Y or LS in either area | Return without clicking |
| View + Up / Down | Next idle infantry / vehicle (comma / period) |
| View + Right | Tactical map (M) |

Press View first for shortcuts. The regular D-pad still recalls groups on
the battlefield. Hold X before pressing a direction to assign a group.
The adapter tags both edges of Ctrl so PowerToys Keyboard Manager can
leave that generated modifier intact. Physical keyboard mappings are unchanged.
RS sends Space for tactical pause in supported modes.
Keep the game on the primary display. Targets scale from a 2560 × 1440
default battle HUD using the client height and lower corners. Custom HUD
layouts can shift them. The adapter does not detect menus, empty cells or
cooldowns. Check the highlighted position before confirming. App mode still
uses ScreenParser. Remove the game profile and re-enter Game to revert.

For bounded acceptance runs, use `--start-game --controller xbox --player N`
with the one-based XInput slot, `--duration-ms` and an absolute `--log-file`.
During a timed run, the CoH3 battle controls log controller mask changes,
mapped outputs and pointer jumps. Check for `game_shortcut_blocked` and
foreground profile changes alongside actual game feedback.

If Steam Input also translates the virtual Xbox controller, use the
[WindowsAgent private gamepad](../../tools/gamepad/README.md)
for an isolated run. Start `windows-gamepad.exe serve --private --ttl 10m`
in the same Windows login. With the live Navshift instance closed, run
`navshift.exe --test-gamepad PAD_PID GAME_PID --duration-ms 600000 --log-file ABSOLUTE_PATH`.
Supply the server PID first, then the foreground game's PID. No physical
controller or system XInput slot is used in this mode. Check that
`windows-gamepad.exe status --private` reports a connected reader and a
neutral pad before sending any input. For example, with CoH3 in focus,
`windows-gamepad.exe press --private --pid GAME_PID --buttons DPAD_RIGHT --ms 150`
should recall group 2. A lost foreground, disconnected pipe or 150 ms
without a complete report releases held input. Finish with
`windows-gamepad.exe stop --private`, close the test HUD and restart the
normal tray instance. This path tests mappings separately from device routing.

## Handing an 8BitDo Ultimate 2 back to Steam

`navshift.exe --start-off --exclusive-8bitdo` opts into device routing for one
2dc8:6012 DirectInput gamepad. This option needs the installed HidHide driver
and CLI, and an elevated Windows session for the targeted device restart.
The default shared mode has no such requirement. Do not combine this option
with an XInput player slot or a Sony controller.

- Off listens for View + Menu. Steam can see that initial chord. To avoid
  sending the chord, select App or Game from the tray.
- Opening the controller menu, App and Game claim the pad. Wait for the
  connection message to disappear, then release the controls before using
  them. Switching App ↔ Game keeps ownership. Selecting Off or dismissing
  the menu back to Off returns the pad. A failed acquisition disables mapping.
- While routed, Navshift requests exclusive DirectInput access. Its separate
  helper verifies that it can open the target HID before routing, receives
  access denied after the restart, and remains denied during use. Losing
  isolation returns Navshift to Off. Windows still manages the physical device.
  Steam can respond to Navshift's mapped mouse and keyboard input just like any
  other foreground app. Only Game profiles explicitly using Xbox output
  request a virtual gamepad.
- The helper temporarily registers Navshift and hides the single gamepad
  from applications outside the HidHide allowlist, including Steam. Existing
  allowed applications retain access. The helper refuses inverse lists,
  existing exceptions for Steam, pre-hidden target devices and enabling a
  disabled set of unrelated device rules. Close the HidHide configuration
  utility during switches. Avoid concurrent edits to its lists.
- The helper refreshes only the gamepad HID node to release existing handles.
  It restores the changed rules when the HUD closes or unexpectedly exits.
  If both processes are killed together or power is lost, persistent rules
  may remain. In HidHide Configuration Client uncheck only the affected
  8BitDo gamepad, remove the Navshift exception if newly added, restore the
  prior hiding switch and reconnect the device. See the [HidHide CLI guide](https://docs.nefarius.at/projects/HidHide/CLI-Usage/).

`--check --exclusive-8bitdo` exercises Off → App → Game → Off with injection
disabled and two scans. This briefly disconnects the device from Steam. It
logs a four-second sampling window for each active mode (`route_check` with
`mode` set to `app` or `game`) when a log file is supplied.

With only this pad connected, run the Windows test binary `route_probe.exe`
outside the allowlist. Use `visible` in Off, `hidden` in both App and Game,
then `visible` again in Off. Each run samples joystick/gamepad Raw Input for
1.6 seconds, checks HID access on enumerated devices, polls DirectInput and
counts XInput slots. A mismatch returns exit code 7. Do not infer universal
Raw Input isolation from the driver setting alone. See the
[HidHide FAQ](https://docs.nefarius.at/projects/HidHide/FAQ/).

## Input and display

Automatic selection prefers the first connected XInput slot, then the
8BitDo Ultimate 2 DirectInput layout (2dc8:6012, mapping reference in
[SDL GameControllerDB](https://github.com/mdqinc/SDL_GameControllerDB/blob/master/gamecontrollerdb.txt)).
Use `--controller xbox --player 1` through `4` to pin an XInput player,
`--controller 8bitdo` to pin that HID layout or `--controller sony` for the
original DirectInput layout. A DirectInput selection requires one matching pad.

The HUD and pointer are designed for the primary display in windowed or
borderless mode. Exclusive fullscreen, protected surfaces, elevated targets
and games that ignore standard Windows input are outside verified support.
After focus loss or disconnect the app releases its held inputs and waits for
neutral. Only one live mapping instance can run per session.

## ScreenParser

Y sends one numbered request to a local child process. It captures the primary
screen via GDI, constructs an RGB frame in memory, and reuses a DirectML
session on adapter 0. No screenshot, OCR or detected text is written to disk.
The worker references the shared [DirectML detector project](../../runtimes/screenparser-directml/ScreenParser.DirectML/ScreenParser.DirectML.csproj).
The portable app needs no WindowsAgent HTTP server. It loads the pinned ONNX
file beside Navshift.Parser.exe, or the same SHA-256 from the WindowsAgent
model directory under LocalAppData if the bundled file is absent. A present
file with an incorrect digest fails validation. The packager takes the
[shared profile](../../internal/screenparser/profile.json) and sets
`targetExecutable` to `navshift.exe`. Inference requires DirectML adapter 0
with CPU execution provider fallback disabled.
The [older OmniParser experiment](docs/omniparser-v2-validation.md) is separate.

The HWND timer drains complete replies without blocking on inference. The
adapter validates sequence, dimensions and boxes, discards containers and
prefers controls over overlapping images and text. A failed scan clears
targets and displays an error. Manual pointer control remains available.
ScreenParser is a coarse locator and can miss controls or include decoration.

## Build and package

Run from the WindowsAgent repository root. Use Visual Studio 2022 x64
Developer PowerShell, CMake 3.24+, a .NET SDK supporting net8.0-windows
and Python 3.10+. Supply the reviewed [FP16 ONNX artifact](../../tools/screenparser-model/artifacts/screenparser-v2-f029e565-onnx-fp16-opset20-1280.json).
The example locates it in an existing WindowsAgent installation. You can
also set `$onnx` to your own copy of the same file.

```powershell
cmake -S apps/navshift -B .build/navshift -A x64
cmake --build .build/navshift --config Release
ctest --test-dir .build/navshift -C Release --output-on-failure
$model = (Get-Content internal/screenparser/profile.json -Raw | ConvertFrom-Json).model
$root = Join-Path $env:LOCALAPPDATA 'gameGuide\windows-capture-agent\screenparser\models'
$onnx = Join-Path (Join-Path $root $model.artifactId) $model.filename
python apps/navshift/tools/package_windows.py .build/navshift $onnx
Expand-Archive apps/navshift/.build/Navshift-win-x64.zip .build/verified
& ./.build/verified/Navshift/parser/Navshift.Parser.exe --verify-package
```

The output directory defaults to `apps/navshift/.build/` and contains
`Navshift-win-x64.zip` and its single-entry `SHA256SUMS`. Use a dedicated
`--output` directory to keep this checksum separate from other products.
Cross-builds can pass `--strip x86_64-w64-mingw32-strip`. The package check
requires the bundled model and verifies its SHA-256 without running inference.
Windows input tests record events in memory. The virtual pad tests use a
test-only DLL with a simulated XInput reader. It is excluded from the install.

Run the portable checks on macOS or Linux without a controller or model.

```sh
cmake -S apps/navshift -B .build/navshift-native -DCMAKE_BUILD_TYPE=Release
cmake --build .build/navshift-native --parallel
ctest --test-dir .build/navshift-native --output-on-failure
dotnet publish apps/navshift/worker -c Release -r win-x64 --self-contained true -o .build/navshift-worker
NAVSHIFT_TEST_PUBLISH=.build/navshift-worker python3 -m unittest discover -s apps/navshift/tests -p 'test_*.py'
```

## Release

The [Navshift workflow](../../.github/workflows/navshift.yml) builds and tests
the C++ app and .NET worker on Windows. Only `navshift-vMAJOR.MINOR.PATCH`
tags publish the ZIP and checksum. Before a release, set the repository
variable `NAVSHIFT_MODEL_URL` to a public HTTPS URL serving the exact ONNX
file. The workflow fails on a missing URL or mismatched digest. Do not put
credentials in this variable. Navshift releases leave GitHub's latest
release link available for AssistGUI.

## Diagnostics

- `navshift.exe --check --log-file C:\Temp\navshift.jsonl` runs two live
  scans with a hidden HUD and no injected input. Use an existing log directory.
  Exit 0 requires a connected controller and a nonempty final target set.
- `--check-profile FILE` reads a Game file in the adjacent profiles folder
  without polling a controller or loading an output driver. It exits 0 on
  success and 2 on error. Redirect stdout for a UTF-8 result.
- `--observe` previews controls without moving the system cursor or injecting
  events. If a log is requested it includes button masks. Use `--duration-ms N`
  for a bounded run. Normal operation needs no log.
- `--demo --observe --allow-capture` previews six synthetic targets with a
  capture-visible HUD. Live scanning requires capture exclusion.
- The separate `pad_check.exe` test reads the connected device for up to two
  minutes without input injection. Exercise both sticks, D-pad, face buttons
  and a shoulder or trigger. Exit 3 means some categories were not observed.
