# Retired Go Realtime Action tools

**Retired.** This record covers the Go episode runner and preview. The
[active loop](realtime-action.md#required-loop-and-acceptance) uses Stability,
Observe, Decide and Locate. The former experimental branches bypassed that
loop in fixtures and allowed profiles for stages that live runs never used.

| Retired feature | Former behavior | Current contract |
|---|---|---|
| GRID | Read a batch of tiles | Observe reads the full frame. |
| CELL | Address a tile by index | Describe the target for Locate. |
| ZOOM | Request one or more crops | Decide uses the reading and the pinned frame. |
| NEXT | Store model-authored progress | The guide stays fixed. History records observations and receipts. |
| DETAIL | Opt into extra pointer passes | Each pointer endpoint gets one Locate request. |
| REFINE | Correct a coarse point in a crop | Locate returns coordinates on the full frame. |
| BASELINE | Read both drag endpoints before dispatch | Locate both endpoints on the same frame. |
| INSPECT | Request post-input crops | Observe a new frame after the receipt and stability check. |
| PROOF | Ask for an independent completion verdict | DONE ends with model_done. Astra checks the goal after exit. |

## Migration and verification

Remove keys for the five former inference stages (`zoom`, `refine`,
`baseline`, `inspect`, `proof`) from `tools` and remove their CLI overrides.
Unknown stage names fail configuration validation before any worker starts.
Keep the task condition for assessment. No automatic profile substitution occurs.

A retired command or numeric CELL target is an invalid decision. Discard
the proposal without location, input or receipt, then start a fresh turn
within the remaining budget. Literal text and ordinary target descriptions
may still contain these words. New episodes produce no progress checkpoint,
verification prompt, proof image or independent verdict. Preserve existing
journals as historical records.

Run `go test ./internal/realtime ./cmd/realtime-action ./cmd/realtime-action-preview`
to check the command boundary, profile validation and terminal behavior.
Standalone Qwen4 experiments and the Python prototype have separate contracts.
