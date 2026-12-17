# Scroll the gem list at the right gutter

Internal to the shared gem-window traversal. Require the original foreground PID,
an idle keyboard and released pointer buttons. Move to the native gutter
at (820,480) on a 2560×1440 screen and inject one signed wheel delta.
Use −8 per downward step and +8 per verified return step. Never
click, retry, select a tab or issue a blind compensating scroll. The
result contains commanded notches and native cursor evidence. The parent
must independently verify the selection, viewport and overlapping rows.
