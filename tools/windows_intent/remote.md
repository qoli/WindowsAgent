# Native F9 Remote Control client

[繁體中文 · F9 Remote 配對與交接手冊](remote-handoff.zh-Hant.md)

WindowsAgent implements the controller side of the v3 relay protocol in this
directory. The controller runs in the Mac sender. There is no separate bridge
executable, dedicated relay conversation, CLI login import or new Codex host.
The existing Desktop sender stays active until an explicit handoff.

**Verified against the live service.** Controller enrollment (protocol `3`),
manual host pairing and `check-remote` (`state=ready`, `mode=steer`,
`transport=remote`) were verified on macOS against OpenAI's production OAuth
and Remote relay using the public Codex OAuth client ID and named
`WindowsAgent` identity. Local loopback tests cover the same flow with a
synthetic service. Step 4 sender handoff and real F9 presses remain separate
player-authorized steps.

## Check prerequisites first

Run this from the checkout. It only checks WindowsAgent metadata. It does not
open a browser, contact a service, unlock Keychain or ask for a code.

```bash
python3 -B tools/windows_intent/receiver.py remote-status
```

| Local state | Meaning and next action |
| --- | --- |
| `profile_missing` | No local controller profile exists (`next=setup-remote`). Run `setup-remote` in a local macOS terminal to create and complete it. This check cannot establish what the service authorizes. |
| `enrollment_required` | The profile passed local validation. The enrollment file is absent. The player can enroll a new device after reviewing the scope and named provider. |
| `enrollment_unconfirmed` | A previous enrollment may have reached the service. Run `verify-remote-enrollment --thread "$THREAD_ID"` once. It checks the same key with a fresh challenge and does not re-enroll or pair. If it fails, check the device with the provider. |
| `enrolled` | Local enrollment metadata exists. Run `remote-hosts` to verify current account access and list paired hosts. `lastListing`, if present, is a dated count from an earlier inspection. |

## Which identity is available?

