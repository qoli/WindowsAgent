# F9 conversation hotkey

[繁體中文安裝與遷移](remote-handoff.zh-Hant.md) · [Remote protocol and trust boundaries](remote.md) · [Management skill](../../.agents/skills/use-windows-intent/SKILL.md) · [F9 answering skill](../../.agents/skills/use-windows-intent-f9/SKILL.md)

**`windows-intent.exe` owns capture, the queue, Remote forwarding and the Windows OSD.** Each batch sends one text input to one paired Codex Desktop conversation. It contains the approved question, batch ID, timing, cursor positions, dimensions, byte counts, SHA-256 digests and absolute **PC** JPEG paths. The Remote submission has no image bytes, attachments or Mac paths.

```text
Windows F9 → WGC → retained PC JPEGs → in-process Remote Forwarder
                                      ↓ turn/start or turn/steer (text)
                              paired Codex Desktop conversation
                                      ↓ reads the named files over SFTP
                                      ↓ opens them in order with view_image
Windows OSD ← public progress and final answer from the same conversation
```

Desktop and its access to the PC files are still required. The Mac runs no F9 receiver, background image mirror, forwarding process or routing conversation. An ordinary `view_image` on a Mac cannot resolve a Windows drive letter. Codex uses its Windows PC tools to fetch the named files on demand. The supplied [read-frames helper](../../.agents/skills/use-windows-intent-f9/scripts/read-frames) validates the current destination, batch, order, sizes, hashes and JPEG dimensions and reports local `image_paths`. It exits after that batch. F9 never injects input.

The text names `$use-windows-intent-f9`. That skill holds the shared image-reading instructions, response conventions and OSD examples. The Windows message keeps the reviewed per-EXE question verbatim, the preferred card position, the tag limit and the Visual Log grant. Install the answering skill on the destination **before** updating the sender. A skill change alone requires no PC restart or new binding.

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

Use a trusted private connection. Follow [use-windows-pc](../../.agents/skills/use-windows-pc/SKILL.md) for the configured PC, its private spec, SFTP and interactive execution. The PC needs an interactive Windows amd64 user session, the installed matching Rule v7, WGC and the WindowsAgent capture worker. The build and administration examples use the repository Go version, Bash, Python 3.10+, Pillow, OpenSSH and the maintained PC clients. Link the Desktop skill from this checkout in the destination's environment. The companion is built separately from the main runtime bundle.

Use [the setup instructions](remote-handoff.zh-Hant.md) to link both skills in each environment that needs them. The management entry point `$HOME/.agents/skills/use-windows-intent/scripts/pc` runs the same commands as `tools/windows_intent/pc.sh` from another checkout.

For a new installation, review the executable's Rule guide and [example policy](../../Rules/PathOfExileSteam.exe/Intent/config.json). Use the exact foreground executable. `install` runs the maintained capture helper and requires a fresh matched result.

```bash
EXE=PathOfExileSteam.exe
tools/windows_intent/pc.sh check-rule --exe "$EXE"
tools/windows_intent/build.sh
tools/windows_intent/pc.sh install --exe "$EXE"
```

For an existing pre-integration installation, resolve old pending or uncertain deliveries and stop the old Windows listener first. Run the following **instead of install**. `stop-legacy` is a local, one-time stop handshake for the idle old receiver. It refuses a live router or unresolved submission. It leaves old files and grants intact.

```bash
tools/windows_intent/build.sh
tools/windows_intent/pc.sh stop-legacy
tools/windows_intent/pc.sh migrate
```

Migration imports the old Windows executable paths and enabled flags, creates fresh routes and reads each policy from the local Rule workspace. Review any customizations before binding. It never imports the old destination, credentials, receipts or images. The new journal lives under `%LOCALAPPDATA%\WindowsIntent\F9`. Old and new journals are independent. File installation verifies the uploaded bytes, retains a previous binary on replacement and leaves the listener stopped.

## Authorize and start

On the trusted LAN, keep the target conversation open on the intended Desktop. Stop the Windows listener. With the UUID of the conversation the user chose, run one command **on the Harness**.

```bash
tools/windows_intent/pc.sh connect-remote --thread "$THREAD_ID"
```

Send the user only the `reviewUrl` from the `review_required` notice and its expiry. The installed Windows companion serves this private HTTP page for up to 15 minutes. Use it only on a trusted LAN. Neither Windows nor the Harness automatically opens a browser. The same page skips steps already completed.

