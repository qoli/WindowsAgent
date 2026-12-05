# Plot an exact Galaxy Map route

This interruptible linear Streaming Action owns exact System route creation
from a forward cockpit view or an already-open Galaxy Map. It first accepts an
already plotted route only when `NavRoute.json` validates to the same complete
destination. With `refreshExistingContext=true`, an exact existing route is
not re-plotted or cleared: the Action opens the Galaxy Map, confirms its title,
revalidates every origin, destination, ordered hop, address, position, star
class, and hop count, closes the map, and confirms the restored
forward view. This bounded refresh initializes the game's live plotted-route
context after a reconnect while preserving the exact route. Opening Galaxy Map
may rewrite only the NavRoute source timestamp. `routeId` retains the frozen
pre-refresh identity only when all route contents match exactly;
`currentRouteId` records the newly read snapshot identity. A different route
remains terminal. Other results report identical route IDs. When the Galaxy Map
is closed, the Action opens or uses the current left panel, reaches the
Navigation tab, and selects Galaxy Map after observing its actual focus. Each
direction uses the latest uniquely identified focus. Callers with a unique
keyboard binding for `GalaxyMapOpen` can select `mapOpenMethod=BOUND_CONTROL`.
The Action closes an open left panel, confirms the forward cockpit, and
sends one binding-resolved map control. Failure of the chosen control or
its postcondition ends that invocation. After two confirmations
of the map title, it focuses the fixed search field. The exact
`SEARCH THE GALAXY` placeholder in the field on the latest confirmed map
frame establishes an empty search. Otherwise the Action clears up to the
maximum permitted name length with bounded Backspace inputs. It enters
every character of the complete System name and
requires an exact normalized suggestion row below the search field. It clicks
only that exact OCR box, requires the selected System information panel to
repeat the same exact name twice, holds the binding-resolved `UI_Select` on the
visible `(HOLD) PLOT ROUTE` state, and validates the resulting `NavRoute.json`
against the requested System and jump limit.

Galaxy Map presence uses the trusted title containing `GALAXY`, `MAP`, and
`REALISTIC`, or the `GALAXY MAP` prefix in its fixed header position with a
second same-frame interface anchor. The second anchor must be the fixed
`REGION` line or the exact `SEARCH THE GALAXY` placeholder in the search box.
The title-only normalization accepts an accented read of the `Y` glyph.
When a star label covers the title, the observed `GALAX MAP` reading also
identifies the map if the title is in position and both fixed anchors are
present in the same frame. Events record which evidence confirmed the map.
Suggestions and selected-System confirmation use exact normalized name matches
from their owning ROIs.

After two observations verify the map is open, the Action takes ownership
of closing it on a failure while working in the map. On success it consumes
that compensation and invokes the same `close-galaxy-map` Action. The close
Action clicks the visible map's fixed exit icon, closes a returned Navigation
panel, and requires two distinct forward cockpit captures. Partial names, fuzzy suggestions, unsupported text
characters, ambiguous exact suggestion boxes, a different selected System,
an unexpectedly changed or mismatched route, an excessive hop count, and an un-restored
forward view fail explicitly. It never substitutes another suggestion, route,
destination, text provider, or input backend.
