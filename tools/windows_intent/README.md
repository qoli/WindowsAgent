# F9 conversation hotkey

[繁體中文安裝與使用手冊](remote-handoff.zh-Hant.md) · [Remote protocol and trust boundaries](remote.md) · [Management skill](../../.agents/skills/use-windows-intent/SKILL.md) · [F9 answering skill](../../.agents/skills/use-windows-intent-f9/SKILL.md)

**Press F9 in a configured application to ask Codex about the screen.** Windows saves the image and cursor position at key-down. `windows-intent.exe` sends one text item to your chosen Codex Desktop conversation and displays the reply on the Windows OSD.

```text
Windows F9 → WGC → retained PC JPEGs → in-process Remote Forwarder
                                      ↓ turn/start or turn/steer (text)
                              paired Codex Desktop conversation
                                      ↓ reads the named files over SFTP
                                      ↓ opens them in order with view_image
Windows OSD ← public progress and final answer from the same conversation
```

The entire text is `[F9 <batch>] $use-windows-intent-f9` plus optional ` · steer`. The reviewed profile stays bound unchanged. Existing Windows profile hashes still include the legacy prompt field. New v1 profiles use a fixed `F9` value for compatibility. The field never enters compact messages. Put ongoing behavior in the private agreement. Updating the Windows listener binary is necessary to switch older installations to compact messages.

The answering skill uses the [read-frames helper](../../.agents/skills/use-windows-intent-f9/scripts/read-frames) to fetch the batch over SFTP. It checks the destination, frame order, sizes, hashes and JPEG dimensions and returns local `image_paths` for `view_image`. F9 never injects input. You can change the answering instructions without restarting F9 or rebinding the conversation.

## Per-application F9 agreements

For workspaces created before compact notifications, move any desired behavior into the private agreement and remove the obsolete `defaultPrompt` key from the local Intent configuration. The setup CLI no longer accepts prompt files. Installed profiles do not need to be refreshed for this change.

In any conversation on the same Desktop, ask Codex to remember an F9 preference for a specific game, edit one condition, show the current agreement, pause it, resume it or restore defaults. For example, “For this game, whenever I press F9 on equipment, recommend keep or replace and highlight the decisive stat.” Temporary instructions stay in the conversation.

The management skill uses `scripts/preferences` to read and atomically replace `${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/Rules/<Executable.exe>/config/f9.md` outside the checkout. The file contains a version, enabled flag, revision and up to 32 KiB total of UTF-8 Markdown including the header. Updates require the revision returned by `show`. Pausing retains the text. Reset clears it and retains the revision to prevent stale writes. Preferences persist across threads and restarts on this Harness until changed or reset. They are visible to the answering conversation. Keep secrets out.

After verifying the batch, `read-frames` returns only the active flag and revision for the verified Rule ID. The Harness reads the active agreement on demand with `scripts/preferences show --exe "$EXE"`. This is the sole persistent source of situation-specific behavior. Write conditions, goals, approved scope, method, exclusions and success criteria in ordinary language. No per-task PC prompt, profile refresh or separate task catalog is needed. Current user restrictions, binding and permission limits remain in force. Missing, empty or paused agreements yield advice only. Invalid files fail explicitly.

For explicitly authorized operations the answering skill uses `claim-task` with the revision returned by `read-frames`. It verifies the current thread, receipt, latest batch, executable, last frame and active revision. A single-use marker in `Rules/<Executable.exe>/state/f9-claims/<batch>` under the same private root persists to prevent replay. A claim grants no authority, sends no input and proves no outcome. Check live foreground, context and actual execution method before dispatch and independently verify the result.

## Controls

| Gesture | Effect |
| --- | --- |
| Tap F9 in an enrolled application | Capture the primary monitor with the cursor at key-down. Commit the image on short release. |
| Tap again within one second | Compare images in press order after a quiet second. A missing frame invalidates the comparison. |
| Tap while the destination is active | Steer the confirmed active turn. The latest accepted batch owns answer tracking. |
| Hold for at least 800 ms | Discard that press and cancel waiting batches. Already submitted turns continue. |
| Open the tray menu | Inspect pending batches, pause or resume sending, cancel one or all waiting batches, dismiss the answer or quit. |
| Switch applications | Release F9 outside the enrolled foreground. A saved batch retains its original binding. |

A pause lasts for this listener process. It leaves capture and in-flight answer tracking active. Quit for a full stop. The local waiting list is independent of Codex. The forwarder never uses a Desktop queue, resumes a thread or changes hosts after a failure.

## Prepare the PC

Use a trusted private connection. Follow [use-windows-pc](../../.agents/skills/use-windows-pc/SKILL.md) to configure the PC, SFTP and interactive execution. The PC needs a signed-in Windows x64 user, Windows Graphics Capture (WGC) and the WindowsAgent capture worker. For the Harness commands below, use the repository's Go version, Bash, Python 3.10+, Pillow and OpenSSH. Run the commands from the WindowsAgent repository root.

