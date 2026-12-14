---
name: poe2-travel-to-hideout
description: Go directly to the seller of a selected PoE2 Instant Buyout listing (前往賣家藏身處) with one API request. Stops before purchase.
---

# Travel to a seller's hideout

When the player says to go to a seller, send the selected
[market](../poe2-market/SKILL.md) row's `travelRef` immediately.
A clear selection from the displayed results is enough. Resolve it against
that report. Ask which listing only if the destination is ambiguous.
A search or recommendation alone does not request travel.

Run [travel](scripts/poe2_travel.py) once through the launcher from the checkout
root. Pass the `travelRef` object itself as the entire JSON input. With the
selected object saved privately as `travelRef.json`, run

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh travel < travelRef.json
```

Skip confirmation, quote or readiness checks, previews, Windows captures,
catalogs, browser operations and profile lookups. No approval ID or mode.
The [trade session](../../Tools/README.md#trade-session) uses Python 3.10+,
`cryptography` and the existing market cookie on POSIX. The command consumes
the corresponding local ticket and sends one POST. Never supply a raw
token, ordinary whisper or seller chat.

Report the result immediately. `ACKNOWLEDGED` means the site accepted the
request. Arrival remains `UNVERIFIED`. Preserve `REJECTED`,
`DELIVERY_UNKNOWN` and stderr errors. A missing, used, expired or
session-mismatched reference cannot dispatch. Stop on failure without a
retry, another listing or an automatic lookup. Never buy or spend currency.
