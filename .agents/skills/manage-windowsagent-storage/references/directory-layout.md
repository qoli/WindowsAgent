# Harness directory layout

For new stores use `${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/`.
Require an absolute base outside the checkout. Reject unsafe links and
traversal. Create only needed directories, owner-only (0700 on POSIX),
with private files (0600). Use existing credential services where applicable.

| Owner relative to root | Source of identity |
| --- | --- |
| `Core/` | Shared Harness infrastructure |
| `Rules/<Executable.exe>/` | Exact executable workspace under `Rules/` |
| `Apps/<app>/` | Directory under `apps/` |
| `Tools/<tool>/` | Directory under `tools/`, replacing underscores with hyphens |

A Skill, character, run or conversation does not define a new owner.
Under each owner choose one category before adding any subdirectories.

| Category | Contents | Lifetime |
| --- | --- | --- |
| config | Preferences, settings, private configuration | Preserve |
| data | User records, domain history and saved snapshots | Preserve |
| state | Checkpoints, reservations and coordination | Respect recovery, locks and expiry |
| cache | Reproducible derived results | Rebuildable once unused |
| logs | Diagnostics | Apply component retention |
| tmp | Private task work | Review when the task ends |

Keep files below categories. A journal required for recovery belongs with
state or durable data even when its filename ends in .log.

For example, a new shared price history would belong under
`Rules/PathOfExileSteam.exe/data/price-history/`. App display preferences
would belong under `Apps/poe2-price/config/`. Today's price database still
uses `~/.local/state/poe2-price/`. Existing readers must continue using it.
New standalone tools must not copy credentials from an existing provider.
