# Remote forwarding inside windows-intent.exe

[Setup and controls](README.md) · [繁體中文遷移手冊](remote-handoff.zh-Hant.md) · [Wire format attribution](NOTICE-remote.txt)

## Ownership

The signed-in Windows user runs one independent GUI companion. The main thread owns hotkey registration, the tray, the queue view and the protected OSD. A recorder serializes WGC captures and journal commits. A separate Go worker owns account refresh, the paired Remote connection, delivery receipts and reply tracking. Coalescing queue snapshots and complete display updates keeps network I/O off the native message thread. The journal owns every key press.

The destination remains a loaded conversation in its existing Codex Desktop. Windows sends one text item. Desktop uses its own tools to fetch and view the named PC images. There is no separate sender, second routing conversation, local Codex daemon, cross-machine answer mailbox or file mirror. Windows does not supply Desktop with an SFTP login.

## Controller lifecycle

The [controller](../../internal/codexremote/controller.go) implements the v3 Remote relay used by this project. This is a version-specific integration. Provider availability, device permission and host compatibility require a live check.

| Command | Effect |
| --- | --- |
| `--remote-status` | Report local enrollment and binding state. Does not contact the provider. |
| Harness `pc.sh connect-remote --thread <uuid>` | Serve one temporary Windows page on the trusted LAN for login, enrollment, computer pairing and explicit binding to a loaded thread. Resume from the first incomplete step. |
| Harness `pc.sh setup-remote` | Obtain an independent WindowsAgent login grant with S256 PKCE. An existing device can reauthorize only the same account and workspace. |
| Harness `pc.sh enroll-remote` | Enroll the Windows signing key with an interactive step-up grant. Persist `pending` before the finish request. |
| `--verify-remote-enrollment` | Resolve a pending enrollment by validating a fresh challenge for the same account, client and device. Does not enroll a second time. |
| `--remote-hosts` | List available paired hosts with their current online state and a local fingerprint. |
| Harness `pc.sh pair-remote --lan` | Present a separate, temporary Windows form for the Desktop manual code. Verify one new host appeared after the single submission. |
| Harness `pc.sh bind-remote --lan --thread <uuid>` | Review hosts, target thread and application policies on the PC form. Revalidate the policy and check the selected host and loaded thread before saving. |
| `--pair-remote` | Read a one-time code from the parent Windows console with visible input. Recheck the host list before binding. |
| `--bind-remote` | Review the executable policies and pin the selected host fingerprint, loaded thread UUID and policy digest. |
| `--check-remote` | Verify the current policy and open the exact bound host and thread. Close without sending a turn. |
| Harness `pc.sh check-remote --thread <uuid>` | Require the specified thread to match the saved binding, then check the policy and live destination without opening a browser or a LAN port. |
| `--retire-batch` | After manual reconciliation, retire one specified local marker. Never resubmit, delete or interrupt a Desktop turn. |
| `--quit` | Request listener shutdown. Verify exit before maintenance. |

The OAuth origin is `https://auth.openai.com`. The relay and pairing origin is `https://chatgpt.com`. Requests use the existing public Codex OAuth application identifier and the `WindowsAgent` originator. The OAuth identifier is public. The user must independently grant account and device access. Account scopes are `openid profile email offline_access api.connectors.read api.connectors.invoke`. Enrollment separately requests `codex.remote_control.enroll`. Review the actual browser prompts before granting access.

The [Harness](authorization.py) launches one hidden management operation with a random request ID. The default [setup flow](../../internal/codexremote/connect.go) publishes one `review_required` notice under `F9/auth-<request>.json`. Over the existing SFTP connection the Harness checks its request ID, action, random route, port and expiry. It builds a single `reviewUrl` with the configured PC name. The user chooses where to open it. Neither side launches a browser. The Harness listens on no port and never receives a callback or pairing code.

