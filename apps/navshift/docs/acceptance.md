# Windows acceptance

## Game controller macros, 2026-12-27

The local 0.3.0 Windows x64 archive was reproduced byte for byte in a
separate Release build with test targets disabled. Its SHA-256 was
`dc1d5452a8977654b33c43487d4162ceb4973b7b2c8452a518c0c78e38e181aa`.
The portable package contains the Game guide and both example configurations.
It excludes the test DLL, private profiles, ViGEm client and drivers.

- The four portable tests passed on macOS, both normally and with AddressSanitizer
  and UndefinedBehaviorSanitizer. The macro test compiles the INI examples in
  the guide. The seven packaging tests used a real win-x64 worker publish, and
  all 15 ScreenParser DirectML contract tests passed.
- In a signed-in Windows session, all six native tests passed. The input test
  records translated Windows keyboard, mouse and wheel events in memory and
  checks release after an interrupted sequence. The virtual controller test
  uses a test-only DLL and XInput reader for initialization, wrong-slot
  rejection, button and axis reports, update failure and neutralization.
- The extracted worker verified the packaged FP16 model and DirectML device
  configuration. The GUI's redirected `--check-profile` returned 0 for all
  five shipped Game files and 2 for a missing file, unbalanced hold, recursive
  macro and path outside the profiles directory.
- The packaged GUI ran with `--observe --allow-capture --test-gamepad` in a
  temporary folder. A private, process-bound report source exercised the
  actual foreground EXE lookup, timed A → wait → left click, Shift + left click,
  virtual A → B, D-pad tap, layer output, View guide and half-pressure trigger.
  The on-screen guide and recent output history were inspected. Disconnecting
  during a wait cleared the active macro without producing its pending key.
  The test HUD exited with code 0. The temporary Windows files were removed.

This run used simulated source reports and recorded or previewed outputs.
Physical controller feel, real ViGEmBus attachment, exclusive device routing
and in-game reception still require a dedicated hardware session.

## WindowsAgent integration, 2026-12-26

Two local MinGW x64 builds from separate source directories produced the
same ZIP. The extracted Windows copy was tested in a signed-in session
after verifying the transferred archive against SHA-256
`3be076271c7dba78aaa8092605edb369da28ec4dfb6e8eaae59ae6b47ab7c030`.

- All four native tests passed, including named-pipe handling and recorded
  key and pointer events. The worker's `--verify-package` check validated
  the bundled FP16 model and DirectML adapter 0 configuration.
- With Steam in the foreground at 2560 × 1440 and 168 DPI, the hidden HUD
  completed two live GDI scans through ScreenParser. Both retained 30 targets.
  The overall `--check` exited 4 because no controller was connected to the
  test process. Physical controller input and exclusive routing remain unverified
  for this archive.
- A separate `windows-gamepad-v1` private session started neutral. In
  `--observe` mode Navshift received View down and up, recorded the guide
  request and displayed the Game guide with left-stick pointer movement and
  View + right-stick zoom. A capture-visible preview confirmed the guide
  while Steam retained focus. The server detached neutral and the preview
  exited normally. No system gamepad was created or keyboard or mouse events
  injected by the test.

## Original standalone builds, 2026-12-13

