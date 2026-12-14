# Shared PoE2 Harness tools

Choose a [local Skill](../AGENTS.md#local-skills) before invoking a command.
Use Bash and Python 3.10+ from this checkout. Pass one JSON request on stdin
and read stdout only on success. Preserve errors on stderr. Keep credentials,
captures and reports outside the checkout. The launcher and helpers stay
on the Harness host.

## Read player state

`harness.sh player-state` runs offline with the standard library.
[Player profile](../Skills/poe2-player-profile/SKILL.md) owns the report.
An explicit build also selects [build progress](../Skills/poe2-build-progress/SKILL.md),
which uses [skill links](../Skills/poe2-skill-links/SKILL.md).

## Find a Build

`harness.sh build-search` belongs to [build search](../Skills/poe2-build-search/SKILL.md).
The Harness reads public sources. The command plans searches, compares
supplied evidence and manages an explicitly configured private collection.
It uses the standard library and needs no PC or account.

## Take a snapshot

`harness.sh snapshot` and `harness.sh currency` belong to the
[snapshot Skill](../Skills/poe2-snapshot/SKILL.md). Both use Pillow and
the configured PC. Only the full snapshot uses input and the clipboard.

## Review a stash page

`harness.sh cleanup` belongs to the [cleanup Skill](../Skills/poe2-stash-cleanup/SKILL.md).
Both modes move the pointer and overwrite the clipboard. Withdrawal also
requires a complete review and explicit approval of the exact selection.

## Shared dependencies

- [harness.sh](harness.sh) chooses fixed entry points. Only live commands
  load the [PC configuration](../../../.agents/skills/use-windows-pc/references/pc-env.md).
- [poe2_offline.py](poe2_offline.py) connects the offline steps behind the
  existing player-state request. A profile alone loads no planner.
- [poe2_evidence.py](poe2_evidence.py) validates bounded JSON, fields and
  timestamps. Callers supply their own freshness limits.
- [poe2_rule.py](poe2_rule.py) verifies Rule identity and generation.
- [poe2_stream.py](poe2_stream.py) checks stream identity, event order,
  cancellation and terminal consistency for the supported live commands.

Keep workflow-specific scripts, policy, examples and templates beside
their owning SKILL.md. Use the public Action contract for Windows execution.