1. Select **開啟 OpenAI 登入**. Use the account and workspace of the target Desktop. Authorization opens in a separate tab. A phone browser can show a connection error after completing authorization. Copy its whole return address and paste it only into the Windows form in the original tab. On the PC the return is automatic. Refresh the setup tab to see the next step.
2. Approve the separate Remote device permission the same way. Check the expiry displayed for each authorization. An expired link can be renewed on the page before the setup session ends.
3. If Windows has no paired Desktop, enter its eight-character computer pairing code. The code is **visible while typing** and accepts the optional hyphen. Windows checks that one new host appeared. For an uncertain result check the host list before proceeding.
4. Select the intended online Desktop and review the UUID, applications, questions and screen access. Confirm the binding. Windows checks the policy and live destination before saving. Setup sends no turns or screenshots.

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
* `tools/windows_intent/pc.sh quit` posts a quit request. Confirm process exit before maintenance. The Windows tray also offers quit. The private log is `%LOCALAPPDATA%\WindowsIntent\intent.log`.
* `pc.sh update` replaces only the binary. `pc.sh list-exe` compares enrolled policies against the checkout without displaying paths, questions or routing identifiers. A different policy may be intentional.
* On a failed replacement, inspect the named verified backup and active file before restoring a known-good pair while stopped. A previous version cannot consume the new journal. Keep the old sender off while the new one is in use.

## Add or edit an executable

1. Select the canonical name from the executable workspace. For an existing Rule v7 without an F9 policy, run `tools/windows_intent/pc.sh init-rule --exe "$EXE"` offline. For a genuinely new workspace, add `--new-workspace` to create a minimal identity-only Rule v7 and guide. Neither form overwrites existing files or enrolls anything. Check a new Rule with `go run ./cmd/windows-rule check "$EXE" --json` and follow [Rule deployment](../../.agents/skills/deploy-windowsagent-rule/SKILL.md) when authorized.
2. Edit `Rules/<EXE>/Intent/config.json` and review `tools/windows_intent/pc.sh check-rule --exe "$EXE"`. Keep this question specific to the app. New policies disable follow-up recording. This file stays in the Harness workspace and does not change the Rule payload.
3. Resolve pending batches and stop the listener. To enroll another app, bring it to the foreground and run `tools/windows_intent/pc.sh add-exe --exe "$EXE"`. It requires a fresh matched Rule. For existing entries `refresh-rule --exe "$EXE"` preserves the path and enabled state. `remove-exe --exe "$EXE"` removes a secondary entry only. `install`, `add-exe` and `refresh-rule` accept `--prompt-file PATH` outside the checkout for a private question, standard display and no recording.
4. Review `list-exe`, then run `connect-remote --thread "$THREAD_ID"` to confirm the changed policy. Existing pairing can be reused. Check the connection, start the listener and verify its heartbeat. All enrolled programs share the confirmed destination.

## Delivery and display

Windows retains at most 90 key snapshots. Dispatching and answering paths are pinned. Evicting part of a waiting comparison expires that comparison. A full store of pinned images rejects a new comparison. Open batches fail closed on restart. The 90-frame limit does not erase Desktop history, deliberate downloads or Evidence recordings.

A local marker rename settles cancellation against delivery. Windows records a unique client ID and text digest **before** submission. If the acknowledgement is lost, `uncertain` blocks further sends. Recovery only reads recent items for the exact same input, thread and expected turn. It never replays. After independent inspection of that batch in Desktop, a stopped listener's `--retire-batch` command can end local tracking for the named ID. It cannot recall, acknowledge or resend anything.

The forwarder checks ordered `imageView` filenames following the matching user message. Public `F9｜` progress can update the card. A complete `F9完畢｜` progress message with the XML marker can end the F9 portion of a mixed turn. A completed mixed turn also requires the marker. Tool output and reasoning stay out of the card. The final line uses [the shared XML layout](../windows_osd/README.md#use-from-any-local-conversation).

```xml
<!--F9OSD <overlay x="400" y="60"><text>先比較這個數值。</text><arrow x1="680" y1="390" x2="810" y2="470">目前數值</arrow></overlay> -->
```

Windows receives the validated layout in memory. The display is non-activating, click-through and capture-excluded. An unverified location stays a reference label or is omitted. The ordinary tracking window is 150 seconds. A preapproved `visualLog: true` policy permits the Desktop skill to request a finite observation of 1–3600 seconds when needed. This can record **the entire primary screen, including other apps**. The helper cannot extend, restart or stop a shared recording. See the skill for the one-shot commands. No recording is needed to open F9 paths.

## Verification

```bash
go test -race ./internal/codexremote ./internal/intent ./internal/osdxml ./internal/screenosd
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/codexremote ./internal/intent ./cmd/windows-intent
tools/windows_intent/build.sh
python3 -B -m unittest discover -s tools/windows_intent
python3 -B -m unittest discover -s tools/windows_osd
```

The synthetic relay and native tests cover separate layers. Live acceptance needs an authorized Windows enrollment, paired Desktop, a real F9 tap and comparison, a busy-turn steer with unchanged turn ID, the ordered image views and independently observed OSD. A successful preflight cannot establish those outcomes.