Follow the [setup instructions](remote-handoff.zh-Hant.md#1-準備環境與技能) to link `use-windows-intent` on the Harness and `use-windows-intent-f9` on the Desktop that will answer. The management entry point `$HOME/.agents/skills/use-windows-intent/scripts/pc` runs the same commands as `tools/windows_intent/pc.sh` from any working directory.

Review the application's Rule guide and [example policy](../../Rules/PathOfExileSteam.exe/Intent/config.json). If you need to create the Rule or F9 policy, follow steps 1 and 2 under [Add or edit an executable](#add-or-edit-an-executable). Bring the application to the foreground and substitute its exact executable name below. Check the OSD settings and screen permissions before installing.

```bash
EXE=PathOfExileSteam.exe
tools/windows_intent/pc.sh check-rule --exe "$EXE"
```

Build and install the companion separately from the main runtime bundle.

```bash
tools/windows_intent/build.sh &&
tools/windows_intent/pc.sh install --exe "$EXE"
```

`install` verifies the foreground executable and its installed Rule v7 with a fresh capture. It checks the uploaded files under `%LOCALAPPDATA%\WindowsIntent` and leaves F9 stopped for authorization.

## Authorize and start

Enable Remote Control on the intended Codex Desktop and keep the chosen conversation open. Set `THREAD_ID` to its UUID. With F9 stopped, run this command on the Harness over the trusted LAN.

```bash
tools/windows_intent/pc.sh connect-remote --thread "$THREAD_ID"
```

Send the user only the `reviewUrl` from the `review_required` notice and its expiry. The installed Windows companion serves this private HTTP page for up to 15 minutes. Use it only on a trusted LAN. Neither Windows nor the Harness automatically opens a browser. The same page skips steps already completed.

1. Select **開啟 OpenAI 登入**. Use the account and workspace of the target Desktop. Authorization opens in a separate tab. A phone browser can show a connection error after completing authorization. Copy its whole return address and paste it only into the Windows form in the original tab. On the PC the return is automatic. Refresh the setup tab to see the next step.
2. Approve the separate Remote device permission the same way. Check the expiry displayed for each authorization. An expired link can be renewed on the page before the setup session ends.
3. If Windows has no paired Desktop, enter its eight-character computer pairing code. The code is **visible while typing** and accepts the optional hyphen. Windows checks that one new host appeared. For an uncertain result check the host list before proceeding.
4. Select the intended online Desktop and review the UUID, applications, OSD settings and screen access. Confirm the binding. Windows checks the policy and live destination before saving. Setup sends no turns or screenshots.

Wait for `completed` and `enrolled` before starting F9. If the page expires, check status and run the same command again. A completed pairing persists. Never paste the callback, code or grant into chat, logs or command arguments. See [authorization and single-step recovery](remote.md#controller-lifecycle) for a PC-only login or pairing another Desktop.

To verify a saved binding and start from the Harness, run the following commands once. The first opens a fresh connection to the selected conversation without sending input, showing a console or serving a page. It requires the listener to be stopped.

```bash
tools/windows_intent/pc.sh check-remote --thread "$THREAD_ID" &&
tools/windows_intent/pc.sh start
```

### Alternative local administration

Use the signed-in user's **Windows PowerShell console**. The GUI executable attaches to the parent console. Wait for each command.

```powershell
$f9 = Join-Path $env:LOCALAPPDATA 'WindowsIntent\windows-intent.exe'
function Invoke-F9Management([string]$Option) {
    $process = Start-Process -FilePath $f9 -ArgumentList $Option -NoNewWindow -Wait -PassThru
    if ($process.ExitCode -ne 0) { throw "F9 command failed ($Option)" }
}
Invoke-F9Management '--remote-status'
Invoke-F9Management '--remote-hosts'
```

For console-only pairing, enable Remote Control on the intended Desktop and use `Invoke-F9Management '--pair-remote'`. Enter that Desktop's current code at the visible Windows prompt. Confirm the host is online. Open the intended conversation in that exact Desktop. Obtain its UUID from the conversation and review the PC policy, especially `visualLog`. Skip `--bind-remote` if the Windows page already confirmed the binding.

```powershell
Invoke-F9Management '--bind-remote'
Invoke-F9Management '--check-remote'
Start-Process -FilePath $f9
```

Binding prompts for the exact host fingerprint, conversation UUID and `BIND`. The live check reads the paired host and loaded thread without sending a message. The app starts forwarding when launched with no arguments. For an already bound installation, `tools/windows_intent/pc.sh start` additionally checks two fresh heartbeats from the launched PID at least ten seconds apart. Do not launch twice.

## Inspect and change

* `tools/windows_intent/pc.sh status` checks the Windows heartbeat. `registration=armed` means F9 is registered. `inactive` is normal elsewhere. `remote.state=idle` describes local work, independent of live host connectivity.
* `queue` counts waiting, dispatching and answering batches. `remote.batch`, `turnId`, `steered`, `stage`, `error` and `reason` distinguish submission, tracking and completion. `osd.phase=shown` confirms the protected surface was painted. Compare `marks`, `boxes`, `arrows` and `referenceLabels` with `requested`. A receipt alone cannot prove display.
* [Optional Watchdog management](../../docs/design/windows-watchdog.md#optional-windows-intent-target) starts F9 at interactive logon and recovers a missing listener. A reported stop persists until an explicit start.
* `tools/windows_intent/pc.sh quit` posts a quit request. Confirm process exit before maintenance. The Windows tray also offers quit. The private log is `%LOCALAPPDATA%\WindowsIntent\intent.log`.
* `pc.sh list-exe` compares OSD settings and Visual Log access against the checkout without displaying paths or routing identifiers. A different policy may be intentional.
* To update the executable, resolve any outstanding batches, quit F9 and verify the process has exited. Run `tools/windows_intent/build.sh` and then `tools/windows_intent/pc.sh update`. The tool verifies the installed bytes and keeps the settings and binding. Check the connection before restarting. If the update fails, keep F9 stopped and inspect the installed file and the backup named in the output.

## Add or edit an executable

1. Select the canonical name from the executable workspace. For an existing Rule v7 without an F9 policy, run `tools/windows_intent/pc.sh init-rule --exe "$EXE"` offline. For a genuinely new workspace, add `--new-workspace` to create a minimal identity-only Rule v7 and guide. Neither form overwrites existing files or enrolls anything. Check a new Rule with `go run ./cmd/windows-rule check "$EXE" --json` and follow [Rule deployment](../../.agents/skills/deploy-windowsagent-rule/SKILL.md) when authorized.
2. Edit `Rules/<EXE>/Intent/config.json` and review `tools/windows_intent/pc.sh check-rule --exe "$EXE"`. Keep behavior in the private agreement. New policies disable follow-up recording. This file stays in the Harness workspace and does not change the Rule payload.
3. Resolve pending batches and stop the listener. To enroll another app, bring it to the foreground and run `tools/windows_intent/pc.sh add-exe --exe "$EXE"`. It requires a fresh matched Rule. For existing entries `refresh-rule --exe "$EXE"` preserves the path and enabled state. `remove-exe --exe "$EXE"` removes a secondary entry only.
4. Review `list-exe`, then run `connect-remote --thread "$THREAD_ID"` to confirm the changed policy. Existing pairing can be reused. Check the connection, start the listener and verify its heartbeat. All enrolled programs share the confirmed destination.

## Delivery and display

Windows retains at most 90 key snapshots. Dispatching and answering paths are pinned. Evicting part of a waiting comparison expires that comparison. A full store of pinned images rejects a new comparison. Open batches fail closed on restart. The 90-frame limit does not erase Desktop history, deliberate downloads or Evidence recordings.

A local marker rename settles cancellation against delivery. Windows records a unique client ID and text digest **before** submission. If the acknowledgement is lost, `uncertain` blocks further sends. Recovery only reads recent items for the exact same input, thread and expected turn. It never replays. After independent inspection of that batch in Desktop, a stopped listener's `--retire-batch` command can end local tracking for the named ID. It cannot recall, acknowledge or resend anything.

The forwarder checks ordered `imageView` filenames following the matching user message. Public `F9｜` progress can update the card. A complete `F9完畢｜` progress message with the XML marker can end the F9 portion of a mixed turn. A completed mixed turn also requires the marker. Tool output and reasoning stay out of the card. The final line uses [the shared XML layout](../windows_osd/README.md#use-from-any-local-conversation).

```xml
<!--F9OSD <overlay x="400" y="60"><text>先比較這個數值。</text><arrow x1="680" y1="390" x2="810" y2="470">目前數值</arrow></overlay> -->
```

Windows receives the validated layout in memory. The display is non-activating, click-through and capture-excluded. An unverified location stays a reference label or is omitted. The ordinary tracking window is 150 seconds. A preapproved `visualLog: true` policy permits the Desktop skill to request a finite observation of 1–3600 seconds when needed. This can record **the entire primary screen, including other apps**. The helper cannot extend, restart or stop a shared recording. See the skill for the one-shot commands. No recording is needed to read the original snapshots.

## Verification

```bash
go test -race ./internal/codexremote ./internal/intent ./internal/osdxml ./internal/screenosd
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/codexremote ./internal/intent ./cmd/windows-intent
tools/windows_intent/build.sh
python3 -B -m unittest discover -s tools/windows_intent
python3 -B -m unittest discover -s tools/windows_osd
```

The synthetic relay and native tests cover separate layers. Live acceptance needs an authorized Windows enrollment, paired Desktop, a real F9 tap and comparison, a busy-turn steer with unchanged turn ID, the ordered image views and independently observed OSD. A successful preflight cannot establish those outcomes.
