# Elite Dangerous navigation Journal tail

This finite observation Action selects the most recently modified
`Journal.*.log` beneath the package-declared Saved Games root, reads at most
256 KiB / 128 complete JSON Lines records from its tail, and returns only the
allowlisted navigation events `Location`, `Docked`, `StartJump`, `FSDJump`, and
`FSDTarget` with six allowlisted fields. `Location` supplies the current System
for a reconnect and `Docked` supplies the port's System for a docked route
origin check. The projection omits body, station, latitude, longitude,
chat, commander, faction, inventory, mission, or arbitrary Journal content.

The Action exists for short-lived navigation transitions that a slow visual
observer can miss. A caller must still match event type, timestamp, System
name, and SystemAddress. A docked route check matches the latest position to
the exact origin of the frozen `NavRoute` and independently verifies the
Docked state. Jump arrival continues to require the owning workflow's
arrival evidence.
