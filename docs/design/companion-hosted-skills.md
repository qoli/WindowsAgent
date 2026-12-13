# Companion-hosted Skills

## Current status

**Landed.** The optional release artifact runs under an interactive Scheduled
Task managed by Watchdog. A client configured for the same trusted Windows PC
can discover and select `poe2.profile@1.0.0`, `poe2.skill-links@1.0.0`
and `poe2.market@1.0.0`.
GGG authorization, roster references and refresh state live in memory.
Cross-login credential storage and background synchronization remain deferred.
See the [operator guide](../../tools/companion/README.md).

## Decision

An optional Companion process publishes a small catalog of tasks it can help
with. A Harness selects a relevant Skill, reads its operating guide and calls
typed operations on that Companion. The Harness keeps control of the task.
The guide travels with the implementation so a new game workflow can ship
without rewriting each Harness integration.

Discovery has two independent starting points.

| Starting point | Authority | What it establishes |
| --- | --- | --- |
| Fresh capture → matched Rule → `AGENTS.md` and Action catalog | [Foreground Rule navigation](capture-json-rule-navigation.md) | Which game is in the foreground and which operations are available there |
| Installed Companion → catalog → selected `SKILL.md` and operation schemas | Reviewed client and release catalog | Which account data and workflows this installation supports, even with the game closed |

A Rule may mention a Skill ID as a hint. It cannot choose a server, change
the configured PC, or attest to an account. A Companion cannot establish foreground
identity. Account discovery does not depend on the matched Rule.

## Ownership

- The local Harness integration owns trusted connections, task matching,
  version checks, consent and tool dispatch. It loads relevant instructions
  into the current task only. No global Skill installation is required.
- The Companion owns the guide, operation implementations and schemas,
  session authorization and rate-limit cooldown. Reads always fetch upstream.
  A guide explains when to call, what to inspect, when to stop and how to
  present uncertainty. It cannot add permissions or supply executable code.
- The PoE2 Rule owns all foreground-bound scanning and input. Its live
  catalog and Action contracts determine eligibility, side effects and
  completion. The Companion gets no desktop-control channel.
- The [local PoE2 Harness tools](../../tools/poe2/README.md) combine evidence
  for the selected character and Build, preserving observation identity,
  scope and timestamps. They depend on the portable PC client. The client
  has no dependency on game modules, layouts or builds. Discovery reports
  only capabilities served by the Companion.

## Resident lifecycle

Enablement installs one limited, triggerless task for the signed-in account.
The target has no dependency on Event Stream, Capture or a foreground Rule.
Watchdog checks the exact process and loopback health. That probe establishes
TLS over the same user and session pipe and validates the catalog bytes.
It never checks GGG. Disabling the service removes the target and task,
retaining the TLS identity. A service restart restores discovery and clears
the in-memory grant. No startup hook attempts sign-in.

The Harness connects to the configured PC and requests
`GET /v1/companion` with `Connection: Upgrade` and
`Upgrade: windowsagent-companion/1`. The Agent accepts a bodyless exact
request from loopback, private LAN or shared address space. The destination
is fixed to that installation's local pipe. Each upgrade carries a single
TLS 1.3 connection. The outer exchange contains no account data. The
Agent reads only the installed public certificate and forwards encrypted
bytes. A port, host, pipe name, command or Skill cannot be supplied in the
upgrade. The Agent must be reachable for remote use.

On first use the client trusts the operator's configured network, compares
the advertised certificate digest to the actual TLS leaf and verifies the
reviewed catalog. It then remembers only the public certificate fingerprint
per origin. Certificate loss, replacement or expiry requires operator review.
The installer creates an identity once. Neither side silently rotates or
overwrites an existing identity. A local user with equivalent process
privileges remains inside the trust boundary.

With the account lock held, a read within 60 seconds of expiry exchanges
the current refresh token once before attempting the read. Preserve the account
binding and character selection across successful rotation. Reject an unexpected
subject, scope or missing replacement. Invalidate ambiguous exchanges instead
of replaying a possibly consumed grant. A 429 establishes a cooldown. Missing
or rejected grants require another login. No background requests keep an
unused account alive. Status reports only access validity by time and whether
a refresh token exists. It does not establish upstream availability.

## Minimal discovery and invocation

The client contacts only the configured PC. Paths below are inside TLS.
Discovery rejects redirects and unsupported protocol versions.

1. `GET /v1/skills` returns bounded metadata. Listing Skills fetches no player
   data, requires no game capture and initiates no GGG login.

   The protocol 1 document includes `accountSkill` and a sorted `skills`
   array for multi-Skill builds. Each entry carries `id`, `version`,
   `description`, `requiresForeground`, `effects` and `bundleSha256`. The
   host registers up to 16 unique IDs with one version per ID. No entry
   can add another account route. Each Skill declares exactly one effect,
   `account.read` or `public.read`, and requires no foreground process.
   Only an `account.read` Skill may own the session account endpoints.

