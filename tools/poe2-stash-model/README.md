# PoE2 stash profile model

This offline builder owns the public training inputs for
[stash-plan](../../Rules/PathOfExileSteam.exe/Actions/stash-plan/TASK.md).
The Windows Rule contains the fitted nearest-neighbour profiles and its
own inference code. It needs no Python installation, external model
service, network access or player-specific training data.

## Reproduce and verify

Use Python 3.10 or later with the two dependencies in
[requirements-build.in](requirements-build.in). Use a private cache
outside this repository. The following commands run from its root.

```sh
python3 -B -m unittest discover -s tools/poe2-stash-model
python3 -B tools/poe2-stash-model/prepare.py --cache "$CACHE" --fetch --evaluate
python3 -B tools/poe2-stash-model/prepare.py --cache "$CACHE" --evaluate
```

Only explicit `--fetch` uses curl to populate missing files, one request at
a time. The second run is offline. Both compare the deterministic generated
block byte for byte with the Rule source. Add `--write` after review to
replace only the model block. Keep HTML, icon files and local game evidence
outside the repository. Changes to a pinned source require a new review of
the catalogue, fixed extents, model version, tests and validation.

## Labels and features

[PoE2DB base items](https://poe2db.tw/us/Items) and
[stackable currency](https://poe2db.tw/us/Stackable_Currency) provide
class-specific base icons. Match the English base name and class to
[ExileData 1.0.0.3.3](https://data.exiledata.dev/poe2/1.0.0.3.3/base_items.min.json).
Reject an ambiguous class or size, a conflicting image width and an icon
assigned to multiple labels. A class can have several sizes. Only classes
with one size across the complete base item table may skip individual
measurement on agreement with a fresh header and the occupancy checks.

The builder takes 15 samples along each axis per cell, preserving padding.
Alpha supplies the silhouette. Small icons add ten two-bit samples for
brightness and red or blue tones. Pack the cells in row-major order and
deduplicate prototypes inside each class and size. The source hash covers
each sorted URL, Traditional Chinese class, width, height and icon hash.
This revision has 899 icons, 865 distinct prototypes, 36 classes and eight
sizes. The trained model only runs on 12 × 12 and 24 × 24 grids, including
loose currency on those pages. Special layouts use their own observations.

The same small-item art produces 294 additional profiles for 1 × 1 and
1 × 2 items. When a normal page has at most eight nonempty columns and
their vertical spans sum to at most 36 cells, the observer can afford
four cropped vertical lines per column within its 20,160-pixel allowance.
For each cell, sample 12 positions per line. Concatenate the silhouette
masks from the top cell first, least-significant bit first, then the
brightness masks in the same order. Larger items and all quad pages keep
the original cross features. The plan records which samples it used.

For a non-exact prototype, the size score adds a sampling penalty based
on the number of bits compared. A detailed single cell has 96 bits of
evidence. Counting it like a 30-bit silhouette favours merging adjacent
small items into one large rectangle. Exact matches have zero cost,
so a perfect tie across sizes produces an unresolved probe.

## Evaluation

The leave-one-out diagnostic removes each distinct profile from the
same-size reference set in turn. It tests class identification with known
dimensions, independent of grouping and WGC. For this revision the model
answers 462 of 865 held-out cases, 435 correctly. The remaining 403 abstain.
The four-line small-item profiles answer 132 of 294 cases, 130 correctly.
The two sets overlap and their counts must be evaluated separately.
This is a stress test of unfamiliar art. Measure exact landing recall, size
agreement, predicted classes, abstentions, confirmed copies, and timing on
separate full pages before accepting a Rule update.

## Offline rectangle experiment

Run from the repository root with Python 3.10+. The experiment uses the
standard library and the checked-in pure planner. It never connects to a
game or writes a snapshot.

```sh
python3 -B tools/poe2-stash-model/replay.py --pages 10 --seed 42 --validation
python3 -B tools/poe2-stash-model/replay.py --pages 0 --snapshot "$PRIVATE_SNAPSHOT"
```

The optional audit accepts a stash JSON object or its snapshot wrapper.
It compares saved nonzero landing proposals with final item rectangles
on COMPLETE ordinary pages. Zero-size probes count as abstentions.
The final scan uses the proposals, so this measures agreement only.
Raw cell features are absent from these snapshots. Replaying inference
on them would require recording those features separately.

The synthetic test withholds one fifth of distinct vectors per shape
(rounded down) from the CROSS model before running either algorithm.
Without `--validation` it uses the development split. Validation draws
a disjoint set of test vectors and uses new page seeds. Each page picks
uniformly among shapes fitting at each free origin with placement
probability 0.25 or 1.0. Each layout and placement condition runs twice
with identical geometry, clean and with 5% independent bit flips.
Large icons have only 30 stored bits per cell, so unused colour bits
start at zero. These artificial pages test grouping under feature
ambiguity. They do not reproduce rendering, hover, copy or UI timing.

The baseline runs the Python-compatible planner source directly with
the reduced profiles. The search uses its nearest-neighbour distances
and size penalties, permits errors up to 190 per thousand, and charges
350 per unresolved cell. It scores each rectangle by cost times area.
At each cell it merges states with identical remaining coverage and
retains up to 64 lowest-cost states. Exact ties retain only shared
rectangles among surviving paths. Pruning can discard alternatives.
Subtracting the cheapest available cost per cell before pruning gives
each complete cover the same offset and avoids penalizing paths merely
for having already paid for more cells.

Results for the command above with poe2-cross-knn-v3, 80 page evaluations
(40 paired layouts), 7,050 reference rectangles counting both noise levels.
A match requires the same origin, width and height. Precision divides
matches by proposals, recall divides matches by reference rectangles.

| Method | Matches | Extra | Missed | Precision | Recall |
| --- | ---: | ---: | ---: | ---: | ---: |
| planner | 4727 | 4199 | 2323 | 52.96% | 67.05% |
| raw64, no cost adjustment | 3631 | 9800 | 3419 | 27.03% | 51.50% |
| beam1, one adjusted path | 4918 | 4908 | 2132 | 50.05% | 69.76% |
| beam64, adjusted | 5410 | 3226 | 1640 | 62.64% | 76.74% |
| agreement, planner intersect beam64 | 4624 | 2492 | 2426 | 64.98% | 65.59% |

No method recovered an entire page exactly. These results support testing
the adjusted search as a proposal generator on independently annotated
real grids. They do not establish end-to-end scanner accuracy.

## Real grid experiment

The optional experiment uses Python 3.10 with NumPy 2.2.6, Pillow 11.3.0
and PyTorch 2.9.1 on CPU. Keep inputs, crops, annotations, reports and
predictions in a private directory outside the checkout. No game, network,
downloads or changes to the Rule are needed.

Prepare a JSON array of reviewed pairs with keys `image` (absolute path to
a 2560 × 1440 keyboard screenshot), `snapshot` (absolute path to the stash
or wrapped snapshot JSON) and `tab` (one-based index). Check tab identity,
grid alignment, visibility and each item outline visually. Group numbers
must be stable across time. Use one stash with fixed tab order. A matching
occupied mask cannot rule out swaps or changes within a filled area.

```sh
T=tools/poe2-stash-model
python3 -B "$T/stash_data.py" "$PRIVATE/pairs.json" "$PRIVATE/grids"
python3 -B "$T/edge_cnn.py" "$PRIVATE/grids" --seed 42 --predictions "$PRIVATE/rectangles.json"
python3 -B -m unittest discover -s "$T"
```

The builder requires new output directories, COMPLETE NORMAL or QUAD
references, matching image-derived occupancy and unique 840 × 840 RGB
crops. The index stores SHA-256 digests, group, grid size, saved planner
proposals and reference rectangles. Rectangles are triples of zero-based
row-major origin, width and height in cells. Prediction keys are zero-based
index positions. Only game grid pixels enter the classifier.

Each fold trains from scratch for 16 epochs without any version of the
test tab. The 5,657-parameter CNN reads 16 × 32 RGB patches centred on
adjacent occupied cell boundaries. A positive logit predicts shared item
membership. Compare four methods on the same reference rectangles.

- `saved_knn` uses historical proposals from the snapshot. These can
  influence the reference and may have been recorded at a different time.
- `cnn` joins positive links and abstains on invalid components.
- `greedy` and `beam64` partition occupied cells into 1–2 by 1–4 rectangles.
  Each disagreement with a link costs its absolute logit rounded to
  thousandths. Keep one or up to 64 candidate states at each cell.
  Search is approximate and can propose false splits.

Report exact rectangle precision, recall and exact pages. The folds may
share icon art across tabs. Occupancy matching selects clean frames, so
this estimates grouping quality on those frames only. Unknown occupancy,
special tabs, OCR, live timing and item identity are outside this test.

Pilot on 11 reviewed private crops (8 NORMAL, 3 QUAD, 469 rectangles,
3,500 links). Mean precision / recall across seeds 42, 43 and 44.

| Method | All | NORMAL | QUAD |
| --- | --- | --- | --- |
| Saved KNN | 84.31 / 82.52 | 75.38 / 69.12 | 91.15 / 94.05 |
| CNN components | 87.12 / 41.29 | 93.45 / 74.96 | 62.91 / 12.30 |
| CNN greedy | 53.33 / 77.11 | 84.97 / 92.01 | 36.59 / 64.29 |
| CNN beam64 | 76.61 / 87.49 | 94.93 / 94.32 | 64.30 / 81.61 |

All QUAD versions belong to one tab. That fold tests transfer from NORMAL
alone. No method recovered an entire QUAD page. Independent QUAD tabs
are needed to measure within-layout generalization.