The [reference controller](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/protocol.rs#L8-L14)
declares the same public OAuth client ID as the
[Codex CLI](https://github.com/openai/codex/blob/966b4b198f0ab6743ef3b98460abec5cd198d910/codex-rs/login/src/auth/manager.rs#L2010-L2036).
An [OAuth client identifier](https://www.rfc-editor.org/rfc/rfc6749#section-2.2)
identifies the application. On its own it proves neither account access nor
the right to act for a device.

The reference implementation [loads a Codex login](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/api.rs#L82-L88),
then [enrolls a device](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/controller.rs#L32-L82).
The service returns a separate controller ID. The controller creates its own key
and asks the user to [authorize enrollment in a browser](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/oauth.rs#L95-L118).
Pairing associates that controller with a particular host.

`setup-remote` writes the verified public registration defaults
(`setup` phase `codex_public_profile()`), and `enroll` cross-checks the server's
`account_user_id` against claims in WindowsAgent's own login JWT. It never
imports `~/.codex/auth.json`. The service accepts `originator=WindowsAgent` and
`User-Agent: WindowsAgent` on HTTPS and WSS requests with the shared public
`client_id` (`app_EMoamEEZ73f0CkXaXp7hrann`). Account access and device pairing
remain separate from Codex's first-party originator classifier, and device
authority can cover more conversations than the single thread chosen by the
player. For F9, the [Remote Control host](https://learn.chatgpt.com/docs/remote-connections)
must be the Desktop instance already running the conversation.

### WindowsAgent controller profile

WindowsAgent sets `originator=WindowsAgent` on the initial authorization and
device enrollment requests. The system browser keeps its own User-Agent.
HTTPS requests sent by the controller and the WebSocket handshake each carry
`User-Agent: WindowsAgent` and `originator: WindowsAgent`. The Remote client
also sends `WindowsAgent` as `clientInfo.name` when initializing the host
connection. The profile's `appId` selects the OAuth registration independently
of these labels.

Use a client authorized by the provider for this application. Keep existing
session exports and other applications' login files out of the profile.
This implementation expects a loopback callback,
authorization code with S256 PKCE, refresh grant and interactive
`codex.remote_control.enroll` step-up. The service must enforce reauthentication,
account, workspace and permitted scopes. Device authority can be broader than
the single thread to which this sender restricts itself.

On the Mac the player owns
`~/.local/state/windowsagent/intent/remote-controller/` (mode 0700). Its
`profile.json` (0600) contains the following local configuration fields. Keep all
values outside the checkout. A sample with dummy values cannot connect.

| Field | Contract |
| --- | --- |
| `version` | Integer `3` |
| `origin`, `issuer` | Exact HTTPS resource and authorization origins, without paths or trailing slash |
| `control`, `pair` | Absolute path of the Remote Control API prefix and the manual pairing endpoint on `origin` |
| `authorize`, `token` | Absolute authorization and token endpoint paths on `issuer` |
| `appId`, `scope` | Native application's public OAuth identifier and ordinary space-delimited scope, excluding the separate step-up grant |
| `redirectPort` | Registered local loopback port (`http://127.0.0.1:<port>/auth/callback`). For the public Codex registration use `0` (tries `1455`, then `1457`) or `1455`/`1457` (falls back to the other registered port if busy) |
| `accountUserId`, `workspaceId` | Provider-confirmed account user and workspace to bind to this enrollment |

The provider must allow S256 PKCE authorization-code exchange and public-client
refresh without a client secret. The token JSON must carry a non-empty
`access_token` and bearer `token_type`; `scope` and `expires_in` are validated
when present and optional when omitted (RFC 6749 §5.1 treats omitted `scope` as
unchanged). Callback paths use `/auth/callback` (not `/callback`). Step-up uses
`scope=codex.remote_control.enroll` with `reauth=remote_control` and `max_age=0`;
the browser will ask for a fresh password or passkey, MFA and an
`Authorize Codex on this device` consent. Do not direct Desktop pairing codes
to another service.

The Mac needs Python 3.10+, the existing F9 dependencies, Python `websockets` 13.1+
with its asyncio client and redirect control, the macOS `keyring` backend, the Swift toolchain
and Secure Enclave support. The helper keeps the device key in the
[Secure Enclave](https://developer.apple.com/documentation/cryptokit/secureenclave/p256/signing/privatekey).
The private directory holds the wrapped reference and the public enrollment
record. Keychain stores a rotating refresh grant for this application.
Run `setup-remote`, `enroll-remote`, `verify-remote-enrollment`, `pair-remote`
and `check-remote` in the player's **local macOS Terminal.app** with a real TTY
on stdin/stderr and an unlocked login Keychain in the GUI session. An SSH or
non-GUI session cannot write the macOS Keychain (`errSecInteractionNotAllowed`,
`-25308`), and piping stderr fails `local_terminal_required`. `Credentials.check()`
performs a temporary Keychain write/read/delete probe **before** opening any
browser page. A locked Mac, unavailable key or refused authorization stops the
operation. No browser opens in the background worker.

## Set up, enroll, pair and check without sending F9

Use only the player-approved thread ID from the private F9 profile. Run setup
once in local Terminal.app to create `remote-controller/profile.json` and
derive `accountUserId` and `workspaceId` from the player's own login JWT (never
guessed). It also saves that login's rotating `refresh_token` in a pending
Keychain entry. `setup-remote` refuses to overwrite an existing enrollment
(`remote_enrollment_exists`).

```bash
python3 -B tools/windows_intent/receiver.py setup-remote
python3 -B tools/windows_intent/receiver.py remote-status
python3 -B tools/windows_intent/receiver.py enroll-remote --thread "$THREAD_ID"
python3 -B tools/windows_intent/receiver.py remote-hosts --thread "$THREAD_ID"
```

`enroll-remote` renews the saved account refresh token non-interactively and
opens only the step-up device-confirmation page. If a device is enrolled
without `setup-remote` (an existing profile), it runs one ordinary account login
then step-up. A cancelled or timed-out step-up leaves `enrollment.json` absent
(`enrollment_required`) and keeps the account refresh token in Keychain, so
re-running `enroll-remote` opens **only** step-up again and never repeats the
account login.

Browser callback result pages distinguish outcomes: HTTP `200` shows
`Return to the WindowsAgent terminal for the result.`; HTTP `400` or `404`
shows an explicit rejection or old-tab message. Close old `auth.openai.com` or
loopback callback tabs so only the newest tab for the current run is used.

The OAuth application ID, the assigned controller ID and the paired host ID are
distinct.

If the intended host is missing, obtain its manual code from that same
service and host. Use a provider's Desktop device setup only when it explicitly
supports this registration. Enter the code at the hidden terminal prompt for
the displayed origin. Keep codes out of chat, logs, flags, pipes and shell
history.

```bash
python3 -B tools/windows_intent/receiver.py pair-remote --thread "$THREAD_ID"
python3 -B tools/windows_intent/receiver.py remote-hosts --thread "$THREAD_ID"
```

`host_added` reports a single change to the inventory. `check_hosts` means
the comparison was inconclusive. Check the terminal label and explicitly select
the intended host's 32-character fingerprint. It binds the service, controller
and environment. No host is auto-selected. Listing and pairing do not open
an App Server stream or replace the sender.

```bash
python3 -B tools/windows_intent/receiver.py check-remote --thread "$THREAD_ID" --host "$REMOTE_HOST"
python3 -B tools/windows_intent/receiver.py status
```

Expect `ready`, `remote`, `steer` and an `idle` or `active` target. This
performs account renewal and device proof but sends no turn input. It checks
the environment, platform and Codex home before requesting the target. The
selected thread must be loaded on this Mac. Its local session metadata must
match the first UUID in the rollout filename. The second UUID, if present,
identifies the rollout. No transcript file is read for this check.

## Handoff and recovery

After explicit handoff authorization, check for pending, claimed, answering,
unconfirmed and Codex-queued batches. Resolve previous work before switching.
Pause the old sender and verify `router=idle` and a connected receiver first.

```bash
python3 -B tools/windows_intent/receiver.py remote --thread "$THREAD_ID" --host "$REMOTE_HOST"
python3 -B tools/windows_intent/receiver.py status
```

Verify `router=listening`, `transport=remote`, `mode=steer`, the new PID and
`forwarder.remoteHost`. For an authorized press verify the delivery receipt,
image view and OSD on Windows. `receiver.py pause` ends the sender. The
receiver and the controller enrollment remain separate. Revoke access using
the provider's device and application management controls. Confirm revocation
before retiring local state.

On loss of a reply, inspect the receipt and the `direct` diagnostic in
`status`. Reconnect only to the same host, thread and mode. A pending
submission can be reconciled by its client ID and exact prompt digest.
Never resend an uncertain batch. A failed authorization, changed origin,
missing host, unloaded target, changed turn, sequence gap or missing fragment
does not trigger another host, mode or conversation.

## Protocol and checks

| Boundary | WindowsAgent implementation |
| --- | --- |
| Account and device | [Interactive authorization](remote_grant.py), [device proof](remote_device.py), [hardware key](remote_key.swift). Validate origin, path, purpose, nonce, expiration, account, controller, scopes and session binding before signing typed payloads. |
| Relay | [Service client](remote_access.py). Enroll once, list bounded pages, claim a code explicitly and refresh a session before opening WSS. Complete the device challenge before App Server initialization. |
| Wire | [Frames](remote_wire.py). Fresh stream and sequence per connection. Split UTF-8 bytes, keep one sequence per RPC and reassemble bounded fragments. Ignore duplicates and stale streams. Transport acknowledgements never complete RPCs. |
| Routing | [Remote client](remote_client.py), [RPC whitelist](codex_rpc.py), [delivery](direct_delivery.py). Use `turn/steer` with the expected turn while busy and `turn/start` when idle. Leave approvals to Desktop. No resume, automatic queue fallback or global input. |

The format was checked against the public
[controller](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/controller.rs),
[protocol](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/protocol.rs),
[transport](https://github.com/Typiqally/rcodex/blob/8d839ae673e0c8d895e334adbf786ead0325c24d/src/transport.rs)
and [Codex host](https://github.com/openai/codex/blob/rust-v0.180.0-alpha.5.1/codex-rs/app-server-transport/src/transport/remote_control/protocol.rs)
sources. See the [MIT notice](NOTICE-remote.txt). No external controller is
installed, invoked or bundled.

```bash
python3 -B -m unittest discover -s tools/windows_intent -p 'test_remote*.py' -v
```

The integration suites use `aiohttp`, `cryptography` and `websockets`.
Check for skipped tests. Synthetic services bind only to loopback. Tests never
touch real browser sign-in, Keychain items, Secure Enclave keys, user threads
or the running Windows receiver. A live service test needs an authorized client,
the player's authorization and a separate real press.
