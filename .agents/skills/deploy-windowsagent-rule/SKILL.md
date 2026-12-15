---
name: deploy-windowsagent-rule
description: "Compare, publish, verify, reconcile or roll back one executable's WindowsAgent runtime payload from a trusted checkout. Use for Rule deployment and hot updates, including deciding whether a local change needs a PC update."
---

# Deploy one WindowsAgent Rule

Work at the repository root. Read the selected `Rules/<exe>/AGENTS.md` and
[PC connection instructions](../use-windows-pc/SKILL.md). Resolve the target
from the configured operator environment. Never persist host details here.
Deployment requires scope for this PC and executable. A request to inspect,
develop or use an Action alone does not grant it.

## Separate local changes from runtime changes

Use `go run ./cmd/windows-rule list --json` to compare workspaces and
installations or `status <exe> --json` for one executable. Both use only
the configured Capture HTTP origin. Active references can retain an older
generation after a hot update. Check them before a lifecycle change.

Guides, Skills, Tools, tests and `TASK.md` are Harness inputs. For changes
limited to these files, check the workspace locally and stop. To prove the
generation is unchanged offline, compare against a previously built candidate
with `diff "$exe" --base "$previous"`. Do not sync a checkout to Windows.

For a runtime change, run the owning Action checks in [Rules/AGENTS.md](../../../Rules/AGENTS.md).
Freeze a complete candidate in a private directory. Substitute the canonical
executable from the authorized workspace.

```bash
exe=PathOfExileSteam.exe
work=$(mktemp -d)
go run ./cmd/windows-rule check "$exe" --json
go run ./cmd/windows-rule build "$exe" --out "$work/candidate" --json
go run ./cmd/windows-rule diff "$exe" --candidate "$work/candidate" --plan "$work/plan.json" --json
```

Review scoped dirty files, provenance, added, changed and removed runtime
paths, transfer bytes, base generation and deployment ID. A no-op creates
no plan. Stop there. Keep the plan and candidate together until verification.
A missing installer, incompatible host, recording configuration change or
external model prerequisite needs [runtime maintenance](../maintain-windowsagent-runtime/SKILL.md)
under its own scope. See the [one-time upgrade](../../../README.md#upgrade-a-legacy-rule-store).

## First-time observation setup

During authorized runtime maintenance, when the installed Rule has neither
configuration and the reviewed diff adds exactly `Evidence/config.json` and
`VisualLog/config.json`, append `--observation-installer "$work/payload/windows-rule-install.exe"`
to the deploy command below. Use a verified Windows runtime build containing
the setup operation. The CLI verifies the staged installer digest and the
installer independently checks the exact diff before activation. This leaves
the staged executable with the plan. Verify the receipt, then configure the
two observation tasks with the same Rule ID as documented in the README.
Existing configuration replacements and removals still require separate
maintenance. Ordinary hot updates retain their compatibility checks.

## Publish and verify

```bash
go run ./cmd/windows-rule deploy "$exe" --candidate "$work/candidate" --plan "$work/plan.json" --json
go run ./cmd/windows-rule verify "$exe" --json
go run ./cmd/windows-rule history "$exe" --json
```

The CLI stages deltas over SFTP and follows one Windows Execution invocation.
Require a `VERIFIED` receipt, the reviewed generation, the new deployment ID
and live read-back. Retain invocation IDs. Ordinary activation leaves tasks
and processes running. Obtain a fresh matched capture, refresh catalogs and
exercise only an authorized changed path. Report foreground or domain
acceptance as pending when unavailable.

If a response is lost, inspect `reconcile --transaction "$deployment" --json`
using the deployment ID from the plan. Do not replay an upload, input or
game operation. If the base changed, compare again and review a fresh plan.
For an authorized rollback choose a verified, retained receipt for the same
executable and run `rollback "$exe" --to "$deployment" --json`. Verify the new
activation and original generation. A failed game goal by itself does not
justify rolling back a deployment.
