---
name: poe2-ui
description: Observe the current Path of Exile 2 panel and input mode, switch to keyboard, open or close a panel, select a pinned stash tab or a special section independently.
---

# Inspect or change one UI state

Follow [Live operations](../../AGENTS.md#live-operations). For supplied offline
evidence report only what it showed at capture time. For live work use the
maintained capture helper and check its native 2560×1440 frame. Missing origin,
wrong foreground, unverified generation or missing capability means stop.
Before input require the requested operation, a safe town or hideout, exclusive
released controls, empty cursor, default bindings and scale, Traditional Chinese
and no overlay, search, chat or obstruction. Require a fully visible pinned
personal list for stash navigation. Use one-based indices. Never guess an
index from a tab name.

Use [harness.sh ui](../../Tools/README.md#operate-one-panel-or-stash-control)
with Bash, Python 3.10+, the shared PC client and JSON on stdin. Supply
the full fresh capture helper object as capture, the exact actionId below
and only the indicated inputs. These are the only three stdin fields.
The Harness binds PID and generation and adds expectedRule to the
Agent request. Never include expectedRule on Harness stdin.
Use one invocation per requested operation. Do not start snapshot, withdrawal,
a scan or a transfer to get a UI side effect.

| Intent | actionId | inputs and conditions |
| --- | --- | --- |
| Observe only | poe2/observe-ui | {}. No input. Report panel, inputMode, selected, tabCount, layout and section. |
| Switch to keyboard | poe2/ensure-keyboard-ui | {}. Start on HUD or recognized keyboard sheet or stash. |
| Open character | poe2/open-character | {}. From HUD, sheet or keyboard stash. Can close the stash and switch mode. |
| Enter Manage Shop from an already visible Ange dialogue | poe2/merchant-route | {"mode":"MANAGE"}. Empty hand and exclusive input. Only click a uniquely verified menu row once. SHOP and MANAGE require one selected page (selected=1, tabCount=1), independent of name or colour. |
| Open personal stash or Ange shop from hideout HUD | poe2/merchant-route | {"mode":"STASH"} or {"mode":"SHOP"}. Visible labels, empty hand and exclusive input. May approach the label and interact. |
| Find one empty shop rectangle | poe2/merchant-space | {"height":1}, 2 or 3. Shop 6 only. Read-only, no reservation. |
| Close Ange’s idle shop | poe2/close-merchant | {}. See [merchant prerequisites](../poe2-merchant/SKILL.md). Require an empty hand and verified parked cursor. |
| Close Doryani and return to HUD | poe2/vendor-trade | {"mode":"CLOSE"}. Verified stock or buyback only. |
| Leave an already open Doryani dialogue | poe2/vendor-trade | {"mode":"GOODBYE"}. Fresh keyboard HUD with 多里亞尼 and 再會, shop closed. No pending farewell. |
| Open backpack | poe2/open-inventory | {}. Keyboard HUD or keyboard backpack only. |
| Open personal stash | poe2/open-stash | {}. Stand beside a visible personal stash on HUD or start on that stash. Can switch mode. |
| Close one | poe2/close-panel | {"panel":"INVENTORY"} or CHARACTER or STASH. Require the exact panel. For either backpack layout verify it is standalone. |
| Select pinned tab | poe2/select-stash-tab | {"expectedTab":7,"tabCount":18,"tabIndex":2} uses observed row 7 of 18 and target 2. |
| Select special header | poe2/select-stash-section | {"expectedTab":2,"tabCount":18,"layout":"FRAGMENTS","section":3}. FRAGMENTS 1–3 or SOCKETABLES 1–5. |

The Doryani close uses a linear Streaming Action. HTTP 202 acknowledges
acceptance only. Retain the invocation ID and cursor, follow the stream to
one terminal event and require COMPLETED with the requested mode and state HUD.
GOODBYE verifies the title and farewell on two frames before one click.
It never closes a shop or sells anything. Stop if the farewell was already
attempted or its outcome is uncertain. Never replay a sale or CLOSE.
Never follow a failed or uncertain close with the close-vendor alias.

### F9 from Ange’s controller dialogue

For an authorized F9 listing task, retain the original dialogue as task
evidence. Require fresh matched foreground, the name 安潔 and the
管理商店 option, exclusive control and an empty hand. If that controller
dialogue is still open and no close has been sent, dispatch one
foreground-bound Escape to dismiss it. This is the initial close only.
If already closed, skip Escape. Stop on ambiguous identity, pending or
uncertain input, foreground change or player intervention. Never resend.

Confirm HUD on fresh evidence, then use poe2/ensure-keyboard-ui and
verify keyboard HUD. For shop inspection from there, use poe2/merchant-route
with {"mode":"SHOP","visibleContent":true}. Only read listings after
verified shop entry. Missing shop data before entry says nothing about
dialogue dismissal. MANAGE requires an open keyboard dialogue.

Only observe-ui is read-only. Other commands can send keys, click a label
or move the pointer. None copy or move items. Never substitute Escape,
arrows, coordinates or a different Action on failure. Retain the invocation
ID, generation and terminal state. Check output (output.opened for open-stash)
and independently verify the resulting panel, mode or selected row and header
on a new capture before dependent work. UNKNOWN cannot authorize input.
UNSUPPORTED proves at most the selected row. A rail alone cannot rule out
another panel. Stop on mismatch, cancellation, failure or lost contact.
