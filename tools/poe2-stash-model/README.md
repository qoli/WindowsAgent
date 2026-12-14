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
