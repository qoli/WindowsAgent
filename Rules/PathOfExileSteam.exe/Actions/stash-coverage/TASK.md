# Check one row-major stash claim and its next landing

Internal pure decision. Use a row-major mask of EMPTY (E), OCCUPIED (O),
UNKNOWN (U) and already covered (C) cells. Given the next one-based index
and known dimensions, return all covered indices and the next uncovered O
or U (zero at the end). A previous unresolved neighbour, boundary, empty
cell or overlap requires independent measurement. No identity inference.
