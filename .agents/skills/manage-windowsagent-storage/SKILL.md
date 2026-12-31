---
name: manage-windowsagent-storage
description: Choose and audit private Harness directories for WindowsAgent Core, Rules, Apps and Tools. Use for persistent data, configuration, caches, logs, private task folders and storage migration or cleanup.
---

# WindowsAgent storage

Manage folder ownership and lifetime on the executing Harness. Components own
file formats, schemas and retention policies. Keep installed Windows paths,
user-selected deliverables and external applications' files under their own
contracts.

## Choose a location

1. Check the owning component's documentation, readers and writers for an
   authoritative location. Keep using it even if the audit flags it. Never
   introduce parallel writes, probe legacy paths as a fallback or create a
   second store to satisfy the target layout.
2. For new storage use the [directory layout](references/directory-layout.md).
   Choose the owner by who maintains the records and the category by what
   would happen if the records disappeared. Reuse the owner's path resolver.
   Document the relative path, writer, consumers and retention in the owning
   component. Avoid independent roots and per-Skill copies.
3. Use checkout `.scratch/<task>/` for permitted disposable work. Private
   inputs and outputs excluded by the repository contract belong outside the
   checkout. Use the owner's `tmp/<YYYYMMDD-HHMM>-<purpose>/` for private
   experiments and acceptance runs. Resuming a conversation does not make
   this durable data. Keep directories private and avoid name collisions.
4. At completion identify durable results, temporary work retained and why.
   Clean only disposable work created for this task when authorized. Review
   the [migration checklist](references/migration.md) before changing existing
   locations or removing historical data. An audit authorizes no changes.

## Audit the local Harness

From the repository root run

```sh
python3 -B .agents/skills/manage-windowsagent-storage/scripts/storage-audit.py
```

Use `--json` for structured output. Add `--details` locally to include
first-level folder sizes and the next level under legacy `poe2/`. These
overlap their parents. Detailed JSON includes the latest observed modification
time in Unix seconds, which does not establish last use. The report checks the target tree against
repository owner names, known legacy roots and checkout scratch. It reads
directory entries and metadata only. It skips symlinks. File sizes are logical
bytes per regular file entry, so hard links may count more than once. The
report is a live inventory, not an atomic snapshot. Detail rows are subsets
of root totals. A dated or test-like name is a review hint only.

Exit 0 includes layout warnings. Exit 1 indicates incomplete inspection.
Report missing roots, skips and errors separately. Do not infer that an
unobserved location is empty. Custom paths outside the listed roots and
remote machines are outside coverage. Keep directory names and raw output
private. Share aggregate findings and relevant component paths only.
