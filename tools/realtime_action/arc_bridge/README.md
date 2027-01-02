# Standalone Arc device

This Python process binds one existing **https://winxp.si/** tab in Arc on
macOS. It serves [frame-stream-v1 and input-action-v2](../../../cmd/realtime-action/device-protocol.md).
It runs without Go, a Windows PC, a model profile or a task file. Any
client implementing these two protocols can attach. The included Go CLI
uses the same episode loop for a local device and for WindowsAgent.

- [arc.py](arc.py) verifies the tab, document, viewport and scale, captures
  the visible surface and translates pointer and keyboard events. It leaves browser
  focus, viewport and tab selection alone. Retina pixels are reduced
  locally to CSS size. The coordinate space matches the CSS viewport.
- [bridge.py](bridge.py) serves one session with independent frame and action
  connections. Input is off by default. With `--enable-input` the operations are
  CLICK, MOVE and DRAG. Top-level document replacement, resizing or a binding mismatch stops
  the session. The event trace never decides whether to retry.
- The Go CLI owns profiles, inference, 0–999 conversion, task links and the
  journal. Switching model or effort only changes its private `--config`.

## Slow captures

During streaming, the bridge allows 2.5 seconds for the first frame read.
If a CDP reply times out, it retries the complete read once on the same
connection with the same frame sequence. It rechecks the original binding
before and after capturing a new image. The new capture gets its own start
timestamp. Late replies are ignored by request ID. Navigation events still
invalidate the binding.

Pacing and both attempts share a 5.6-second window for CDP reads, leaving
time for conversion and transfer within the Go feed's 6.2-second deadline.
Each timeout writes a `captureTimeout` record in `device.jsonl` with the
sequence, attempt, CDP method, elapsed milliseconds and retry decision.
An exhausted deadline, lost connection, invalid image or changed binding
ends the stream. The bridge never reuses pixels or retries an input.

## Keyboard input

Pass `--enable-input --enable-keyboard` to the bridge to also advertise
TEXT and PRESS to an updated client. The Go CLI still takes `--enable-input`.
The input hello lists the supported editing and navigation keys and the
256-character limit. Old pointer-only clients can omit the bridge's keyboard
flag. An explicit episode scope must fit the advertised capabilities.

TEXT calls CDP `Input.insertText` on the current focus. PRESS sends one
page-local key down and up. Neither operation selects an element, moves the
cursor, changes the system clipboard or sends a macOS shortcut. Verify
focus, text and submission on separate frames. The device trace stores
character counts. Screenshots and model prompts can contain visible text.
Navigation inside an embedded frame and changes to the XP URL fragment
leave the outer XP document bound. The frame ID, loader, origin, path,
query, viewport and scale must still match.

## Pointer playback

The bridge reports a virtual CSS cursor in each READY reply. Each session
starts at the viewport center. Subsequent gestures start at the last
position delivered to CDP. Preflight never injects a move. The Go client
sends timestamped approach and held paths plus button delays in one
dispatch. The bridge validates the complete gesture before playing it,
skips stale samples and releases on cancellation. Upgrade the client and
bridge together when moving from input-action-v1.

CDP injects events in the bound tab. The physical Mac pointer stays in
place. The bridge draws no cursor on captured pixels. Compare READY and
dispatch records in `device.jsonl` with the separate DOM event trace to
inspect timing. Event delivery alone cannot verify a drop.

## Setup

Use Python 3.10+ with Pillow and websockets (tested with the versions in
[requirements.txt](../requirements.txt)). Run commands from the repository
root. Follow the local Arc and [guide](../../../.agents/skills/realtime-action-guide-authoring/SKILL.md)
rules. Use an authorized existing tab ID in `TAB`. Select only the intended
tab. Do not open another window. Keep CDP local.

```sh
umask 077
ROOT="${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/Tools/realtime-action"
mkdir -p "$ROOT/tmp"
D=$(mktemp -d "$ROOT/tmp/d-XXXXXX")
BRIDGE=tools/realtime_action/arc_bridge/bridge.py
curl -fsS --max-time 3 http://localhost:9222/json/version >/dev/null
python3 -B "$BRIDGE" --target "$TAB" --output "$D/start"
```

Without `--socket` the program writes a single capture and exits. Use
`first.png` as the source for an unmarked model-size preview. Review
the starting state and obtain approval for the guide before an episode.
The optional `--binding` links the inspected tab, loader, URL, viewport and
scale to the new device. It does not freeze the pixels.

## Run independently

Start the device in one terminal. Keep the socket path short enough for
the host's Unix socket implementation. The parent directory must be
private (0700). The listener creates its own socket (0600).

```sh
python3 -B "$BRIDGE" --target "$TAB" --socket "$D/device" \
  --binding "$D/start/binding.json" --output "$D/arc"
```

After the listening event, use a second terminal with the **same** `D`.
Set `CONFIG` and `EPISODE` to private absolute paths. This example is
read-only. For approved interaction add `--enable-input` to the device,
the check and the runner. Both processes must independently opt in.

```sh
go build -o "$D/realtime-action" ./cmd/realtime-action
"$D/realtime-action" --check --device-socket "$D/device" \
  --config "$CONFIG" --episode "$EPISODE" --task-name "Inspect the view"
"$D/realtime-action" --device-socket "$D/device" --fps 15 \
  --config "$CONFIG" --episode "$EPISODE" --task-name "Inspect the view" --out "$D/go"
```

Use a fresh directory and socket per session. For a continuation pass
`--parent-journal` with the last closed journal ID in place of the task
name. To stop an active episode, create `$D/go/STOP`. The device exits
when the client disconnects. It never starts or restarts the client.
A new standalone device can also be stopped with Ctrl+C.

The device writes a snapshot, binding and private `device.jsonl` in
its new output directory. Use the owner's `tmp` directory for disposable
captures and `data` for retained evidence. Go stores its own permanent
journal via the `--out` link. Inspect the negotiated device, effective
scope, per-stage tools, inputs and receipts there. Verify game effects
separately after the episode.

## Offline validation

```sh
go test ./internal/devicesocket ./internal/evidencehttp ./internal/realtime
go build -o "$D/realtime-action" ./cmd/realtime-action
REALTIME_ACTION="$D/realtime-action" python3 -B -m unittest discover -s tools/realtime_action/arc_bridge -v
```

A separate process test uses a synthetic CDP server and a Python client
without Go. The CLI tests use synthetic surfaces and a local scripted HTTP
model. They exercise the real CLI, continuous MOVE → CLICK → DRAG playback,
button timing, concurrent transport, cancellation and the journal
without connecting to Arc or a live inference provider.
