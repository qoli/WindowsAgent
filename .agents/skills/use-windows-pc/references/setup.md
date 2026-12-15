# Initialize a Harness from AssistGUI

Start from a trusted checkout of `https://github.com/qoli/WindowsAgent`.
Read its `AGENTS.md` and use the local `.agents/skills/use-windows-pc`
directory. Application Skills remain in the checkout under `Rules/<exe>/Skills`.

For an invitation with a temporary endpoint and TLS pin, follow
[deploy-windowsagent-runtime](../../deploy-windowsagent-runtime/SKILL.md)
first. Never configure a temporary setup port as the Capture endpoint.

For an installed PC, accept one explicit hostname or IP, or the exact
`http://<host>:8787` origin from the operator. Reject credentials, paths,
queries, fragments, alternative ports and multiple targets. Strip only
the validated URL scheme, fixed port and IPv6 brackets.

1. Check [the private environment](pc-env.md). Preserve an existing matching
   configuration. Do not overwrite an unrelated PC identity. For a first
   connection, atomically create the file at the resolver's path with mode
   `0600` and only `WINDOWS_AGENT_HOST=<validated host>`. Keep host details
   outside the checkout and do not print the file.
2. Source `scripts/resolve-pc.sh` and follow the
   [PC-specific reading step](../SKILL.md#read-pc-specific-knowledge).
   Require health status `ok`. Request a fresh
   desktop capture with `scripts/capture.sh` or the capture helper required by
   the active workspace. Record the foreground identity and Rule status.
3. Follow [operations](operations.md) to run `C:\Windows\System32\whoami.exe`
   through structured execution. Require completion and exit code zero. Do
   not include account identifiers in reports. Only check SFTP when enabled.

Report health, capture and read-only execution separately. Connecting alone
does not authorize installation, update, restart or Rule synchronization.
