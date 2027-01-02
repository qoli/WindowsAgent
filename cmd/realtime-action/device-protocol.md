# Local device protocols

A device runs independently. It supplies fresh full frames and, if authorized,
performs literal pointer or keyboard input. The ordinary Go [episode runner](README.md)
owns inference, profiles, target selection, normalized coordinate conversion,
the pinned turn, dispatch and the journal. Device processes receive no model
settings, task text or credentials. See the [Arc implementation](../../tools/realtime_action/arc_bridge/README.md).

## Transport and trust

Use a short absolute Unix socket path in a trusted private directory (0700).
The device binds a new socket (0600) without replacing an existing entry.
One device instance accepts one session. The filesystem and the local user
account are the trust boundary. A local process running as the same user can
read frames or issue commands if it can connect. Only expose the intended
surface. Never forward this socket, publish a listener or reuse a stale path.

Run the client with `--device-socket`. The client opens the frame connection
first. A separate action connection is opened only for an input episode.
Each connection carries UTF-8 JSON objects terminated by LF, at most 16384
bytes per line including LF. Use the exact keys and casing shown, no
duplicates or nulls. Omit absent optional fields. A frame header is followed
immediately by its raw pixels. There is no extra delimiter after the bytes.
No pipelining on either connection. The two connections run concurrently.

The first line on each connection selects the protocol and version. A peer
accepts by echoing the version and identity. Close on mismatch. Session,
device and reader identifiers are 1–96 ASCII letters, digits, underscores
or hyphens. Use a new reader ID per attachment. Both channels must identify
the same device, session and reader. A version change requires an explicit
implementation on each side. There is no negotiation by retry.

## frame-stream-v1

Client hello (`input` is omitted for read-only sessions, `fps` is 1–30)

```json
{"protocol":"frame-stream-v1","session":"run_example","fps":15,"input":true}
```

Device response

```json
{"protocol":"frame-stream-v1","session":"run_example","device":"sample","readerId":"reader_xyz","format":"BGRX32-bottom-up"}
```

After any action handshake, the client continuously requests frames, starting
with `{"next":1}`. For each request the device must begin one new acquisition
**after receiving the request** and pace captures to the requested rate.
Reply with a header like this followed by the pixel bytes. The example
digest is for four zero bytes.

```json
{"sequence":1,"epoch":1,"width":1,"height":1,"capturedNs":1800000000000000000,"sha256":"df3f619804a92fdb4057192dc43dd748ea778adc52bc498ce80524c014b81119"}
```

- The positive sequence equals the requested cursor, increasing by one even
  for identical pixels. `capturedNs` is the local host's Unix time in integer
  nanoseconds at the start of capture. The client checks freshness against
  the request and header arrival. Both processes run on the same host.
- Width and height are positive, at most 4096 × 2160 total pixels. Rows run
  from bottom to top with no padding. Each pixel occupies four bytes in
  B, G, R, unused order. Send exactly `width * height * 4` bytes. Compute
  lowercase hexadecimal SHA-256 over those very bytes.
- A positive epoch binds the surface, foreground and dimensions. Increment
  it on every transition, even A → B → A. Refuse old-epoch input, including
  transitions during a gesture. If the permitted surface becomes unavailable
  or the provider cannot represent a transition, release held buttons and
  terminate. Arc binds one document and viewport for its session.
- Go continuously replaces the latest verified sample. It pins the fourth
  Stability frame for Observe, Decide and all Locate requests. A new epoch
  revokes outstanding work. A change of pixels alone is recorded. A barrier
  after a receipt or WAIT discards the old slot and any in-flight capture.

## input-action-v2

The client opens the second connection at the same path. Input must also
be enabled at the device. Upgrade both ends for input. The v1 action
format lacks the approach trajectory and button timing, so a v2 client
rejects a v1 peer. Read-only devices still use frame-stream-v1 alone.

```json
{"protocol":"input-action-v2","session":"run_example","readerId":"reader_xyz"}
{"protocol":"input-action-v2","session":"run_example","device":"sample","readerId":"reader_xyz","operations":["CLICK","MOVE","DRAG"]}
```

Advertise only supported operations. V2 supports a nonempty subset of
`MOVE`, `CLICK`, `RIGHT`, `DRAG`, `TEXT`, `PRESS`. No modifiers, chords or
long holds. Keyboard capability fields are optional for pointer-only devices
and must be omitted in that case. An implicit
desktop grant becomes exactly the advertised set on the visible surface.
An explicit scope remains unchanged and must be completely supported.
The Go manifest records the effective scope. Offline `--check` opens no
connection and cannot establish device capabilities.

Each request has a new positive integer ID, starting at 1. Echo it in every
reply. The following example alternates client requests and device replies.
The independent frame channel has advanced through frame 7. This small
example uses a short approach and a 32 ms linear drag.

