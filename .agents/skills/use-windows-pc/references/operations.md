# Windows PC operation forms

Resolve the one configured PC before using these forms:

```bash
skill_root="$HOME/.agents/skills/use-windows-pc"
source "$skill_root/scripts/resolve-pc.sh"
```

Before contacting the PC, complete the
[PC-specific reading step](../SKILL.md#read-pc-specific-knowledge).
The resolver requires only `WINDOWS_AGENT_HOST` from PC identity. It derives
the normal HTTP origin, SFTP host/port/fixed user, and local known-hosts state.

## Health and fresh desktop capture

```bash
curl --fail --silent --show-error \
  "$WINDOWS_AGENT_HTTP_ORIGIN/healthz"

"$skill_root/scripts/capture.sh"
```

The maintained capture helper checks health, creates a current capture,
downloads it through the stable API, and emits the capture metadata plus local
`image_path`. Preserve its capture ID, timestamp, foreground executable, Rule
status, and artifact metadata in acceptance evidence. If it fails, report its
exact error; do not replace it with direct HTTP calls or an older image.

## SFTP filesystem operations

Use the bundled wrapper:

```bash
"$skill_root/scripts/sftp.sh"
```

The wrapper derives the host, port `2022`, and fixed protocol user
`windowsagent`. It uses SSH `none` authentication, automatically records the
first observed server key in Harness-local known-hosts state, and rejects a
later key change. No fingerprint or known-hosts path is provisioned in
`pc.env`.

Virtual `/` contains Windows drive roots. Verify important transfers with a
digest on both sides or by downloading and comparing the exact bytes. Clean up
only files created for the authorized task.

## Direct process execution

Use the bundled portable client:

```bash
python3 "$skill_root/scripts/windowsagent_client.py" \
  --url "$WINDOWS_AGENT_HTTP_ORIGIN" \
  exec run \
  --executable 'C:\Windows\System32\whoami.exe'
```

Keep every process argument distinct:

```bash
python3 "$skill_root/scripts/windowsagent_client.py" \
  --url "$WINDOWS_AGENT_HTTP_ORIGIN" \
  exec run \
  --executable 'C:\Path\tool.exe' \
  --arg first \
  --arg 'value with spaces' \
  --env MODE=inspect \
  --cwd 'C:\WorkingDirectory' \
  --execution-timeout 30
```

Use `--stdin-file` for exact stdin bytes. Use `--max-output-bytes` only when
the task has a real output bound. A nonzero child exit code is result data; a
typed `EXEC_*` error is a runtime failure.

For creation-only work:

```bash
python3 "$skill_root/scripts/windowsagent_client.py" \
  --url "$WINDOWS_AGENT_HTTP_ORIGIN" \
  exec start \
  --executable 'C:\Path\Application.exe' \
  --window normal
```

`start` returns after process creation and has no stop target. If the requested
outcome is visible or application-specific, obtain fresh independent evidence
afterward.

## Uploaded PowerShell file

Use the bundled staging adapter with one local script path:

```bash
"$skill_root/scripts/ps1.sh" /absolute/local/task.ps1 \
  --arg -Mode \
  --arg Inspect
```

The adapter queries the execution user's TEMP directory through a fixed
read-only process invocation, owns its SFTP and native-Windows path mapping,
uploads the script, invokes `windows-exec ps1`, and removes the staged copy. It
does not assume that a file uploaded into the system temporary directory is
readable by the interactive user. Neither
spelling of the staging directory is part of PC configuration or an operator
input.

The runtime uses built-in Windows PowerShell 5.1 with `-File`. Do not silently
select `pwsh`, inline the file with `-Command`, or fall back to SSH execution.
Do not upload a PowerShell P/Invoke or `SendInput` script to approximate a key
Action.

## Direct foreground-pinned keyboard input

Obtain a fresh capture immediately before input, then pass its exact
foreground identity without deriving it from a title or process inventory:

```bash
python3 "$skill_root/scripts/windowsagent_client.py" \
  --url "$WINDOWS_AGENT_HTTP_ORIGIN" \
  key press \
  --key Key_Home \
  --hold-ms 180 \
  --expected-process-id 1234 \
  --expected-executable-name Example.exe \
  --expected-executable-path 'C:\Apps\Example.exe'
```

Keep the URL and all three foreground flags. Replace the subcommand and its
operation arguments with one of the following.

| Arguments | Meaning |
| --- | --- |
| `key press --key Key_Home --hold-ms 180` | Single key, 1–1000 ms |
| `key chord --keys Key_Win,Key_D --hold-ms 40` | Shortcut, 2–8 ordered keys, 1–1000 ms |
| `key hold --keys Key_LeftShift,Key_W --hold-ms 3000` | Hold 1–8 keys together for 1–30000 ms |
| `key text --text '中文 😀'` | 1–256 Unicode code points excluding NUL |

Use comma-separated names without spaces. Press modifiers first. For example,
Ctrl+Shift+Esc uses `Key_LeftControl,Key_LeftShift,Key_Escape`.
Each chord or hold releases keys in reverse order. A hold also checks foreground
during the wait. Ctrl+C in the client requests cancellation. Check terminal
status for release failures. After a foreground-changing shortcut, capture
again before further input. Text requires a focused control accepting Unicode.
It can partially succeed. Never blindly replay it or use it for secrets.

### Keyboard names

Use the `Key_` prefix with each name below. Punctuation follows the keyboard
layout. Num Lock affects keypad behavior. `Win` aliases `RightWin`. Check
the PC spec for remapping. Do not send two aliases of one virtual key together.

- A–Z, 0–9, F1–F24
- Backspace, Tab, Enter, Escape, Space, Insert, Delete, Home, End, PageUp,
  PageDown, Left, Up, Right, Down (directions also accept the Arrow suffix)
- LeftShift, RightShift, LeftControl, RightControl, LeftAlt, RightAlt,
  LeftWin, RightWin, Win, Menu, CapsLock, NumLock, ScrollLock, PrintScreen, Pause
- Minus, Equals, LeftBracket, RightBracket, Backslash, Semicolon, Quote,
  Backquote, Comma, Period, Slash, OEM102
- Numpad0–Numpad9, NumpadDecimal, NumpadEnter, NumpadDivide, NumpadMultiply,
  NumpadSubtract, NumpadAdd
- VolumeMute, VolumeDown, VolumeUp, MediaNext, MediaPrevious, MediaStop,
  MediaPlayPause, BrowserBack, BrowserForward, BrowserRefresh, BrowserStop,
  BrowserSearch, BrowserFavorites, BrowserHome

Use only canonical `Key_*` names accepted by the runtime. The client follows
the durable Action invocation to a terminal state. `COMPLETED` proves the
bounded input operation only. Capture again when visible or domain
acceptance matters. Foreground drift, an active lease conflict, injection
failure, and release failure are terminal. Do not switch to a PowerShell,
SSH, virtual-key, or window-message input path.

## Direct foreground-pinned pointer input

Use a fresh native-density capture and its exact foreground identity:

```bash
python3 "$skill_root/scripts/windowsagent_client.py" \
  --url "$WINDOWS_AGENT_HTTP_ORIGIN" \
  pointer click --x 800 --y 400 --hold-ms 40 \
  --expected-process-id 1234 \
  --expected-executable-name Example.exe \
  --expected-executable-path 'C:\Apps\Example.exe'
```

Replace example coordinates with native primary-screen pixels from the
capture; do not scale through a Rule's reference viewport. Use
`pointer click-current-position` with the same identity and hold arguments to
click without moving. The endpoint is `/v1/pointer-inputs/invoke`. The client
follows the invocation to its durable terminal result without requiring a Rule.

Keep all three expected foreground arguments when replacing the example
command with any of the following.

- `pointer state` reads the cursor position and three mouse buttons.
- `pointer move --x 800 --y 400` moves without a button press.
- `pointer right-click --x 800 --y 400 --hold-ms 40` holds for 1–2000 ms.
- `pointer drag --x 800 --y 400 --to-x 960 --to-y 450 --duration-ms 240`
  presses the left button, moves to a distinct destination over 32–2000 ms
  and releases in one invocation. Cancellation still triggers release.
- `pointer scroll --x 800 --y 400 --notches -2` moves to the target and
  scrolls vertically. Use 1–12 steps, positive up or negative down.

For these five commands, inspect the terminal result's `observed` object for
`x`, `y`, `leftDown`, `rightDown`, `middleDown` and UTC `sampledAt`. A cursor
outside the primary screen blocks the operation. If a button is already
pressed, only `state` can proceed among these five. On
`INPUT_RELEASE_FAILED`, stop and check the button state before further input.
Use a new capture to verify the application's response.

## Rule Actions

After a fresh capture reports a matched Rule, open the local workspace
guide and follow the returned catalog URLs. Use `GET /v1/rules` or
`GET /v1/rules/<exe>/status` for installation information when the game is
closed. These endpoints do not establish the current foreground.

Compare the matched Rule and catalog generations. For a call that depends
on earlier evidence, include `"expectedRule":{"id":"<exe>","generation":"<sha256>"}`
at the top level next to `actionId`, `capability`, `ruleId` or the Reaction
fields. Use the generation from the actual evidence. Require status
`supportsExpectedRule: true` for version-sensitive operations. Stop on
HTTP 409 `rule_generation_conflict`. Preserve the error, take new evidence
and repeat any necessary approval. Do not automatically resend input.

Invoke the highest-level authorized Action with its reviewed JSON body.

```bash
curl --fail --silent --show-error \
  -H 'Content-Type: application/json' \
  --data-binary @/absolute/path/to/action-request.json \
  "$WINDOWS_AGENT_HTTP_ORIGIN/v1/actions/invoke"
```

Finite Actions require a terminal `COMPLETED` response. Streaming Actions
require following the returned durable watch stream to exactly one terminal
state. Action completion is not the external goal unless the declared output
contains its independent domain postcondition.
