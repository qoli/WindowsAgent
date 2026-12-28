# Read central dialogue labels

Use PP-OCRv6 DirectML with reference sampling (810,360), 480×384.
After detection run short-line-crop on that frame. If it identifies one
compact choice, read it with the aspect-preserving w480 line recognizer.
locate-text uses the refined observation for that box. Both recognition
paths preserve short-line proportions. Do not combine evidence from
different frames or choose by expected text.
