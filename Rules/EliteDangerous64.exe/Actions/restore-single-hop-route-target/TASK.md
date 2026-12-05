# Restore one plotted hyperspace target

This interruptible linear Streaming Action restores the active target of one
exact game-plotted hop without turning, applying throttle, charging FSD, or
travelling. It is also the independent setup capability for normal-space
Compass and visible-target acceptance after returning from the main menu.

The caller supplies the exact destination System. The Action freezes a valid
one-hop `NavRoute.json` plan through `nav-route-plan` and reads the latest
available Status.json. An exact current name and SystemAddress completes as
EXISTING. Because Status.json is an event snapshot, the file can age while the
ship is stationary. An older exact Destination can also complete as EXISTING
when the latest Journal Location or FSDJump proves the exact origin and the
Status event is at least as recent as that Journal origin. The result reports
the accepted snapshot timestamp and its original freshness.

An absent Destination, or an exact Destination predating the proven Journal
origin, requires binding-resolved TARGET_NEXT_ROUTE_SYSTEM. The Action polls
five times one second apart for a current exact Destination strictly newer
than the pre-input snapshot. If no observation proves it, the Action
refreshes the same Galaxy Map context through `plot-route-to-system`, requires
the identical route identity, and reads Status again. If the refresh restores
the exact current target on its own, the Action completes with one target key
command. Otherwise it issues TARGET_NEXT_ROUTE_SYSTEM once more and polls
again. For the refresh, `mapOpenMethod` selects the Navigation route or the
verified GalaxyMapOpen keyboard binding. A different named destination, an unavailable Status file, a
different Journal origin, or an infrastructure failure stops the operation.

Before completion, the Action re-reads NavRoute and compares every origin,
destination, hop, address, position, star class, and hop count. A timestamp-only
rewrite may retain the frozen `routeId`; `currentRouteId` exposes the current
source snapshot identity. COMPLETED proves the exact Status destination and unchanged one-hop route.
The travel Action separately confirms Compass geometry, visible-reticle
alignment, and jump evidence. Cancellation or
failure does not start travel; the map child owns its panel cleanup.
