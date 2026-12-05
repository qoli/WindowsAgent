# Close the Elite Dangerous Galaxy Map

This internal finite Action owns closing the Galaxy Map and confirming the
forward cockpit view. A current trusted Galaxy Map title authorizes one left
click on the calibrated exit icon at reference coordinates `(98, 1005)`.
If Navigation is visible, the Action confirms the active tab and calls
`close-left-panel`. That check precedes HUD detection because bright sidebar
pixels can resemble the forward HUD. The final postcondition is two distinct
cockpit HUD captures, each preceded by an absent left panel and no confirmed
map title. The already restored cockpit needs the same evidence and no input.
An inconclusive view fails explicitly.
