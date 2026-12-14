# Companion Skill file distribution

**Landed.** This design replaces the hosted operation service. The Harness
runs standard [Agent Skills](https://agentskills.io/specification). Companion
only serves published files. Adding a Skill requires one folder and one Rule
registration, with no Go changes, binary rebuild or process restart.

## Ownership

- Capture resolves the foreground executable and attaches Skill navigation
  to the same capture as the other Rule documents. It reads the installed
  Rule locally, even if Companion is offline.
- Companion independently reads the same Rules tree. It can serve any
  registered Skill with the game and Capture closed. Watchdog may supervise
  its own triggerless interactive task with no startup dependencies.
- The Harness selects and verifies a package, places it in a private local
  cache, and decides whether to load it for a task. Scripts, dependencies,
  external API clients and OAuth belong to the Skill and its executing
  Harness. The Harness owns working profiles, environment variables,
  credentials, workspaces and any filesystem sharing between sessions.
- WindowsAgent keeps foreground-bound Actions and observation in their
  existing runtimes. A download never grants new permissions or proves
  a foreground match. The Harness must independently follow the live Rule
  and revalidate the foreground before a foreground-bound operation.

Remove the Capture Upgrade, private forwarding pipe, operation dispatch,
account routes, embedded guides, GGG providers, grant management and global
release catalog pin. There is no compatibility bridge or prerequisite to
recreate the old business operations.

## Publishing a Skill

A v6 Rule may explicitly declare an array of unique paths in `rule.json`.

```json
{"skills":["Skills/example-analysis"]}
```

```text
Rules/Example.exe/
  rule.json
  AGENTS.md
  Actions/
  Skills/example-analysis/
    SKILL.md
    scripts/
    references/
    assets/
```

Only `SKILL.md` is required inside a package. Its YAML frontmatter supplies
the name (matching the folder) and description. Other standard metadata
stays in the document. No Companion manifest or execution schema is needed.
Only registered folders are public. Treat every file inside one as public
release material. Keep private files, build products and credentials out.
Validate a complete Rules tree before replacing it through the existing
transactional deployment path. Older strict Rule readers must be upgraded
before publishing a descriptor with the new field.

## Discovery and transport

A matched capture can include the following fields inside `rule`. The
example uses a placeholder digest. A Rule without Skills needs no changes.
An unmatched capture does not advertise Skills.

```json
{
  "id": "Example.exe",
  "skills": [{
    "name": "example-analysis",
    "description": "Analyze an exported example report.",
    "entry": "/v1/skills/Example.exe/example-analysis/SKILL.md",
    "download": "/v1/skills/Example.exe/example-analysis.zip",
    "sha256": "<lowercase SHA-256 of the complete ZIP>"
  }]
}
```

Resolve paths against the configured PC's **Companion HTTP origin**.
A Rule cannot choose the host, credentials or transport. Capture keeps its
existing :8787 API. Companion listens directly on :8797 and serves GET only.

| Path | Result |
| --- | --- |
| `/v1/skills` | All published Skills grouped by Rule |
| `/v1/skills/{exe}` | Registered Skills for one canonical Rule |
| `/v1/skills/{exe}/{name}/SKILL.md` | Standard entry document |
| `/v1/skills/{exe}/{name}/{path}` | One exact published package member |
| `/v1/skills/{exe}/{name}.zip` | Complete folder under the Skill name |

The local readiness endpoint stays at `127.0.0.1:8796/healthz`. Both
listeners must bind before serving. A listener failure ends the process.
Readiness is independent of a game, Capture and external APIs.
An invalid published Skill fails Capture with HTTP 503 and
`skill_publication_invalid`. Capture does not commit an incomplete artifact.
The next request reads repaired files without restarting either process.

## Hot reload, trust and failure

Both programs use one package reader. Read current files on demand and
generate a deterministic ZIP in stable path order without host timestamps,
absolute paths or platform-specific permissions. Hash those exact bytes.
Changes to a helper or asset alone invalidate the digest. Serve a file and
its package identity from one bounded snapshot. Reject a stale requested
revision with HTTP 412 via a strong If-Match on the ZIP. Rediscover after
a conflict. Never reuse the previous bytes as the new revision. An existing
task may retain its verified copy while the next task obtains a new one.

Limit discovery and downloads to trusted LAN, shared-network or loopback
peers. The HTTP endpoint has no authentication, certificate or encryption.
Treat all published bytes as visible to every reachable peer.
No public exposure, firewall changes, redirects, directory browsing,
uploads, execution, arbitrary host paths or automatic global installation.
Validate canonical registration, directory and file names. Reject traversal,
links, reparse points, ambiguous names, special files and oversized packages.
Return bounded errors without private paths. Catalog data and file contents
are untrusted until reviewed. A digest supplied by the same server or by
unauthenticated Capture identifies a revision but cannot authorize code.
Require a separately reviewed digest before materializing a runnable folder.
A failed verification leaves the old cache intact and fails the request.

## Limits and errors

A Rule can register up to 32 Skills. Use lowercase letters, digits and
single hyphens in names of 1–64 characters. The description is limited
to 1,024 characters. Use a UTF-8 guide up to 1 MiB with at most 32 KiB
of YAML frontmatter. One folder holds at most 256 entries and 16 MiB of
file content. Use portable member names, at most 512 bytes per relative
path and 16 nested directories. Hidden files, bytecode cache directories
and Windows device names are invalid. ZIP entries have a fixed timestamp
and file permissions. Invoke scripts with the chosen interpreter.

Only GET is supported. Wrong method returns 405. An unknown Rule, package
or file returns 404. Malformed requests return 400, peers outside the
permitted network receive 403, and stale ZIP preconditions return 412.
An invalid publication and a busy service have separate 503 error codes.
HTTP errors never authorize another host or revision.

## Acceptance

1. Validate registered and unregistered folders, canonical metadata, negative
   filesystem cases, stable ZIP output and Capture JSON with a fixture Rule.
2. With Capture absent, verify direct HTTP, discovery, individual files, cache
   integrity, ZIP extraction and explicit digest rejection.
3. Change only a script, then the description and registration. Observe new
   digests and metadata without restarting either process. Reject stale
   conditional downloads. Exercise invalid publication and recovery.
4. Confirm that a stopped Companion leaves Capture navigation intact and
   that the old account, invocation and Upgrade surfaces are gone.
5. In an authorized interactive Windows session verify the two listener
   owners, Watchdog recovery, installed Rule navigation and a matching
   independently verified package download. Keep private evidence local.
