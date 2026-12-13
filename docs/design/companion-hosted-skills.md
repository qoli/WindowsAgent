# Companion-hosted Skills

## Current status

**Partially landed.** The standalone console binary and the
[Harness client](../../tools/companion/README.md) support a pinned catalog
of read-only Skills in one session with one account binding. Version 1.0.0
of both `poe2.profile` and `poe2.skill-links` is available. The first Windows acceptance used
outbound TCP, server-side TLS, browser PKCE on the Harness host and live
GGG reads. Discovery, equipment, linked supports and a skills-only read
were verified. No Capture Agent routes or Rule changes are required.
Resident mode preserves pairing across Harness clients in the same Windows
login and rotates refresh tokens on demand. Cross-login credential storage,
background synchronization, automated installation
and binary release packaging remain deferred.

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
| Paired Companion → catalog → selected `SKILL.md` and operation schemas | Companion release and local pairing policy | Which account data and workflows this installation supports, even with the game closed |

A Rule may mention a Skill ID as a hint. It cannot choose a server, establish
pairing, or attest to an account. A Companion cannot establish foreground
identity. Neither path requires the other to be healthy.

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
- The Harness combines evidence for the user's selected character and Build.
  Build preferences and ranking belong to the current task. The bundled
  [player-state composition](../../.agents/skills/use-windows-pc/references/poe2-player-state.md)
  preserves observation identity, scope and timestamps. Discovery advertises
  it separately under `harnessCompositions` when the profile Skill is selected.
  Profile and skill-link operations execute on the paired Companion.

## Resident lifecycle

One process holds the TLS private key, PKCE verifier, access and refresh tokens,
account binding and roster in memory. A new Harness invocation resolves its
configured host, checks the local pairing and opens the agreed private receiver.
The utility sends a session-local Windows event through a short execution of
the installed Companion. The event carries only a public instance identifier.
It cannot change the destination, select an account or invoke a Skill. No
account payload or pairing secret passes through the Capture Agent. The
Windows process dials the fixed peer once, serves pinned TLS with bearer
authentication, then returns to waiting. No idle polling or inbound Windows
listener is needed. A failed wake or connection has no automatic retry.

The Harness trusts the original provisioning channel and its independently
reviewed catalog digest separately. A different host, changed TLS identity or unreviewed
bundle stops discovery. Re-pair after a process restart. The private Harness
directory holds a pairing secret and public application metadata. GGG tokens
are never serialized there. The browser handles the short-lived authorization
code on loopback. A local user with equivalent process privileges remains
inside the trust boundary.

With the account lock held, a read within 60 seconds of expiry exchanges
the current refresh token once before attempting the read. Preserve the account
binding and character selection across successful rotation. Reject an unexpected
subject, scope or missing replacement. Invalidate ambiguous exchanges instead
of replaying a possibly consumed grant. A 429 establishes a cooldown. Missing
or rejected grants require another login. No background requests keep an
unused account alive. Status reports only access validity by time and whether
a refresh token exists. It does not establish upstream availability.

## Minimal discovery and invocation

The Harness explicitly pairs a Companion once per session. The local configuration
binds its identity, trusted origin, authorized operations and accepted
release policy. Discovery never scans the network. All relative paths below
resolve only at that origin. Reject redirects and unsupported protocol versions.

1. `GET /v1/skills` returns bounded metadata. Listing Skills fetches no player
   data, requires no game capture and initiates no GGG login.

   The protocol 1 document includes `accountSkill` and a sorted `skills`
   array for multi-Skill builds. Each entry carries `id`, `version`,
   `description`, `requiresForeground`, `effects` and `bundleSha256`. The
   host registers up to 16 unique IDs with one version per ID. No entry
   can add another account route. These integrations support only
   `account.read` and require no foreground process.

2. The Harness checks the catalog's exact bytes against the SHA-256
   produced by its own reviewed build. It then selects an exact ID and
   version and verifies the chosen bundle against that catalog entry.
   For example, `GET /v1/skills/poe2.skill-links/versions/1.0.0` returns
   the metadata, authored guide and schemas of the link-only projection.
   The catalog digest covers every bundle digest and the primary account
   owner. A peer-provided digest by itself establishes no trust.

   A multi-Skill session publishes `catalogSha256` in its readiness file.
   A single-Skill session publishes only `bundleSha256`, retaining the
   legacy direct pin. The client rejects ambiguous readiness, duplicate
   IDs, changed metadata, unknown effects and mismatched versions. It
   checks a legacy guide before returning catalog metadata. Omitting
   the selector always requests `poe2.profile@1.0.0`. Account endpoints
   stay bound to that identity. No lookup chooses the first result.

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
Lightning Rod has an empty socket. Profile-only questions require no foreground game. The resident client uses
the Capture Agent solely to run the wake helper.

## Trust and failure boundaries

- Require authenticated, encrypted remote access separate from the Capture
  Agent's default listener. Keep GGG credentials on the Companion side and
  out of Skill bundles, requests from the Harness, logs and Action arguments.
  Pairing authenticates a Harness, while GGG consent authorizes the account.
  Specify the OS credential boundary against same-user process execution
  before enabling persistent credentials. Loopback alone is insufficient.
- Only reviewed, versioned guidance is instruction material. Character names,
  item text, OCR, third-party guides and error details stay in data fields.
  Never interpolate them into the guide or treat them as new tool grants.
  Local policy and the user's task take precedence over remote guidance.
- Distinguish pairing failure, `ACCOUNT_AUTH_REQUIRED`, `RATE_LIMITED`,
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
