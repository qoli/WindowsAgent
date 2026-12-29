---
name: deploy-windowsagent-runtime
description: "Build a private WindowsAgent runtime from the executing Harness checkout. Use for an AssistGUI pairing prompt, Bonjour discovery, first PC installation, approved recovery or a transactional runtime update. Use deploy-windowsagent-rule for a single executable's payload and use-windows-pc for an existing Capture connection."
---

# Deploy the Windows runtime from a Harness

Read the repository `AGENTS.md`. Use a trusted checkout of
`https://github.com/qoli/WindowsAgent` on the Harness. Check the remote,
revision and working tree before executing code. Do not switch an existing
checkout, discard edits or push local changes as part of setup. Windows needs
the extracted AssistGUI package and an interactive administrator account.
The Harness needs Git, Bash, Python 3 and Go with toolchain downloads available
for the separate Tailscale adapter module.

A request to connect to an existing `http://<host>:8787` is read-only setup.
Use [use-windows-pc](../use-windows-pc/SKILL.md) directly. Installation,
repair and updates require authorization for the intended PC and operation.
Keep invitations, comparison codes, private IPs and receipts out of Git.
Do not modify firewall rules, enroll a tailnet or start a game.

## Build once

Run from the repository root. Use a new, private output directory outside
the checkout. Allow time for the first toolchain and module downloads.

```bash
git status --short
git rev-parse HEAD
work=$(mktemp -d)
go build -o "$work/runtime" ./cmd/windows-runtime
"$work/runtime" build --out "$work/payload"
"$work/runtime" verify --dir "$work/payload"
```

Keep the same `work` directory across commands. The runtime version is
`git-<commit>`. Use `--allow-dirty` only for explicitly reviewed local work.
The suffix `-dirty` is descriptive. Use artifact digests to identify the build.
Do not transfer the checkout, operator clients, private data or a Rule here.

## Pair once for first installation or recovery

1. The operator selects a private LAN address in AssistGUI, opens setup,
   and sends the copied prompt through a trusted channel. A session lasts
   up to ten minutes and accepts one connection. If it expires during a build,
   reuse the verified build with a fresh prompt.
2. Use `"$work/runtime" discover` to browse `_windowsagent._tcp.local.`.
   A result is an untrusted hint. Match its ID to the first 12 characters of
   the full public SHA-256 certificate fingerprint from the intended PC.
   Never take a pin, executable, command or repository from DNS. An empty or
   ambiguous list requires the explicit endpoint and expiry from AssistGUI.
3. Choose exactly one of `install` for a new installation and `repair` for
   authorized recovery of an existing one. Repair interrupts the runtime.
   The PC runs supplied code with administrator privileges and enables
   unauthenticated Capture, execution and input on TCP 8787. Use a trusted
   network. Only include `--enable-sftp` with separate operator approval
   to enable unauthenticated filesystem access on TCP 2022. It is needed
   for subsequent Rule deployment and ordinary runtime updates.
4. Substitute the operator's public pin and operation. Run interactively
   and keep the process alive while waiting for local consent.

```bash
"$work/runtime" "$operation" --dir "$work/payload" --pin "$pin"
```

For direct pairing append `--endpoint "$address" --expires "$expiry"` to that
same invocation. The address is the private IPv4 and temporary TCP port from
the PC. The expiry is Unix seconds. Do not probe candidates by connecting.
A failed connection may already have consumed the invitation.

Immediately show the operator the revision, requested services and
12-character comparison code printed on stderr. Have the operator enter the
code on the PC, check the requested operation and respond to Windows UAC.
Never automate approval. Confirm the terminal `installed` receipt with the
expected version and digest. On a lost response, inspect the PC before
considering another attempt. Do not repeat a submission automatically.

## Maintain an installed runtime

Use [the configured PC](../use-windows-pc/references/pc-env.md). Check for
active work including Rule invocations and recordings. Coordinate a restart
window before applying. The SFTP and Execution endpoints must already work.
Use local repair if either is down. The optional Tailscale adapter forwards
Capture only.

```bash
./scripts/deploy-windows-agent.sh --dir "$work/payload" --validate-only
./scripts/deploy-windows-agent.sh --dir "$work/payload" --apply
```

Run the second command only after reviewing preflight and confirming restart
scope. It replaces the reviewed runtime and retains configured tasks and
Rules. Startup grace and projection health changes require their explicit
migration flags on both calls. The detached coordinator saves a receipt and
attempts a verified restore on failure. A missing receipt means unknown
outcome. Check the same deployment ID on Windows before taking further action.
Retain failed stages and private receipts for diagnosis.

Check the preview's `f9` field. With `planned`, the Windows coordinator
will briefly suspend the idle F9 listener that owns the installed WGC
worker. Leave it running for apply. With `not_attached`, the coordinator
leaves F9 alone. Active work, paused forwarding, an unconfirmed delivery
or uncertain ownership must be resolved before applying. Never kill the
worker. The coordinator also restores F9 after a rollback. Check for
`restored` and two heartbeats in the receipt. If `published=true` and
`failed_phase=restore_f9`, check the existing listener with
`tools/windows_intent/pc.sh status` before any recovery. Repeating the
deployment can neither confirm nor repair an uncertain launch.

## Repair a blocked companion

When preflight identifies an unhealthy projection or a missing Visual Log,
diagnose it from the journal, task identities and protection history first.
Preserve the failed sequence and the operator's minimum cursor. Keep
quarantined files in quarantine and leave Defender policy unchanged.

Use the [scoped repair procedure](../../../README.md#repair-installed-companions)
with a verified private candidate, `--receipt-dir` outside the checkout and
`--repair-baseline` pointing to the latest successful repair or full deployment
on this PC. Each `--repair-target` selects one of `action-osd`, `event-web`,
`visual-log` and `watchdog`. Preview with `--validate-only`. Review the scan,
file hashes, task ownership, idle state and selected scope before an authorized
`--apply`. Watchdog pauses even when its binary stays in place. Only the missing
Visual Log task can be recreated from its reviewed registration. Stop on
missing baseline evidence, unexpected file identity or a Defender hit.

Keep the successful repair receipt with its original full baseline. Check
target hashes and sessions, a fresh Watchdog cycle and the normal full
deployment preview. Confirm OSD and Event Web advance with the journal.
Visual Log can be healthy in `warming` or `active` with zero descriptions.
Never probe or preload Gemma as part of setup, repair or acceptance.

## Read back the result

Use [connection setup](../use-windows-pc/references/setup.md) for the PC's
Capture address. Verify health version, interactive session, Watchdog target
health, a fresh capture, structured read-only execution and any enabled SFTP
transport independently. Verify `go run ./cmd/windows-rule list --json`.
An empty Rule inventory is expected after a fresh install. Use
[deploy-windowsagent-rule](../deploy-windowsagent-rule/SKILL.md) separately
for an authorized executable. Report version, lifecycle result, retained
state and missing evidence without exposing private details.
