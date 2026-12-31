# Reviewing existing stores

Only migrate or clean existing data when the task authorizes that change.
An unfamiliar name, age or apparent duplicate is insufficient evidence.

- Identify the current writer, all readers, active processes, locks, backups
  and absolute paths inside indexes or launch settings. Determine which
  records are authoritative. Resolve conflicting copies before cutover.
- Plan rollback and verify a recoverable private backup. Use the component's
  consistency mechanism, including SQLite backup for live WAL databases.
  Coordinate writers and outstanding work before switching paths.
- Update references, readers, writers and documentation together. Verify
  ownership, permissions, record integrity, history and a real consumer's
  read-back. Test resumption where applicable. Keep rollback available on
  failure without silently selecting another store.
- Retire old copies only after verification and within the authorized cleanup
  scope. Report retained paths, unresolved consumers and verification gaps.
