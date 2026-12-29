# Read one merchant OCR crop without input

Use the already visible UI. One PP-OCRv6 DirectML frame on the requested
Steam PID at 2560×1440. No pointer, keys, clipboard, navigation or retries.
SHOP reads the header for diagnosis only. EDITOR reads the whole modal
at reference density. MENU reads the visible currency column. TIP00–02 cover the left tooltip column from top to
bottom, TIP10–12 the right. TIP20–21 cover above-item prices at x=128. Output includes unfiltered text, confidences
and quadrilaterals in crop pixels, native origin and scale, model and time.
A completed report may contain no detections. Never use this diagnostic
as permission for a click. Keep the report private.

EDITOR_TALL uses the same model and reference dimensions at reference Y 384 for four-row items.

MENU uses the reference origin (792,420) and covers the dropdown above or below the field. Width 320 and height 480 give a 1280×1920 detector input. The extra width is context only. Only centres within the currency column (reference X 816–900, Y 425–895), outside the selector row, count as choices.
