# Read central dialogue labels

Use PP-OCRv6 DirectML with reference sampling (810,360), 480×384.
After detection run short-line-crop on that frame. If it identifies one
compact choice, read it with the aspect-preserving w480 line recognizer.
locate-text uses that observation instead of stretched recognition for that
box. Do not combine evidence from different frames or choose by expected text.
