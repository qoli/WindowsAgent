# Predict ordinary stash item extents and classes before input

This internal, permission-free decision takes one full NORMAL (12 × 12)
or QUAD (24 × 24) page from stash-grid, in row-major order. Reject all
other layouts and incomplete grids. No input, clipboard, pixels, player
data, prices, service or model downloads. The caller owns foreground,
freshness, layout, slot coordinates and the final independent verification.

Each cell is EMPTY (-1), unsampled UNKNOWN (-2), or a 50-bit feature vector.
Sampled cells can include UNKNOWN occupancy. The scanner always retains
that state independently for mandatory physical verification. The
low 30 bits encode foreground on horizontal and vertical centre lines.
Ten two-bit samples above them describe brightness and red/blue dominance.
Only 1 × 1 and 1 × 2 items need the colour bits. If the NORMAL observation
supplies details for every nonempty position, compare these two sizes
against the four-column model using both 48-bit masks per cell. This
decision is made before inference and recorded as CROSS_AND_COLUMNS.
All other extents always use the centre lines. CROSS alone applies to
denser NORMAL pages and every QUAD. Reject incomplete detail sets.
Evaluate legal, nonempty, unclaimed rectangles at each first uncovered
cell. The supervised 1-nearest
neighbour model groups public icon prototypes by extent and item class.
Use Hamming error per thousand bits. For a nonzero error, add a penalty
of 200 × sqrt(30 / bits), rounded to the nearest integer. This accounts
for the extra colour or brightness evidence per small cell. A perfect
match has zero cost regardless of size. If two sizes match perfectly,
the zero size gap requires a single unresolved probe.

Return row-major one-based origin indices, tentative width and height in
cells, predictedClass, similarity (1000 minus the per-thousand error),
classGap (distance to the nearest competing class at this size minus
the best distance) and sizeGap (next penalized size cost minus best).
Scores are integer margins, not probabilities. A missing competitor
has gap 1000. Abstain on a class with similarity below 860, classGap
below 17, or error greater than twice the classGap. An unsampled
UNKNOWN, similarity below 810 or sizeGap below 10 returns a single probe
at that cell with both extents zero and class UNKNOWN. Leave all neighbours
eligible. All predictions precede copying and remain separate from
observed fields, including when a later observation disagrees.

The model is part of the versioned Rule. See the offline
[builder](../../../../tools/poe2-stash-model/README.md) for data sources,
feature encoding, model integrity and reproduction.