Within this 15-minute session the Windows page opens each OpenAI link in a new tab. An authorization lasts up to five minutes, capped by any earlier device challenge or session deadline. The user can renew an expired, unsubmitted authorization. Each form has a fresh revision. An old tab or a repeated submission redirects to the current step. Successful login, enrollment and pairing persist across sessions. Windows checks an unresolved enrollment before proceeding, skips the code entry if a paired host exists, and requires explicit confirmation of the current host, thread and policies. To add a second host use the individual pairing command.

A browser response alone cannot establish success. Wait for `completed` and the expected controller state. Windows replaces the notice with a terminal result. The Harness removes it after reading it. If the outcome is unknown, check `--remote-status`. Use `--verify-remote-enrollment` for a pending enrollment.

The individual login and enrollment commands expose a verified `authorizationUrl` and an optional `pasteUrl` through the Harness. In this mode it checks the exact authorization URL, action, client, scope, redirect, challenge and expiry. Omit `--lan` for a PC-only login.

The provider receives the same loopback `redirect_uri` on port 1455 or 1457 for authorization and token exchange. A Windows browser returns directly. A browser running on another device redirects to that device. The provider rejected a [private LAN hostname as a redirect](redirect-uri.zh-Hant.md) for both login and enrollment.

With `connect-remote` or a single-step command using `--lan`, the Harness selects a private address of the configured PC. The installed Windows executable binds that interface on an OS-assigned port for this operation. The [HTTP page](../../internal/codexremote/lan.go) is independent of the OAuth redirect and assumes the [trusted LAN](../../docs/authorization.md). It sends the browser response in cleartext on this LAN. Use only where the operator trusts the entire path.

The user pastes the complete returned address into the Windows form. Its same-origin POST carries the address in a bounded body. Windows checks the exact callback prefix, state, unique parameters and any supplied issuer and scopes. It never fetches or logs that address. The two paths share one deadline and one atomic acceptance decision. The controller holds the S256 verifier and exchanges the code directly with OpenAI. Closing the management operation closes both listeners. Never copy a returned URL, authorization code or pairing secret into a chat. Never import another application's login.

The single-step LAN pairing and binding commands each use a separate one-use route and a five-minute deadline. Keep the review URL private. The eight-character code is visible while typing in the Windows pairing form or console. Neither sends it to the Harness. The Harness receives the page location and terminal outcome. Pairing alone neither selects a conversation nor starts sending. If the new host cannot be confirmed, inspect the paired hosts before any new attempt. Never start a different host to obtain a pairing code for an existing loaded conversation.

