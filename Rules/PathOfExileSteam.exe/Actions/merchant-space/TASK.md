# Find one empty merchant rectangle
No input. Require open shop tab 6. Read each native row at most once,
counting only positive EMPTY cells. Choose the first row-major rectangle
with width 1 for height 1 or width 2 for height 2 or 3. Recheck all
its cells in a new single frame. Never reserve, assume UNKNOWN is free,
or choose a second candidate on a changed frame.
