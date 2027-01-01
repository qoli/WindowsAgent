# Local device protocols v1

A device runs independently. It supplies fresh full frames and, if authorized,
performs literal native-pixel input. The ordinary Go [episode runner](README.md)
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

## input-action-v1

The client opens the second connection at the same path. Input must also
be enabled at the device.

```json
{"protocol":"input-action-v1","session":"run_example","readerId":"reader_xyz"}
{"protocol":"input-action-v1","session":"run_example","device":"sample","readerId":"reader_xyz","operations":["CLICK","MOVE","DRAG"]}
```

Advertise only supported operations. V1 supports a nonempty subset of
`MOVE`, `CLICK`, `RIGHT`, `DRAG`. No keyboard or modifiers. An implicit
desktop grant becomes exactly the advertised set on the visible surface.
An explicit scope remains unchanged and must be completely supported.
The Go manifest records the effective scope. Offline `--check` opens no
connection and cannot establish device capabilities.

Each request has a new positive integer ID, starting at 1. Echo it in every
reply. The following example alternates client requests and device replies.
The independent frame channel has advanced through frame 7.

```json
{"type":"preflight","id":1,"op":"DRAG","epoch":1,"sequence":4}
{"id":1,"state":"READY"}
{"type":"dispatch","id":2,"op":"DRAG","epoch":1,"sequence":7,"from":[120,80],"to":[400,210],"durationMs":350,"motion":"spring"}
{"id":2,"state":"ACCEPTED"}
{"id":2,"state":"COMPLETED"}
```

Preflight checks capability and binding without sending input. Dispatch
requires a matching preflight and a newer frame on the same epoch. Check
the live binding again immediately before input. The cited frame must have
been delivered, but newer frames can already have arrived. Consume a
preflight at most once. Report acceptance before playback.

- `from` is a pair of integer pixels with top-left origin and exclusive
  bounds (width, height). MOVE moves there, CLICK presses and releases the
  left button there, RIGHT uses the right button.
- Only DRAG includes `to`, `durationMs` (32–2000) and `motion` (linear or
  spring). Press at the source, play the motion while held, arrive at the
  exact destination, then release. Spring uses critically damped motion
  normalized to the endpoint at 2% settling. The device owns sample timing.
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
