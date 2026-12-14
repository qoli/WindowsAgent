# Collect a character and personal stash snapshot

One interruptible invocation controls the panels, verifies the character
capture window and indexes the stash. The caller must watch live to attach
the character PNG and the optional masked currency PNG. The terminal
`characterImage` object describes the verified capture interval and crop.
Only `stash` contains structured game data. No character OCR.
Run from a safe town or hideout, standing next to the labelled personal stash,
with the Traditional Chinese Steam client at 2560×1440, default scale and
bindings. Require an empty cursor, released controls, no chat, overlays, search
filter or concurrent input/clipboard writers. Keep the stash index pinned open
and all tabs visible (1–24, no folders or scrolling). The camera must show the
label in the central search region after closing C. No pathfinding.

Supply {"modifier":"CTRL"} or explicitly select WIN_AS_CTRL when the Windows
key is mapped to Ctrl. Item copying overwrites the clipboard. Never read or
restore prior clipboard contents. Only click the verified personal stash
label, verified pinned list rows or fixed section buttons. No item clicks,
transfers, crafting, purchases or combat.

1. Check the live Steam PID. If the verified personal stash is already open,
   press Escape once and require the same PID and HUD. Never dismiss other
   dialogs. Use the keyboard character sheet if open,
   otherwise press C once and require its title. Park away from the fields.
   On `action.poe2.character-frame`, the live watcher takes one cursor-free
   native PNG during a four-second hold. Check the title again before closing.
   The Harness requires the same PID, capture within the interval, a verified
   digest and the character title in the actual PNG before keeping the
   888×1148 crop. A replayed terminal record cannot recover this image.
2. Close C and check the HUD. Detect text boxes with the pinned PP-OCRv6
   detector and recognizer. Short Chinese strings can be misrecognized. Require
   a unique, isolated two-character 倉庫 glyph pair on a fresh native region,
   independently of the recognized string. Revalidate immediately before one
   click. Never match a substring of the guild label. Require the stash title,
   index frame, selected row and page geometry after the click. Park the
   pointer off-grid before the first baseline. Every hover must end parked.
3. Start at the nearer end of the index and visit all pages with the arrow keys.
   Preserve original list order in the output. Check the selected row before
   and after each transition. To reach the initial end or return to Currency
   across two or more rows, revalidate the pinned list, click the target row
   once and require the expected selection. Never skip a page in the scan.
   Discover the layout after opening the stash or changing tabs. The
   selected row can appear before its contents. Only if that first frame
   has a verified selection but an UNSUPPORTED layout, emit SETTLE with
   UNCLASSIFIED_TAB and take one more observation after 160 ms. Require a
   newer frame with the same PID, selection and tab count. Send no input.
   A still unsupported page remains unsupported. Do not settle a failed
   observation, a changed known layout or a post-scan verification.
   On a known currency, gem or
   special page, verify its signature directly when checking the same tab.
   For ordinary and quad tabs, establish the tab type before computing
   cell centres. Bind the first grid check to the selected row and tab
   count. Use the scanner's verifiedGrid observation after both independent
   sweeps as the navigation postcondition only when newer than the final
   sweep, with the same PID, layout, selection and count. No extra frame
   intervenes between that check and the next navigation decision.
   Use resident WGC grid sweeps, hover extent and fresh foreground-bound
   item copies. Keep distinct adjacent
   identical items. Verify occupancy again after parking. A skipped or
   unsupported layout, unreadable cell, unverified extent or incomplete view
   makes coverage PARTIAL. No inferred contents or totals.
   On special tabs, select and verify each section independently, then
   return to the original section. Counted categories are complete only
   when every counter is a verified zero. A nonzero or unreadable category
   is unresolved. Inspect fixed slots by their rails, count marks and
   background. Measure again after any copying and reject changes.
4. Leave the verified currency page open. Include its current 37-slot image
   descriptor and evidence under stash. The POE2 Harness consumes the same
   invocation and a fresh cursor-free native capture to attach the masked PNG.
   Only the fixed slots belong to this image. No free
   slots, crafting well, count inference or raw pixels in progress events.

A navigation, identity, foreground, stale frame, source, schema, child or
deadline failure stops the invocation. No blind recovery or repeated click.
Bound traversal to 24 pages, 1024 item probes and 15 minutes. On cancellation
release injected keys through the input host, park a hovering cursor on the
same PID and stop. Never resume a partial scan from a previous invocation.
