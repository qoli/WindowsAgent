# AssistGUI and Harness deployment

**Partially landed.** The public bootstrap is independent of runtime builds.
Track signed-in Windows acceptance separately from protocol and packaging tests.
See [Rule workspaces](repository-first-rule-workspaces.md).

## Ownership

| Owner | Responsibility |
| --- | --- |
| Operator | Select a trusted network interface, authorize a single setup or recovery locally, control access and stop the PC runtime. |
| AssistGUI | Discover addresses even on a bare PC, copy a checkout prompt, open a temporary paired connection, report local state and retain local recovery controls. |
| Harness | Obtain a trusted Git checkout, review its revision, build the runtime, submit the selected operation, check the outcome and maintain the installation. |
| Windows | Validate the transferred inventory and run the local installer, Scheduled Tasks, Watchdog, rollback and readiness checks in the interactive session. |

Keep three independent identities. The GitHub tag versions the bootstrap.
The runtime catalog records the checkout revision and SHA-256 of every
installed executable. A Rule generation covers just one executable's
runtime payload. A new Action, Skill or runtime build needs no GUI release.

## Delivery

A tag publishes exactly `windows-assist-gui.zip` and `SHA256SUMS` for that
archive. The root of the ZIP contains the complete WinUI 3 framework-dependent
publish output, including the generated PRI, and the sibling Go backend.
Use the official .NET Desktop 8 and Windows App SDK prerequisite UX. Extract
the archive as a unit. Neither setup nor recovery retrieves code from a
Release. The private installed `windowsagent-release.json` remains readable
for older installations. Only runtime EXEs enter a new local inventory.

The copied prompt names the public repository, a numeric host and, only
while pairing, the temporary endpoint and public certificate fingerprint.
The Harness reads the checkout instructions. It owns the private PC
configuration, build toolchain, application Skills, working profiles and
credentials. An existing healthy runtime needs no setup session.

## Bonjour discovery

The operator opts in by opening setup on one RFC 1918 IPv4 address. Advertise
`WindowsAgent-<id>._windowsagent._tcp.local.` on that interface for at most ten
minutes. The ID is the first twelve hex digits of the temporary certificate
fingerprint. The SRV target uses an ephemeral label with an A record. TXT
carries only `v=1` and the Unix expiry. Never publish user or machine names,
the full pin, comparison code, remote paths or Capture metadata.

The Harness runs `windows-runtime discover` for bounded
[DNS-SD browsing](https://www.rfc-editor.org/rfc/rfc6763.html) over
[multicast DNS](https://www.rfc-editor.org/rfc/rfc6762.html#section-6.7).
A matching reply must resolve to the same private source address on the same
subnet. Require one candidate matching the independently copied pin. Pairing
then verifies the full SHA-256 fingerprint and IP in the TLS handshake.
Ignore any peer-supplied location, credentials or instructions. Explicit
`--endpoint` and `--expires` from the GUI support networks that block
multicast. Never fall back to an unauthenticated connection.

Stop announcing and send TTL-zero records on first connection, cancellation
or expiry. Closing the frontend pipe cancels pending consent. Cached hints
can outlive a listener and convey no authorization. No Bonjour installation,
permanent browser, firewall rule or runtime discovery endpoint is required.

## First connection and recovery

1. Choose one local private IPv4 interface and open a single session.
   Before installation the LAN inventory comes from the OS. Installed
   Capture endpoints and optional Tailscale addresses are separate facts.
2. Build the selected revision on the Harness. Connect to the selected
   ephemeral TCP port with TLS 1.3 and the exact SHA-256 certificate pin
   supplied by the PC. No proxy, discovery scan or unpinned retry is used.
3. Offer one bounded runtime catalog for install or recovery. Both peers
   derive a comparison code from the TLS session and offer. The operator
   enters the Harness code on the PC, reviews the operation and confirms.
   The network peer cannot approve itself. Denial, expiry or closing the
   frontend before approval discards the session.
4. Transfer exactly the catalogued files in order with declared lengths.
   The receiver derives filenames from its supported runtime contract.
   Validate names, roles, PE subsystems, sizes and hashes. Reject extra data.
   Never send a script, archive, local path, Rule, credential or GUI update.
5. The local backend requests UAC for its own installation helper. Bind the
   helper to the approved offer digest and a locally generated staging ID.
   Recheck the candidate before mutation. Send a terminal receipt only after
   the installer finishes. A lost response is an unknown outcome. Inspect
   health and installed identity before any further submission.
6. Fresh installs initialize an empty `Rules/active.json`. Preserve existing
   versioned Rules and refuse a loose legacy tree until a coordinated migration.
   Verify runtime identity, fresh capture, read-only execution, and any
   explicitly enabled file transport from the Harness. Deploy a Rule separately
   using [the deployment workflow](../../.agents/skills/deploy-windowsagent-rule/SKILL.md).

Follow the [Harness deployment Skill](../../.agents/skills/deploy-windowsagent-runtime/SKILL.md)
for commands, verification and recovery. Use Windows Execution and SFTP for
ordinary runtime maintenance. Stop the
Watchdog and its configured targets only inside a reviewed transaction.
Keep the operator's local stop and recovery paths usable when Capture is
down. No bootstrap listener is required for normal operation.

## Trust boundary

Treat LAN peers, transferred paths, version labels and self-asserted hashes
as untrusted. The pin authenticates the PC to the Harness. The one-attempt
comparison binds local consent to a particular client, operation and payload.
Hashes detect corruption. They do not establish publisher identity. Review
the checkout before building. Trusting the sender includes trusting executable
code that will run with the installing user's privileges. The trusted local
account and its bootstrap files are in the trust boundary.

A peer can occupy the one-shot listener and cause setup to fail. Close it
and explicitly open a new session. Never fall back to an open upload port.
No arbitrary remote command, destination, privilege choice, permanent
credential, firewall change or Session 0 service is introduced. Pairing
protects only setup. The existing Capture HTTP listener and optional SFTP
service require a trusted network. Explicitly disclose administrator-level
access and the lack of network authentication before installation.
The installed ephemeral Tailscale adapter forwards Capture only. It does
not expose SFTP or substitute for the pairing transport.

## Acceptance

Test a fresh PC, cancellation and denial, expired sessions, wrong pin,
malformed or tampered inventory, failed UAC, interrupted transfer, rollback,
lost acknowledgement, repair with Capture down, and stop after recovery.
Check the signed-in session, Watchdog readiness, preserved Rules, independent
Harness read-back and absence of a remaining setup listener. Verify the
two public assets against the exact bootstrap build. Earlier release
acceptance applies only to the retired download-based setup path.
