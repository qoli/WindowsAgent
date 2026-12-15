---
name: poe2-buildplanner-install
description: Install all local Path of Exile 2 .build files supplied by the Harness into the Windows Build Planner.
---

# Install Build Planner files

The Harness handles download and extraction. Accept only a complete, nonempty
set of readable local `.build` files. Include every stage. If the files are
missing or invalid, stop before changing anything on the PC.

Use the existing `use-windows-pc` file transfer (`windows-sftp-v1`).
The destination is `Documents\My Games\Path of Exile 2\BuildPlanner\`.

1. Resolve the player's actual Windows Documents location. Create the
   destination if missing.
2. By default, clear only this folder by temporarily moving its contents
   aside. If the player explicitly asks to keep existing files, skip clearing
   and rename incoming files on conflict.
3. Copy every file unchanged and compare each readback with the original.
   On failure, restore the previous contents. On success, discard only files
   moved aside in step 2. Report the destination and verified count.

## Plan only

If no native files are available, future PoB2 conversion could supply them
to the Harness. Conversion is not implemented.
