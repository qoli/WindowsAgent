# Windows gamepad acceptance tool

`windows-gamepad.exe` owns one temporary Xbox 360 target in a signed-in
Windows x64 session. Use it to test an XInput consumer under operator control.
It has no Capture Agent endpoint, scheduled task, driver installer, or release
payload. It needs an existing ViGEmBus driver, a compatible x64 ViGEmClient
library, XInput 1.4, and an available XInput slot.

## Build

Run from the repository root on the build host.

```sh
mkdir -p .build
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -o .build/windows-gamepad.exe ./cmd/windows-gamepad
python3 scripts/verify-windows-pe-subsystem.py .build/windows-gamepad.exe --expect console
go test -race ./internal/gamepad
```

Copy just the verified executable to the test PC. Keep the DLL in its trusted
installation directory. Supply the reviewed library's absolute local path and
expected SHA-256 separately. The operator choosing the executable and DLL must
already be trusted to run programs as this Windows user.

## Session

In a separate console in the interactive session, run the following with
`$pad`, `$dll` and `$expectedHash` set by the operator.

```powershell
& $pad serve --dll $dll --sha256 $expectedHash --ttl 30m
```

For a background session, use the existing WindowsAgent execution client's
`exec start --window hidden` with each argument supplied separately. A started
process does not prove readiness. Allow for driver enumeration and check
`status` from the same login before choosing a player. A second server in the
same session is rejected. The default lifetime is 30 minutes, bounded from
1 second to 8 hours after attachment. Commands do not extend the lifetime.

```powershell
& $pad status
```

Require exit code 0, `ok: true` and `neutral: true`. The `slot` field is the
zero-based XInput user index from ViGEm. The corresponding one-based
`player` is suitable for a consumer that numbers players 1 through 4.
Recheck after each attachment. A recognized ViGEmBus startup packet with
nonzero stick offsets is cleared with one raw left-stick count and an
immediate neutral report. Unexpected startup state fails attachment.

## One bounded press

XInput reports are visible to **all** listeners, including background apps.
Use an isolated acceptance window without other consumers and do not run
concurrent keyboard or pointer automation. This standalone tool has its own
input guard and does not share the Capture Agent input lease. It never
activates a window. Set `$foregroundPid` from a fresh foreground observation
immediately before each operation. When a mapper is in the background, the
guard still refers to the intended foreground application.

```powershell
& $pad press --pid $foregroundPid --buttons DPAD_RIGHT --ms 120
& $pad press --pid $foregroundPid --buttons DPAD_DOWN --ms 120
& $pad press --pid $foregroundPid --buttons Y --ms 100
& $pad press --pid $foregroundPid --buttons VIEW --ms 100
& $pad press --pid $foregroundPid --buttons LB,A --rx 16000 --ly -12000 --ms 150
```

Each example is independent. Buttons in a comma-separated set are simultaneous.
Supported names are A, B, X, Y, LB, RB, LS, RS, START (MENU), VIEW (BACK),
DPAD_UP, DPAD_DOWN, DPAD_LEFT and DPAD_RIGHT. Duplicate buttons and opposing
directions are invalid. Stick axes `--lx --ly --rx --ry` take signed raw
XInput integers from -32768 to 32767, with positive Y up. Triggers `--lt` and
`--rt` take 0 through 255. Omitted values are zero. Duration is 30–2000 ms,
default 120 ms. There is no indefinite hold or queued sequence.

The client checks the foreground PID and supplies its observed executable name
and path. The server checks the full identity again before sending the report
and polls it during the hold. It owns the release timer independently of the
calling client. Timing is subject to OS scheduling and driver latency. A
concurrent press returns BUSY. Losing the foreground cancels the hold.
Status and press responses include the independently sampled XInput report
as `observed`. A successful press also requires an all-zero XInput read after
release. This verifies the controller state only. Check the consumer separately.

## Cleanup and failures

```powershell
& $pad neutral
& $pad stop
```

`neutral` cancels a hold and leaves the target attached. `stop` releases,
removes the temporary device and exits the owner. Check `ok`, `neutral` and
`detached` on stop. Expiry and Ctrl+C also request cleanup. No other controller,
driver or process is removed. The owner uses a local named pipe with an
account-specific ACL and session-specific name. It accepts no network clients.

Check both process exit and the `windows-gamepad-v1` JSON result. On a timeout
or lost reply the input may already have occurred. Avoid replaying it. Inspect
`status` and the consumer, then request neutral or stop as appropriate.
A driver or readback failure terminates the session after cleanup is attempted.
If release or detach cannot be confirmed, verify independently before continuing.
