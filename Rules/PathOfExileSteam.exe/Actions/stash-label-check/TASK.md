# Confirm both personal stash glyphs and their margins

Validate a candidate supplied by PP-OCR on a fresh 96×40 native region.
The character strokes, inter-glyph gap and blank left and right margins must
match. Reject a trailing guild suffix, clipping, excessive offsets, duplicate
or obscured text. Never trust the recognized text as click authority.

Coordinates are native for central, wide and lower searches. Require exactly
one full match within three vertical pixels of the OCR centre in the same
96×40 patch. Never use reference-density strokes here.

For each vertical alignment, require both complete glyph profiles on the
same native frame, either at the original threshold or on its brighter
stroke core (green and blue above 195). Never mix profiles across letters
or rows. Both tests veto margin ink at the original threshold, including
faint adjacent text. Count coinciding hits once and reject distinct heights.