The [Windows vault](../../internal/codexremote/vault_windows.go) stores the refresh grant, account identifiers, device identity and binding together under current-user [DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata). The signing key uses the Microsoft Software Key Storage Provider with P-256, signing-only usage and zero export policy. The implementation reads back [CNG key properties](https://learn.microsoft.com/en-us/windows/win32/seccng/key-storage-property-identifiers) and verifies signatures against the public key. It makes no hardware-backed key claim. Only validated enrollment, refresh and connection challenges are signed.

Remote account and device permissions may exceed F9's single-thread policy. Protect the signed-in Windows account and the PC file service. Local user protection does not isolate the app from other programs running as that user. An old Mac authorization remains a separate device. Review obsolete grants in account settings after migration. Removing the receiver source or stopping a process does not revoke access.

## Files and visibility

Under `%LOCALAPPDATA%\WindowsIntent` the executable uses the original `instance.lock` and `intent.log`. It keeps the new data in a separate `F9` directory.

| Relative path | Contents |
| --- | --- |
| `profile.json` | Reviewed executable paths, routes, prompts, OSD preferences and Visual Log permissions. No remote credentials or thread selector. |
| `controller.dpapi` | Protected controller record. Only the local Windows user manages it. |
| `frames/<id>.jpg` and `index.json` | Immutable JPEGs and ordered metadata. At most 90 retained key images. |
| `queue/<batch>.<state>` and `queue.json` | Authoritative rename markers and a published inspection snapshot. |
| `receipts/<batch>.json` | Client message ID, thread hash, expected and acknowledged turn, text digest, timestamps and answer progress. |
| `status.json` | Listener PID, update time, registration, latest capture, queue counts, Remote status and local presentation. |
| `watch/` | Optional finite observation manifest and recent follow-up references scoped to one batch. |

Remote carries one text item. Its header has `[F9 <batch>] $use-windows-intent-f9`, the executable, the frame count and an optional `steer` flag. Then come the OSD position, maximum mark count, Visual Log permission and the approved question. Each frame has dimensions, cursor pixels or `未知`, Unix time in milliseconds, byte count, SHA-256 and an absolute PC path. The [answering skill](../../.agents/skills/use-windows-intent-f9/SKILL.md) supplies the reading procedure and the reply grammar. The skill name is plain text. The Windows process still enforces its own policy and verifies the full submitted text against its receipt.

PC paths may expose a Windows user name. Once Desktop reads the files, their content can enter that conversation through the image viewer. Restrict access to PC files, Desktop history, tool output and downloaded copies accordingly. The [one-shot reader](read_frames.py) uses the configured SFTP client and an isolated `.scratch/windows-intent/view-…` directory per read. On failure it removes the incomplete download. It leaves successful files for Desktop to open.

## Submission and recovery

1. Check the selected environment against the paired host list, establish the v3 connection, initialize the peer and verify `remoteControl/status/read`. Verify `thread/read` identifies the bound loaded user thread and can accept input.
2. Check the target state for each batch. Use `turn/start` when idle. For an active thread, confirm the current in-progress turn and submit `turn/steer` with that exact `expectedTurnId`.
3. Verify the ordered local files, policy and sealed journal entry. The rename from `waiting` to `dispatching` decides the race with cancellation. Flush the receipt with `clientUserMessageId` and the digest of the exact text before the only permitted submission.
4. Confirm the returned turn ID and persist `answering`. An interrupted local marker update can finish after restart. On an ambiguous reply, read the latest four turns and up to 100 recent items per turn. Accept only a unique match of client ID, text digest and expected turn when steering. Unconfirmed results block later sends. No automatic resend or alternate route is available.
5. Read public items approximately every 700 ms while an answer is active. The accepted user message anchors the stream. Each original image must appear in press order as an `imageView` with the expected random basename. A changed parent directory on Desktop is fine. A subsequent user message or forwarding boundary disqualifies unrelated output. A sliding page must overlap the previous confirmed item. Ignore approvals, reasoning and command output.
6. Publish complete OSD updates in memory. A mixed-turn conclusion must contain a valid F9 XML block. Invalid or unrelated text cannot become that conclusion. Only a matching latest view can supply locations. After using a crop, reopen the full reference image in Desktop before returning coordinates. Windows checks the reference bytes and live targets before drawing marks. A later accepted batch supersedes local tracking of the older one.

The ordinary answer deadline is 150 seconds after acknowledgement. An approved observation can extend it to 30 seconds after its immutable end, whichever is later. The [observation helper](observe.py) uses the existing Evidence and Visual Log controls on the PC. It may share a finite recording, keeps up to three recent reference images and cannot submit prompts, set a destination or publish an answer. Treat an observation window as permission to capture the whole primary display across foreground changes.

## Verification boundary

The Go tests include synthetic HTTPS and WSS peers, both browser return paths, device challenge validation, pairing, binding, turn steering, ordered reads, cancellation and lost acknowledgements. Windows-only tests use temporary current-user keys and protected records. They do not sign into the live service. Keep test executables on loopback. Verify LAN access using the installed `windows-intent.exe` path because [Windows Firewall rules](https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/rules#applications-rules) can be path-specific. The [live acceptance checklist](remote-handoff.zh-Hant.md#4-啟動與驗收) requires the player's intended PC and Desktop.
