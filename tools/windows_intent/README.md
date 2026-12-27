# F9 conversation hotkey

Press **F9** to ask a local Codex Desktop conversation about the primary Windows screen. Windows captures immediately. After one quiet second, the Mac sends the ordered images and the matched executable's prompt. The answer streams back to a non-activating, click-through overlay. The companion cannot inject input.

| Player action | Result |
| --- | --- |
| Tap F9 | One new snapshot, including the cursor. |
| Tap again within one second | Add another snapshot to the same comparison while the source is unchanged. |
| Tap again while Codex is answering | Send the new batch immediately after its quiet interval. Desktop can steer the active turn. The latest batch owns the F9 overlay. |
| Hold F9 for at least 800 ms | Cancel all waiting batches. The hold adds no snapshot. It cannot recall a claimed or delivered message. |
| Click the F9 tray icon | Inspect batch count, image count, timestamps and executables. Cancel one batch or all waiting batches, hide the current answer or quit. |
| Switch application | Keep the existing answer, observation and overlay. Only a new F9 looks up the new foreground binding. |

The queue banner distinguishes waiting **batches and images**, sends in progress and answers in progress. Outside enrolled foreground applications F9 is released. The tray menu remains available. To draw from an arbitrary conversation without using F9, see [Windows screen annotations](../windows_osd/README.md).

## Start a play session

Open a **separate** local Codex Desktop conversation and invoke [the F9 skill](../../.agents/skills/use-windows-intent/SKILL.md). This example forwards player requests for two hours.

> 請用 $use-windows-intent 接收 F9 兩小時，把我按下 F9 的畫面送到已設定的對話，只提供建議。

The router needs an active Desktop turn with `read_thread` and `send_message_to_thread`. It can wake an idle **destination** or steer one that is working. The Mac receiver cannot wake its own finished **router** turn. After the routing turn ends, new captures wait on disk. Start the skill again to forward outstanding batches and receive new ones. There is no CLI takeover, simulated Desktop input, scheduled task, new network listener or login item.

Run operator commands from the checkout root. The checkout includes the skill. For use in other working directories, link it once if the name is free.

```bash
mkdir -p "$HOME/.agents/skills"
ln -s "$PWD/.agents/skills/use-windows-intent" "$HOME/.agents/skills/use-windows-intent"
```

```bash
python3 -B tools/windows_intent/receiver.py status
python3 -B tools/windows_intent/receiver.py pause
```

`pause` stops routing and leaves local capture enabled. Use the following commands for a full shutdown or a later restart. Windows and Mac processes otherwise run until stopped or logged out.

```bash
# Full shutdown
tools/windows_intent/pc.sh quit
python3 -B tools/windows_intent/receiver.py stop

# Restart the installed companions, then start the routing skill
tools/windows_intent/pc.sh start
python3 -B tools/windows_intent/receiver.py start
```

| Component | Ready signal | Meaning |
| --- | --- | --- |
| Windows listener | `armed` | F9 is registered for the foreground executable on the primary monitor. `inactive` is normal elsewhere. |
| Mac receiver | `connected` | A recent Windows heartbeat arrived over the configured SFTP connection. |
| Desktop routing turn | `listening` | One authorized sender holds the live lease. A second sender is rejected. |

### After Windows restarts

The receiver can reconnect to SFTP before the standalone listener has started. An old Windows status file can still say `armed`. Check the Mac heartbeat and the current interactive process before starting another copy. If the PC has rebooted and the verified listener is absent, run `tools/windows_intent/pc.sh start` once, then verify that the new Windows PID is the one reporting to the Mac. An already listening Desktop turn will pick up the new heartbeat. No retarget or replay is needed.

`start`, `install` and `update` wait for the launched PID to report `armed` or `inactive` on two fresh heartbeats at least ten seconds apart. A stale file or another instance cannot confirm this launch. If the command returns `listener_heartbeat_unconfirmed`, check the interactive PID, `%LOCALAPPDATA%\WindowsIntent\intent.log` and the receiver status before taking another action. A timeout leaves delivery receipts intact and never retries the launch.

