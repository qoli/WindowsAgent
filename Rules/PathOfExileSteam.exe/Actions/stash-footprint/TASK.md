# Measure a hovered stash item in grid cells

Starting at the first uncovered cell in row-major order, inspect native
hover highlighting to the right and below. Accept a filled rectangle at
most two cells wide and four tall. Return zero extents for uncertain
shapes. The caller checks the PID and independent grid occupancy. Never
merge adjacent copies by their name.