```json
{"type":"preflight","id":1,"op":"DRAG","epoch":1,"sequence":4}
{"id":1,"state":"READY","cursor":[110,80],"cursorSource":"virtual"}
{"type":"dispatch","id":2,"op":"DRAG","epoch":1,"sequence":7,"from":[120,80],"approach":[[0,110,80],[8000,115,80],[16000,120,80]],"pressDelayMs":40,"to":[400,210],"drag":[[0,120,80],[16000,260,145],[32000,400,210]],"releaseDelayMs":16}
{"id":2,"state":"ACCEPTED"}
{"id":2,"state":"COMPLETED"}
```

Preflight checks capability and binding without sending input. Pointer READY
includes the current released cursor and its source. A `native` device
samples the actual cursor. A `virtual` device owns a session-local position
and documents its initial value. All positions are integer frame pixels
with top-left origin and exclusive bounds (width, height).

Dispatch requires a matching preflight and a newer frame on the same
epoch. The cited frame must have been delivered, but newer frames can
already have arrived. Consume the preflight once. Validate all fields,
both paths, the cursor origin and the live binding before playback. Abort
on a stale origin or binding. Report ACCEPTED before sending input.

### Keyboard extension

A device offering PRESS includes `pressKeys` with distinct supported Key_*
names. A device offering TEXT includes `maxTextChars` in 1–256. Both fields
belong only to the input hello and must match its operations. A pointer-only
peer can keep using the original handshake. Older strict clients reject the
extended reply, so enable it only with a compatible client.

```json
{"protocol":"input-action-v2","session":"run_example","device":"sample","readerId":"reader_xyz","operations":["CLICK","TEXT","PRESS"],"pressKeys":["Key_Enter","Key_Backspace"],"maxTextChars":256}
{"type":"preflight","id":1,"op":"TEXT","epoch":1,"sequence":4}
{"id":1,"state":"READY"}
{"type":"dispatch","id":2,"op":"TEXT","epoch":1,"sequence":5,"text":"Example"}
{"id":2,"state":"ACCEPTED"}
{"id":2,"state":"COMPLETED"}
{"type":"preflight","id":3,"op":"PRESS","epoch":1,"sequence":9}
{"id":3,"state":"READY"}
{"type":"dispatch","id":4,"op":"PRESS","epoch":1,"sequence":10,"key":"Key_Enter","holdMs":60}
{"id":4,"state":"ACCEPTED"}
{"id":4,"state":"COMPLETED"}
```

Keyboard requests use the same epoch, fresh frame and receipt rules. Omit
cursor, point, path and button fields. TEXT inserts 1–maxTextChars Unicode
scalar values excluding NUL into the current focus. Never log the payload.
PRESS holds one advertised key for 60 ms and always releases it, including
on cancellation. Focus selection and submission are separate model decisions.

### Pointer playback

Go samples the [shared pointer motion](../../internal/pointermotion/motion.go)
and sends one complete gesture. Devices play the supplied samples and
delays using a local monotonic clock. No spring solver or model-specific
timing setting is needed on the device.

- Every dispatch has `from` and an unpressed `approach` from the READY
  cursor to `from`. MOVE ends there with the buttons up.
- CLICK, RIGHT and DRAG wait `pressDelayMs` after the approach, then press
  at `from`. RIGHT uses the right button. The others use the left button.
- CLICK and RIGHT hold for `releaseDelayMs` from button down and release
  in place. The current Go defaults are 40 ms before pressing and 60 ms held.
- Only DRAG includes `to` and a held `drag` from `from` to `to`. The held
  clock starts after button down. Wait `releaseDelayMs` (currently 16 ms)
  after reaching the destination, then release there. Both button delays
  are integers in 1–1000 ms. Omit both for MOVE.
- Each path contains 1–192 `[elapsedUs,x,y]` samples. Integer microseconds
  are relative to the start of that phase. The first sample is the origin
  at zero. Subsequent times increase strictly through at most 2,000,000 µs.
  Each axis stays between its previous coordinate and the requested end.
  The last position must equal the requested end. A stationary approach
  needs only the origin. A held path lasts at least 32,000 µs even for a
  stationary drag. Its final timestamp encodes the resolved travel time.
- Skip expired intermediate samples when late, always deliver the endpoint,
  and preserve press and release delays. Keep processing cancellation during
  motion and waits. One gesture has one acceptance and one terminal reply.

### Receipts and cancellation

- A terminal reply is COMPLETED, CANCELLED or FAILED. A failure can report
  a short stable identifier such as `{"id":2,"state":"FAILED","code":"ACTION_FAILED"}`.
  Completion means delivery only. Go checks the effect on subsequent frames.
- On cancellation Go half-closes the request side and allows up to three
  seconds for cleanup. Stop playback promptly, release any held button
  even on failure, then acknowledge cancellation. An incomplete, mismatched
  or uncertain dispatch terminates the episode. Never resend it.
- The client bounds handshakes and preflights to six seconds and dispatch
  to eight seconds. Frame pulls have the feed deadline. On malformed input,
  timeout or disconnection, close the channels and release resources.
