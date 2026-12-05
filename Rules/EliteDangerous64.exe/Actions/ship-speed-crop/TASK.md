# Elite Dangerous speed-number crop

This internal pure decision selects one 59×39 region from the current
reference-density speed search image. A raised orange component must have
digit-sized width, height, and area. Move the crop up to include its first row
and three pixels of margin. With no such component above the ordinary number
position, return the calibrated crop. The result uses coordinates relative to
the supplied image and records which geometry selected them.
