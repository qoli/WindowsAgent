---
name: poe2-items
description: Check one Path of Exile 2 stash or backpack cell by fingerprint or move exact approved gear into the backpack for later use or Anna listing preparation.
---

# Verify gear or move it to the backpack

Follow [live operations](../../AGENTS.md#live-operations) and the
[Harness envelope](../../Tools/README.md#verify-or-transfer-items).
Require exclusive input and clipboard permission, a safe town or hideout,
empty cursor, released controls and default Traditional Chinese keyboard UI.
Keep the reviewed NORMAL or QUAD personal tab open. Stop on interference.

Run `harness.sh items` once per authorized operation.

- [CHECK](../../Actions/check-item/TASK.md) takes side STASH or BACKPACK,
  tabIndex, tabCount, layout, configured modifier, one-based row and column
  and the exact reviewed fingerprint. Check each side independently.
  MATCH proves the content at that point. EMPTY applies only to that cell.
  DIFFERENT and UNRESOLVED cannot confirm transfer. UNKNOWN occupancy never
  provides capacity. Compare the complete source footprint and changed
  backpack region before concluding that a transfer succeeded.
- For BACKPACK get a fresh COMPLETE [REVIEW](../poe2-stash-cleanup/SKILL.md)
  first. Show the source page, IDs, fingerprints, restrictions and intended
  destination. Require explicit approval for 1–8 exact entries on one page.
  Use the review invocation ID and digest with inputs of this form,
  replacing all placeholders with reviewed values.

```json
{"reviewInvocationId":"act_review","reviewDigest":"<digest>","tabIndex":2,"confirmation":"WITHDRAW_TO_BACKPACK_ONLY","items":[{"id":"R5C1","fingerprint":"<fingerprint>"}]}
```

The [items helper](scripts/poe2_items.py) and cleanup share reviewed evidence.
Use exactly these keys in each selected item. Extra keys fail validation.

| Command and mode | Exact item example | Omit |
| --- | --- | --- |
| items BACKPACK for Anna | `{"id":"R5C1","fingerprint":"<fingerprint>"}` | decision |
| cleanup WITHDRAW for NPC candidates | `{"id":"R1C3","decision":"SELL"}` | fingerprint |

NPC decisions must be SELL or SALVAGE. Never submit a decision for Anna.

The Harness re-fetches the review, checks age (ten minutes), PID, generation
and identity and invokes [WITHDRAW](../../Actions/stash-cleanup/TASK.md).
KEEP is advice for NPC cleanup. Protected, ambiguous or unsupported items
remain blocked. Require VERIFIED for the whole batch. This only moves gear
into the backpack. Never infer permission to price, list, sell or salvage.

Report ITEM_VERIFIED individually. BAG_PRECLICK blocks the next click.
QUICK_CLICK without ITEM_VERIFIED is pending, including BAG_PENDING.
Record the uncertain row and column. Stop and use CHECK with fresh evidence
when authorized. Never replay the click or the batch.
