# Companion Skill downloads

Companion is an optional, read-only HTTP file server. It reads the same
external Rules directory as Capture and works independently of the game
and the Capture process. The executing Harness owns Skill execution,
working profiles, dependencies and authorization.

**All reachable peers allowed by the LAN address filter can read published
files.** HTTP is unencrypted and unauthenticated. Keep port 8797 private.
Do not publish credentials, working state or private data inside a Skill.
A remote catalog or Capture digest cannot establish trust in code.

## Publish a folder

Create `Rules/Example.exe/Skills/example-analysis/SKILL.md` with this content.

```markdown
---
name: example-analysis
description: Interpret a supplied example report and identify missing fields.
---

Read the supplied report. List missing fields without inferring their values.
```

Add `"skills": ["Skills/example-analysis"]` to the existing v6 `rule.json`.
The name must match the folder. Add any public scripts, references and
assets under the same folder. Validate the reviewed tree locally.

```sh
go run ./cmd/windows-action-check --rules-dir Rules
go run ./cmd/windows-companion --rules-dir "$PWD/Rules" --catalog
```

The second command prints the offline catalog and deterministic package
SHA-256 values without starting a server. Retain the expected digest from
this review. Deploy the complete validated tree using the
[Rule deployment workflow](../../README.md#deploy-rules). A subsequent capture and the
next Companion request see the replacement without a process restart.
A helper-only change also changes the digest. Old strict Rule readers must
be upgraded before deploying a descriptor containing `skills`.

## Enable on Windows

Use a matching WindowsAgent release in the signed-in session with Watchdog
running. The default installation leaves the optional service disabled.
The following commands preview and apply the change.

```powershell
.\scripts\install-windows-companion.ps1 -Action Enable
.\scripts\install-windows-companion.ps1 -Action Enable -Apply
```

The installer registers a limited, triggerless interactive task, updates
Watchdog, and checks the process and both listeners. No firewall rule is
added. Disable with `-Action Disable -Apply`. The default is direct HTTP
on port 8797 with loopback-only readiness on port 8796. Both must bind.
Readiness does not validate individual packages. For an isolated test use
`-LoopbackSkillPort` and `-HealthPort` with distinct unused ports throughout
the test. The normal bundled client uses the default Skill port.

For a local checkout smoke test without Watchdog, run the following on
the development host. Use a separate terminal for the GET requests.

```sh
go run ./cmd/windows-companion --rules-dir "$PWD/Rules" --listen 127.0.0.1:8797
curl --fail http://127.0.0.1:8797/v1/skills
```

## Download from the Harness

Set up the [configured PC](../../.agents/skills/use-windows-pc/references/pc-env.md).
A matched capture advertises `rule.skills` without contacting Companion.
Use the service catalog for independent discovery. The PC configuration
selects the host. All entry and download paths are relative to Companion.

```sh
python3 tools/companion/client.py catalog
python3 tools/companion/client.py catalog --rule PathOfExileSteam.exe
```

After reviewing the source, set `reviewed_sha` to the expected ZIP SHA-256
from the **offline** catalog. Use the exact Rule and Skill names.

```sh
python3 tools/companion/client.py guide --rule PathOfExileSteam.exe \
  --skill poe2-player-profile --sha256 "$reviewed_sha"
python3 tools/companion/client.py download --rule PathOfExileSteam.exe \
  --skill poe2-player-profile --sha256 "$reviewed_sha"
```

The [bundled client](../../.agents/skills/use-windows-pc/references/companion.md)
provides the same commands through `scripts/companion.sh`. Download prints
the verified local folder. No script runs and nothing is installed globally.
If the revision changed, review the new source before selecting it. A
modified cache, invalid package or unavailable source stops the command.

## HTTP API

| GET path | Response |
| --- | --- |
| `/healthz` | Process status |
| `/v1/skills` | `{"rules":[{"id":"Example.exe","skills":[...]}]}`, omitting empty groups |
| `/v1/skills/{exe}` | Single Rule with `id` and `skills` |
| `/v1/skills/{exe}/{name}/SKILL.md` | Guide and YAML frontmatter |
| `/v1/skills/{exe}/{name}/{path}` | One exact file inside the published folder |
| `/v1/skills/{exe}/{name}.zip` | Standard Skill folder as a deterministic ZIP |

Each entry contains `name`, `description`, `entry`, `download` and `sha256`.
Use `If-Match: "<sha256>"` on the ZIP to reject drift. File responses
include `X-Skill-SHA256` for the entire package. See the
[design contract](../../docs/design/companion-hosted-skills.md) for limits
and failure behavior.

## Update only Companion

For an enabled service use the verified Windows GUI executable and its
reviewed SHA-256. A changed binary restarts only Companion. The updater
keeps a backup and attempts rollback on failure. Updating only the Skill
files does not require this operation.

```powershell
$update = @{
    Action = 'Update'
    CandidatePath = '.\release\windows-companion.exe'
    ExpectedSha256 = '<reviewed executable SHA-256>'
}
.\scripts\install-windows-companion.ps1 @update
.\scripts\install-windows-companion.ps1 @update -Apply
```

The transport change also requires updating Capture to remove forwarding
and recognize the new Rule field, plus updating the Harness client.
Old account, invocation and proxy routes are removed. No login or account
migration takes place. Existing private operator files are left untouched.

## Verify changes

```sh
go test ./internal/skillpackage ./internal/companion ./internal/rules ./internal/httpapi
python3 -m unittest discover -s tools/companion
```

The integration tests use an isolated local server and synthetic content.
With authorization for a Windows lifecycle test, run
`scripts/tests/verify-watchdog-startup.ps1 -BinaryDir .build -Companion`
in an interactive session to verify recovery and deliberate disablement.