These results cover the original standalone builds. The [current controls](../README.md#controls)
use the left stick for pointer movement. Repeat the Windows checks on the
specific archive being released.

The tested x64 archive has SHA-256
`f7ee3d44ebf007d93ad4faed244c0ae3a0063d60e6305c013439d9d2af5474f5`.
The copy transferred to the Windows PC matched byte for byte. The extracted
app ran with `--check` in the interactive session and exited 0. The check
exercised device access, Direct2D creation, two GDI captures, the child
process, DirectML inference, snapshot replacement and hidden HUD drawing.

| Observation | Result |
| --- | --- |
| Primary display | 2560 × 1440, 168 DPI |
| Device | 8BitDo Ultimate 2, 2dc8:6012, DirectInput Xbox layout |
| First request through validated reply | 2,265 ms, 25 targets |
| Second request through validated reply | 203 ms, 24 targets |
| Portable tests on macOS | hud_scene_tests and control_tests passed |
| Windows tests | hud_scene_tests, control_tests and windows_input_tests passed |

Times are individual samples and exclude drawing. The Windows input test
records the events before dispatch. It caught missing extended arrow-key
flags on this keyboard layout. The corrected test observed Up scan 72 and
flags 9 (scan code and extended key).

Passive device checks observed both sticks, D-pad, face and shoulder/trigger
activity across runs. Each individual run exited 3 because at least one
category was idle during its observation window. These checks do not confirm
the identity of every physical button or verify a separate XInput device.

An offline traversal using the archived September detections and the current
adapter reached 54 of 54 retained MSN targets (61 detections), and 168 of 168
Steam targets (200 detections), starting at the first retained target. This
checks reachability, not detector accuracy or live browser interaction.

## Remaining interactive acceptance

The PC was in active gameplay. No mapping was left running. The following
checks need a foreground app where it is appropriate to send mouse and
keyboard input.

1. On a browser page, press Y, navigate with the D-pad, adjust with the right
   stick, open a context menu with B and scan the menu again. Confirm A
   activates the centered item. Test scrolling, back/forward and keyboard entry.
2. Check the LB hold boundary near an edge and double-tap recentering.
   Confirm the overlay stays legible and the foreground keeps focus.
3. Enter Game with View + Menu in a borderless RTS. Test rectangle selection,
   contextual orders, camera pan, zoom and control groups. Verify the
   executable-specific profile and check for native gamepad conflicts.
4. Switch to Off, disconnect while dragging, and change focus with a held
   modifier. Check for stuck inputs and confirm reconnect requires neutral.

## Follow-up on Steam coexistence

The exclusive routing update was tested separately from the archive above.
Steam had the Bluetooth 2dc8:6012 gamepad open through HIDAPI. Hiding it
alone prevented new access but left Steam's existing handle active. Refreshing
the specific HID gamepad node made Steam log a device close and stop polling.

The updated hidden check went from shared to owned in 349 ms, performed
two real scans, then released to shared in 149 ms. Both scans retained 39
targets. The DirectInput device reopened in the same process after both
transitions. These are individual measurements, without physical button
interaction. An independent DirectInput probe could not enumerate the pad
while held. After terminating just the test HUD, the helper restored the
original HidHide settings, the probe enumerated the pad, and Steam reopened
it. This covered a HUD crash with the helper still running, not a system crash.

## Company of Heroes 3 follow-up, 2026-12-13

The CoH3 package has SHA-256
`1e2d0a942247d9f8a4bc3b6fd680998dcf5e593a128d401269f33e6437183860`.
All three portable tests and all four Windows tests passed. The Windows
tests include a real named pipe, a mismatched server PID, fragmented frames,
timeout with a partial frame, reconnect and disconnect. The recorded input
test checks that a held Win key suppresses groups 2 and 3, that a suppressed
command is never replayed and that a mouse release precedes the return warp.

A read-only sample during the focus problem showed left Win down across
multiple foreground changes. The PC has Alt remapped to Win. Pressing and
releasing the remapped Alt cleared that state. The original cause of the
held key was not captured. The PC's Steam layout also maps D-pad Right and
Down to 2 and 3. With the system-wide virtual Xbox attached, Windows received
both digits and mouse motion even when Navshift was closed. With Navshift
open and Win held, a suppressed Right press still switched to the second
taskbar application. A successful XInput report alone cannot attribute these
events to Navshift. Use the private test source for in-game acceptance.

The first private server disconnected during HUD repaints. The WindowsAgent
build with a 96-byte buffer completed both live sessions. In the first, X
produced Alt under the PC's Ctrl-to-Alt mapping. The final build tags the
CoH3 Ctrl press and release using the low bit recognized by PowerToys
Keyboard Manager. This depends on its implementation. Repeat the modifier
check after upgrading PowerToys.

With RelicCoH3.exe in the foreground at 2560 × 1440, an independent Windows
observer and the timed Navshift trace agreed on the final run.

- X and RB separately held Ctrl and Shift. Both released cleanly. Neither
  Alt nor Win was observed. Right, Down, Right, Down produced one press and
  release each of 2, 3, 2, 3. The game retained focus.
- Y, Right, Down visited (2244,1215), (2333,1215), (2333,1302) without
  emitting digits. B returned to (624,890). View + Left reached (264,1114),
  the right stick moved within the minimap and B restored the same origin.
  View displayed the CoH3 guide.
- The private server stopped neutral. The test HUD exited cleanly. The
  normal Game instance loaded RelicCoH3.exe and acquired the 8BitDo Ultimate 2
  exclusively. An independent device probe could no longer see the pad.

This run verified the inputs and cursor path. Actual group assignment and
issuing orders were excluded to preserve the current game. Physical button
presses and play through the mission remain unverified.
