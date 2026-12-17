# Enter or leave Doryani's shop

Exclusive keyboard HUD in the hideout, cleared pointer, visible nameplate
near the personal stash, 2560×1440 Traditional Chinese. OPEN verifies HUD,
a unique label twice, clicks once, waits for the named dialogue and its
購買或販賣物品 option, checks again, clicks and verifies SHOP with keyboard
inventory. CLOSE starts at SHOP or BUYBACK, verifies the close control,
returns to the named dialogue and selects 再會. Require HUD and no dialogue.
Use observe-vendor before generic observe-ui because the inventory rail
also appears at merchants. No walking loop, blind clicks or key fallback.
Bounded polling is observation only. Stop on cancellation or any ambiguity.

CHECK is read-only. CHECK and both dialogue clicks require two fresh native
PP-OCRv6 DirectML matches for 多里亞尼. Each title centre anchors a newer
WGC verification of all three glyph patterns including 購買或販賣物品 and 再會.
Require stable positions and a unique translation. Use only verified centres.
Partial OCR on the options does not authorize input.

OPEN also accepts an already verified Doryani dialogue and skips the nameplate click.