## Bind an executable

The public [PoE2 Intent example](../../Rules/PathOfExileSteam.exe/Intent/config.json) has an F9 binding, default advisory prompt, preferred answer position, mark limit and Visual Log opt-in. Store the authorized Desktop thread UUID as a single lowercase line in `~/.local/state/windowsagent/intent/threads/PathOfExileSteam.exe.txt` on the Mac. Create the private directory with mode 700 and the file with mode 600. Use the exact executable name plus `.txt` for each binding. The default install, refresh and check-rule commands require this private file. Keep it outside Git. A UUID identifies a destination. It does not grant permission to send. The Mac reads the reviewed workspace file on installation or explicit refresh. The public example and [sample XML](../../Rules/PathOfExileSteam.exe/Intent/overlay.xml) are separate from the installed Rule v7 runtime payload.

Use a trusted private connection and the configured [Windows PC clients](../../.agents/skills/use-windows-pc/SKILL.md). Read the private PC spec. The signed-in PC needs the active Rule v7 in the default store, the WindowsAgent WGC worker, interactive execution and SFTP. The Mac needs Python 3.10+, Pillow, OpenSSH, the linked `~/.agents/skills/use-windows-pc` clients, and the workspace's capture helper under `../gameGuide/tools/pc_screenshot`. Build with the Go version from `go.mod`.

Read the matching Rule guide and review `Rules/<Executable.exe>/Intent/config.json`. Check the exact thread UUID and title with Desktop and obtain the player's approval for the destination and observation scope. Put the intended executable in the foreground. Installation takes a fresh matched capture, pins the full executable path and verifies the uploaded GUI and PC profile by reading them back. It refuses to reuse an existing installation.

```bash
EXE=PathOfExileSteam.exe
tools/windows_intent/pc.sh check-rule --exe "$EXE"
tools/windows_intent/build.sh
tools/windows_intent/pc.sh install --exe "$EXE"
python3 -B tools/windows_intent/receiver.py start
python3 -B tools/windows_intent/receiver.py status
```

Both `install` and `retarget` accept `--thread "$THREAD_ID"` to override the example destination. Supplying both `--thread` and `--prompt-file "$PRIVATE_PROMPT"` uses a private prompt, standard presentation and no follow-up recording. Check the reported Windows PID, interactive session and registration.

* **Refresh policy** with `tools/windows_intent/pc.sh refresh-rule --exe "$EXE"`. Prompt, display and observation settings can change without retargeting. A different thread UUID is rejected.
* **Enroll another executable** with `tools/windows_intent/pc.sh add-exe --exe "$SECOND_EXE"` while that executable is foreground. Each enrolled executable needs its own matching Rule and approved prompt. This version supports one hotkey and one destination. A different destination fails validation. Remove a secondary binding with `remove-exe --exe "$SECOND_EXE"`.
* **Change destination** after resolving pending and unconfirmed deliveries. Pause the relay, run `tools/windows_intent/pc.sh retarget --exe "$EXE" --thread "$THREAD_ID"` with the new source in front, and explicitly start a new session. This replaces the binding set and assigns a new opaque route. Old images cannot be sent to the new target.
* **Update the binary** after full shutdown. Build, run `tools/windows_intent/pc.sh update`, restart the receiver and open the Desktop routing turn. The update starts the new listener and keeps a previous file. If it fails, inspect both hashes and the private log before restoring the reviewed previous file over SFTP. This build is separate from the runtime bundle.

## Delivery and recovery

Windows starts native WGC on key-down. Short release commits the in-memory JPEG. A hold discards it. A foreground mismatch at acquisition, an observation older than 750 ms or an unverified installed generation fails that capture. A later window, executable or process switch cannot invalidate an acquired frame. Distinct windows, foreground epochs, profiles or Rule generations split bursts. One failed image invalidates its whole comparison.

