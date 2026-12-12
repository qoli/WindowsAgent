# Windows acceptance, 2026-12-13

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
