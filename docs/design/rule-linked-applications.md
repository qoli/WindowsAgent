# Rule-linked applications

**Landed.** The signed-in Capture Agent can start one approved local helper
when a specific game process first comes to the foreground. The helper
survives focus changes and closes with its owner. This is opt-in per
installation. Rule schema v7, the Rule payload and the HTTP surface are
unchanged.

The [PoE 2 price overlay](../../apps/poe2-price/README.md) is the first
consumer. It owns the F8 gestures, clipboard handling, scan suppression
and the price card. WindowsAgent owns the lifetime of the Windows process
tree. The Mac bridge and the model run independently.

## Local approval

Place a private UTF-8 file named `rule-apps.json` in the Agent data directory
beside `Rules`. The default directory is
`%LOCALAPPDATA%\gameGuide\windows-capture-agent`. Missing configuration
or an empty `apps` array disables associations. A Rule install or hot update
cannot add one. Keep the file outside the checkout and the deployed Rule
tree. Restrict writes to the trusted local installer and user.

This example uses a synthetic game location and placeholder hashes.
Use the exact installed owner path verified against foreground evidence.
Compute lowercase SHA-256 values for both reviewed binaries with
`Get-FileHash -Algorithm SHA256` before publishing the file.

```json
{
  "schemaVersion": 1,
  "apps": [
    {
      "id": "poe2-price",
      "ruleId": "PathOfExileSteam.exe",
      "owner": "D:\\Games\\Example\\PathOfExileSteam.exe",
      "directory": "PoE2Price",
      "image": {
        "name": "PoE2Price.exe",
        "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
      },
      "helpers": [
        {
          "name": "PoE2CopyF8.exe",
          "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
        }
      ],
      "args": ["--with-f8"]
    }
  ]
}
```

[Configuration validation](../../internal/ruleapp/config.go) limits the file
to 64 KiB and 16 bindings. Each ID matches `^[a-z][a-z0-9-]{0,47}$`. The
owner must be an absolute drive path ending in the Rule executable name.
The app directory is one component directly under the current user's
`%LOCALAPPDATA%`. The main image and at most eight helpers must have
distinct executable names across all bindings. An image cannot trigger
another binding. Both `args` and `helpers` are required arrays and can be
empty. At most eight arguments are allowed, each matching
`^--[a-z][a-z0-9-]{0,63}$`. There is no shell, command template, model
decision or Rule-supplied executable.

## Admission and lifetime

The [foreground sampler](../../cmd/windows-capture-agent/main_windows.go)
runs immediately and every 500 ms. The OCR manager and the
[app manager](../../internal/ruleapp/manager.go) consume the latest sample
independently. No screenshot request, game input or Mac polling is needed.

1. Match the approved owner path and executable. Verify the active Rule
   selection and its generation. Open a query and synchronization handle
   to the foreground process. Check its path, session, user and creation time.
2. Check durable suppression and same-session name collisions. The
   [launcher](../../internal/ruleapp/launch_windows.go) pins the directory
   and reviewed images against replacement for the lifetime of the app.
   It rejects reparse points, hard-linked files, path redirects, digest
   mismatches, DLLs and executables outside the Windows amd64 GUI subsystem.
3. Recheck foreground identity, owner liveness, binding and Rule generation
   before creation and before resuming. Create the child hidden and suspended
   with a private kill-on-close [Windows Job](https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects)
   assigned at creation. Confirm the image and the same interactive user's
   medium-integrity token. An elevated Agent creates a restricted user token.
   An unverifiable identity or failed assignment blocks the launch.
4. Resume the verified child. Keep the owner and child handles separate.
   Only the helper process tree belongs to the Job. Helpers must manage
   their own focus-sensitive UI and hotkeys.

| Observation | Manager decision |
| --- | --- |
| No eligible foreground, including at logon | Stay idle. An already foreground game is eligible on the first sample. |
| Alt+Tab, missing foreground or a second instance of the game | Keep the original live owner and its helper. Reuse the instance on return. |
| App or exclusive helper already running | Leave the independent process alone. Suppress launch for this owner. |
| Main app exits, including a manual quit, or launch fails | Suppress another attempt for this owner. The manager cannot infer intent from an exit. |
| Foreground changes during admission | Discard the stale decision. No suppression is written. |
| Rule generation changes | Resolve the new selection. Retain a live app for an unchanged approval. |
| Selection or configuration read fails | Report the failed stage and block new admissions for that selection. A read failure cannot establish revocation. |
| Confirmed Rule removal, changed or removed approval, owner exit or Agent shutdown | Request closure of the owned child, allow up to 1.2 seconds for it to exit, then close its Job. Never terminate the owner or an independent process by name. |

Suppression uses `rule-app-<id>.state.json` in the data directory. The key
combines a digest of the binding, process ID, creation time and session.
It survives Agent restarts. A different process instance, including a reused
PID with a different creation time, is eligible again. Suppression of an
external instance continues even if the user closes it later.

## Updating and recovery

Write configuration to a temporary file in the same directory and replace
it atomically. Preserve unrelated bindings. To disable or update one app,
remove its entry and wait for the owned processes to exit. Save the previous
approval and binaries together. Update both executables and their digests,
then publish the new approval last. Restore the same set to roll back.
Enabling a binding while a manual copy is still running suppresses that
binding for the current game instance.

After a failed launch, inspect the cause before retrying. To explicitly
re-enable the same approval for a live owner, first disable the binding and
wait for reconciliation. Move aside only its own suppression file and then
restore the verified approval. A new game process needs no manual reset.

## Verification

Agent logs record `rule_app_started`, `rule_app_revalidated`,
`rule_app_stopping`, `rule_app_suppressed` and `rule_app_unavailable`.
Check the Rule generation, owner and child process identities, reason or
failure stage. A start event establishes process creation. For the price
overlay also check its own `listening` event, the relay parent and `F8 active`
while the game has focus. Reconcile a real user lookup separately.

Portable tests exercise the installed Rule selection, admission fences,
suppression, PID reuse, revocation and shutdown. The
[Windows fixture](../../internal/ruleapp/native_windows_test.go) runs as
an isolated GUI test binary with `WINDOWSAGENT_TEST_RULE_APP=1` and
`-test.run=^TestInteractiveRuleApp$`. It supplies a synthetic foreground
identity and uses real owner, child and grandchild processes, token checks
and Job cleanup. A cold-logon check requires an actual sign-in followed by
an eligible game launch. The existing login owner must start the Capture
Agent for that check.