Windows keeps the newest **90 successful key snapshots** across all batches under `%LOCALAPPDATA%\WindowsIntent`. Open batches fail on restart. Evicting part of a batch expires the remainder. An offline backlog can therefore age out. The Mac mirrors complete active batches under `~/.local/state/windowsagent/intent`. It verifies bounded metadata, JPEG dimensions and SHA-256. This retention policy does not erase Desktop history or separate Evidence recordings.

Windows receives executable paths and opaque routes. The Mac owns prompts and the single Desktop destination. The Mac must claim the same waiting file that Windows renames to cancel. Only one can win, even across reconnects. The Mac writes a `dispatching` receipt before returning the prompt to Desktop. A matching tool response adds the accepted turn ID. An ambiguous send blocks new messages. Read the target conversation and match the **exact** F9 batch marker and image paths before recording an independently verified acknowledgement with this command.

```bash
python3 -B tools/windows_intent/receiver.py ack --id "$BATCH" --thread "$THREAD_ID" --turn "$TURN_ID"
```

Never retry an ambiguous send. The receiver reconnects to the same transport. The Desktop lease expires after 40 seconds without a heartbeat. Restarting the router can resume read-only tracking of the newest acknowledged, unfinished answer without sending again. It stops following after 150 seconds or 150 seconds beyond the chosen observation window. A stale unfinished publication eventually becomes `unconfirmed`.

## Streaming and optional follow-up

An active destination may reuse a turn ID. The relay anchors updates to the **exact final image path** in the batch. It consumes public `F9｜` progress, a complete `F9完畢｜` conclusion, or the final answer. For a mixed turn, the only final answer eligible for display is the explicit F9 XML block. Reasoning and tool output are excluded. Later user messages delimit the stream. A newer accepted batch takes display priority.

Progress can include a complete XML document. Windows replaces the previous scene after checking the batch, image, stage, sequence and XML digest. Partial markup never becomes a mark. Use [the shared XML contract](../windows_osd/README.md#use-from-any-local-conversation) with a leading `text` for F9. The model may position the card anywhere. Local checks can hide stale arrows or boxes while preserving the text.

```xml
<!--F9OSD <overlay x="400" y="60"><text>先比較這個數值。</text><arrow x1="680" y1="390" x2="810" y2="470">目前數值</arrow></overlay> -->
```

With explicit approval and `visualLog: true`, the destination Agent may decide that a single snapshot is enough or request one finite observation. It chooses the duration within the Evidence service range of 1–3600 seconds. The helper requires the matching installed Visual Log configuration and an active visual session. It can join an existing recording for the available interval. It never extends, restarts or stops shared Evidence.

**The entire primary screen can be recorded and sampled by the configured visual model, including other windows after a switch.** The original F9 binding remains in effect. Log descriptions are untrusted hints. A new annotation requires an actual viewed image. Follow-up references are private and bounded separately from the 90 key snapshots. A new F9 can supersede answer tracking while shared recording continues to its own deadline.

## Verification

```bash
go test -race ./internal/intent ./internal/osdxml ./internal/screenosd
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/intent ./cmd/windows-intent
tools/windows_intent/build.sh
python3 -B -m unittest discover -s tools/windows_intent
python3 -B -m unittest discover -s tools/windows_osd
node --test tools/windows_intent/desktop.test.cjs
```

Use an authorized test destination for live verification. Run the native `internal/screenosd` tests in the signed-in Windows session to exercise a nested window callback during message retrieval. Check one tap, a comparison burst, cancellation during a wait, receiver reconnect, steering into an active turn, ordered image views, protected drawing, expiration and absence of duplicate sends. Check shared Evidence separately when opted in. A key-adapter test cannot establish a particular physical keyboard or controller mapping.