2. The Harness checks the catalog's exact bytes against the SHA-256
   produced by its own reviewed build. It then selects an exact ID and
   version and verifies the chosen bundle against that catalog entry.
   For example, `GET /v1/skills/poe2.skill-links/versions/1.0.0` returns
   the metadata, authored guide and schemas of the link-only projection.
   The catalog digest covers every bundle digest and the primary account
   owner. A peer-provided digest by itself establishes no trust.

   The reviewed client rejects duplicate IDs, changed metadata, unknown
   effects and mismatched versions. Omitting the selector resolves the
   exact version of the verified catalog's `accountSkill`. Account endpoints
   stay bound to that identity. No lookup chooses the first result. The
   client separately checks the account owner, consent endpoint and scope
   against the reviewed release pin before displaying a login URL.

3. `POST /v1/skills/poe2.profile/versions/1.0.0/operations/get-profile`
   accepts a schema-checked request. The Companion checks caller permission,
   account binding and version again. The response carries request identity,
   Skill version and typed evidence. Unknown routes return
   `SKILL_VERSION_OR_OPERATION_UNAVAILABLE`. Rediscover before making a new decision.
   Never replay an operation automatically against a different release.

   Example request after selecting an opaque character reference from
   `list-characters` on the same account binding.

   ```json
   {
     "characterRef": "example-character",
     "sections": ["skills"]
   }
   ```

   Synthetic response with insufficient evidence for a support recommendation.

   ```json
   {
     "requestId": "example-request",
     "skillId": "poe2.profile",
     "version": "1.0.0",
     "result": {
       "accountBinding": "example-binding",
       "realm": "poe2",
       "source": "ggg.character",
       "fetchedAt": "2026-01-01T00:00:00Z",
       "character": {
         "characterRef": "example-character",
         "name": "Example",
         "class": "Ranger",
         "league": "Example",
         "level": 10
       },
       "sections": {
         "skills": {
           "coverage": "returned",
           "items": [{"typeLine": "Lightning Rod", "socketedItems": null}]
         }
       }
     }
   }
   ```

   A successful fetch only dates the API read. Unknown links remain unknown.
   An explicit empty list records zero returned children. A failed fetch
   returns a structured error with request ID and stable code. It cannot
   use cached data. Character references expire with the account binding.

## Operating guide

The [profile guide](../../internal/poe2profile/SKILL.md) covers equipment
and Build questions. The [skill-link guide](../../internal/poe2profile/skilllinks/SKILL.md)
uses `list-characters` and `get-skill-links` for the smaller projection.
The two operations share roster identity, authorization, refresh and
cooldown across Skills. Each character read fetches upstream once.
An identity mismatch invalidates the reference in both Skills. The example above lacks link evidence. It cannot establish that
Lightning Rod has an empty socket. Profile-only questions require no foreground game. The Agent supplies the fixed transport upgrade.

The [market guide](../../internal/poe2market/SKILL.md) covers public
catalogs and one bounded search on the PoE2 trade site. This provider owns
an independent HTTP client, fixed host, operation lock and rate-limit
windows. It receives no account session, credentials or browser state.
One search makes a single query and fetches up to ten top listings in one
batch when hits exist. The projection retains rank, price, gold fee, item
properties and modifiers. Missing rows are explicit. Seller identity,
interaction tokens, arbitrary request payloads and trading actions are
outside this contract. A Harness chooses the league and compares evidence
to separately authorized character or stash observations.

## Trust and failure boundaries

- All clients able to reach the trusted LAN endpoint can use the same
  authorized read-only account. Limit network reachability accordingly.
  GGG consent uses PKCE. Keep credentials and responses out of Agent
  operations, logs and the event journal. The browser callback stays on
  the client loopback interface. The authorization code travels only inside
  the pinned TLS connection to Companion.
- Only reviewed, versioned guidance is instruction material. Character names,
  item text, OCR, third-party guides and error details stay in data fields.
  Never interpolate them into the guide or treat them as new tool grants.
  Local policy and the user's task take precedence over remote guidance.
- Distinguish installation identity failure, `ACCOUNT_AUTH_REQUIRED`, `RATE_LIMITED`,
  transport failure and partial domain evidence. Report retry timing when
  supplied. No implicit website scraping, alternate accounts or UI scans.
  An independent Rule task remains available when the Companion is offline.

## First acceptance slice

Use a fixture Companion and a Harness with only the generic discovery client.
Verify that it can select the guide from a natural-language question, fetch
only the required section and explain missing links without a game session.
Repeat with verified empty links and a user-supplied gem. Verify no unnecessary
stash scan, no input and no account data in discovery. Reject modified bundles,
version changes, mismatched characters and instruction-like item names.
Record which guide version, operations and evidence supported the answer.

Future acceptance should measure game-to-API delay and exercise credential
isolation before persisting credentials across logins. A profile read cannot
establish what is on screen or which character is currently controlled.
