# Compatibility entry for closing Doryani stock or buyback

Use [vendor-trade CLOSE](../vendor-trade/TASK.md) for new integrations.
This entry calls that same Action once with the expected PID. Require its
verified keyboard HUD and visible NPC label. Follow the child events for
CLOSE and GOODBYE. This wrapper emits VERIFIED only after the child returns.
No direct input, separate close algorithm, item operations or replay.
