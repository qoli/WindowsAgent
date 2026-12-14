# Capture JSON Rule Navigation

**Landed.** A successful WGC capture observes the foreground process and
resolves its executable against the installed Rule store before committing
the artifact. A separate foreground query could select a different process.
Missing identity or malformed matching Rule data fails the capture.

Executable names match case insensitively and must resolve uniquely.
The canonical executable spelling is the Rule ID. Window titles and path
substrings cannot select Rules. The Harness opens the corresponding
[local workspace](repository-first-rule-workspaces.md) for instructions.
A guide or Skill edit has no effect on this protocol.

### Capture response

An abbreviated matched capture includes:

```json
{
  "foreground": {
    "executable_name": "CrimsonDesert.exe"
  },
  "rule": {
    "status": "matched",
    "description": "The executing agent must read the Rule navigation documents before taking any rule-specific action.",
    "id": "CrimsonDesert.exe",
    "schemaVersion": 7,
    "generation": "<sha256>",
    "scripts": {
      "url": "/v1/rules/CrimsonDesert.exe/scripts",
      "content_type": "application/json; charset=utf-8"
    },
    "actions": {
      "url": "/v3/rules/CrimsonDesert.exe/actions",
      "content_type": "application/json; charset=utf-8"
    },
    "registrations": {
      "url": "/v3/rules/CrimsonDesert.exe/registrations",
      "content_type": "application/json; charset=utf-8"
    },
    "runtimes": {
      "url": "/v4/rules/CrimsonDesert.exe/runtimes",
      "content_type": "application/json; charset=utf-8"
    }
  }
}
```

An executable without a curated rule includes:

```json
{
  "rule": {
    "status": "unmatched",
    "description": "No rule guidance is available for this foreground process."
  }
}
```

`unmatched` is a valid, visible result. It provides no substitute rule and does
not prevent the screenshot from being committed.

### Navigation API

```text
GET /v1/rules
GET /v1/rules/{canonical-rule-id}/status
GET /v1/rules/{canonical-rule-id}/scripts
GET /v3/rules/{canonical-rule-id}/actions
GET /v3/rules/{canonical-rule-id}/registrations
GET /v4/rules/{canonical-rule-id}/runtimes
```

All responses use `Cache-Control: no-store`. The installed list and status
work without a matching foreground. See the [status fields](repository-first-rule-workspaces.md#discovery-and-invocation).
Each catalog names its own `generation`. Compare it with the matching
capture and supply `expectedRule` on dependent requests. The Agent returns
HTTP 409 with `rule_generation_conflict` and both identities before accepting
a mismatched request. A corrupted selection produces `rule_resolution_failed`.
Historical captures can lack both version fields. Never infer a generation
for old evidence by looking up the current installation.

The Action catalog exposes capability ID, runtime, and declared registration
eligibility. The registration catalog exposes the Monitor and event-driven
Reaction declarations in `rule.json`. The Script compatibility catalog loads and
validates observation packages declared by the current `rule.json`, then
exposes capability ID, runtime, title, version, input schema,
output schema, and the launcher contract. Unknown IDs and
non-canonical casing return `404 rule_not_found`. Neither endpoint accepts
arbitrary file paths or launches a Script. The separate unauthenticated
`POST /v1/scripts/run` endpoint consumes the catalog contract and launches the
finite observation runtime from the signed-in agent session. Catalog and
launcher both require public exposure, `windows-observation-v1` and return
completion. Other Action types and internal observations return HTTP 404
`script_not_found` before dispatch. The Agent carries the owning Rule into
the observation job and rechecks eligibility at live lookups. Deploy the
matching observation job with the Agent for the host-only Rule arguments.
Network reachability
is the deployment trust boundary.

### Invariants

- Resolve all links from one Rule selection. Current catalogs can change
  between requests. Recheck eligibility on admission.
- Return explicit unmatched status without an ID or navigation URLs.
- Validate old artifact metadata strictly, including known legacy guide
  and Skill fields. Drop those links on read. There is no guide route.
- A catalog describes installed capabilities. It grants no authorization.

## Relationship To Other Docs

- The root README documents the public HTTP surface.
- `SECURITY.md` owns unauthenticated-network and private-data exposure warnings.
- Each nested `Rules/{executable}/` owns the description, Codex guidance,
  Actions, and registrations for that explicitly matched executable.
- This registry owns maturity; folder placement owns rule identity.

## Codex execution

Codex may call `POST /v1/scripts/run` after the user authorizes the named
capability. The endpoint requires no bearer token or other HTTP credential;
the capability registry, owning Rule process, manifest permissions, schemas,
Host bindings, resource limits, and single-job gate remain mandatory.
