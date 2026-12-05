# Observe Galaxy Map control focus in the Navigation panel

This internal finite observation requires the filled Navigation header and
checks the focus fills of Set Filters, Clear Filters, Galaxy Map, System Map,
and the location-list rows at fixed 1920×1080 reference coordinates. A run of
highlighted rows distinguishes filled location rows from individual icons in
the list. Exactly one focused control is required. Absent or competing fills
return `UNKNOWN` and confer no input authority.

The capture source is the resident WGC session. First read the Navigation
header. When the tab is visible, read one strip shared by all four buttons and
one location-list strip. The button points use pixels from the same frame.
The output timestamp describes the last region read.
