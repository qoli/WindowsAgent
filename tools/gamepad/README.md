# Windows gamepad acceptance tool

Run `windows-gamepad.exe` in a signed-in Windows x64 session. Choose
`serve --private` for an application that explicitly reads the test pipe.
Choose ViGEm for a consumer that requires a system XInput device. Only one
server can own the login's control pipe at a time. The tool has no Capture
Agent endpoint, scheduled task, driver installer, or release payload.

[Navshift](../../apps/navshift/README.md#company-of-heroes-3) implements the
private reader for a bounded mapping test. Its normal App and Game modes
read physical controllers and do not require this tool.

## Build

Run from the repository root on the build host.

```sh
mkdir -p .build
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -o .build/windows-gamepad.exe ./cmd/windows-gamepad
python3 scripts/verify-windows-pe-subsystem.py .build/windows-gamepad.exe --expect console
go test -race ./internal/gamepad
```

Copy the verified executable to the PC and set `$pad` to its path. Start
the server in a separate console or use `exec start --window hidden` with
each argument supplied separately. Run clients from the same login. Check
`status` after startup. The default lifetime is 30 minutes, bounded from
1 second to 8 hours after attachment. Commands do not extend the lifetime.

## Private application tests

```powershell
& $pad serve --private --ttl 30m
```

Private mode uses an in-memory report and a local data pipe. It skips ViGEm,
XInput and system device creation. Supplying DLL settings in this mode fails.
The data stream is independent of the command pipe. A local consumer such
as a controller mapper must explicitly implement the following contract.

- Open `\\.\pipe\WindowsAgent.Gamepad.Private.v1.<SessionId>` using
  `GENERIC_READ` and `OPEN_EXISTING`. Substitute the decimal session ID of
  the signed-in process, for example `1`. The server restricts access to
  its Windows account and rejects remote clients. It allows one reader,
  sends first, and requires no request or handshake.
- Accumulate exactly 12 bytes for each little-endian `XINPUT_GAMEPAD`
  frame. There is no length, sequence number, or packet header. Decode
  `uint16 buttons`, `uint8 LT`, `uint8 RT`, then signed 16-bit LX, LY, RX, RY.
- Expect an all-zero frame on each connection, followed by immediate changes
  and a heartbeat every 25 ms. The output quota is 96 bytes (eight frames)
  to absorb short rendering delays. Drain all complete frames each poll.
  The server drops a reader if a write stalls for 10 ms. On any read
  failure, disconnect, or 150 ms without a complete frame, reset to neutral,
  discard partial data, close and reconnect. Do not replay missed inputs.
- On a lost reader or stalled write the owner resets its state, cancels
  a pending press with `READER_LOST`, and continues listening. A press
  without a reader fails with `NO_READER`.

```powershell
& $pad status --private
& $pad press --private --pid $foregroundPid --buttons DPAD_RIGHT --ms 120
& $pad neutral --private
& $pad stop --private
```

Use a fresh foreground PID as described below. Add `--private` to every client
command to require the private backend. Without this flag a client addresses
whichever server owns the control pipe. The private status has `backend`
equal to `private`, `slot` -1 and `player` 0. Before pressing, check `ok`,
`neutral` and `readerConnected`. The `published` field describes the server's
report. Confirm application receipt and effects separately. The server has
no consumer acknowledgement and cannot control how a mapper uses a frame.

## ViGEm session

ViGEm mode requires ViGEmBus, XInput 1.4, an available XInput slot, and a
compatible x64 ViGEmClient DLL in its trusted installation directory. Supply
its absolute local path and reviewed SHA-256 separately. The operator choosing
the executable and DLL must already be trusted to run programs as this user.

In a separate console in the interactive session, run the following with
`$pad`, `$dll` and `$expectedHash` set by the operator.

```powershell
& $pad serve --dll $dll --sha256 $expectedHash --ttl 30m
```

Allow for driver enumeration before choosing a player.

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
In ViGEm mode, status and press responses include the independently sampled XInput report
as `observed`. A successful press also requires an all-zero XInput read after
release. This verifies the controller state only. Check the consumer separately.

## Cleanup and failures

```powershell
& $pad neutral
& $pad stop
```

`neutral` cancels a hold and leaves the target attached. `stop` releases,
closes the selected backend and exits the owner. Check `ok`, `neutral` and
`detached` on stop. Expiry and Ctrl+C also request cleanup. No other controller,
driver or process is removed. The owner uses a local named pipe with an
account-specific ACL and session-specific name. It accepts no network clients.

Check both process exit and the `windows-gamepad-v1` JSON result. On a timeout
or lost reply the input may already have occurred. Avoid replaying it. Inspect
`status` and the consumer, then request neutral or stop as appropriate.
A driver or readback failure terminates the session after cleanup is attempted.
If release or detach cannot be confirmed, verify independently before continuing.
