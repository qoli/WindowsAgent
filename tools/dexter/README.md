# Dexter visual target API

`locate_many(image, *, roi, cursor, targets)` runs on the model host. It
accepts one PIL image and returns native image points for a Rule caller.
It does not access a desktop or inject input. No Windows HTTP listener,
network image upload, or Starlark network permission is added. The current
API is a local Python import and a JSON command-line interface. The calling
application passes the resulting anchors to a compatible Action.

Use a macOS Python environment containing Pillow and the official Dexter
interfaces package (protocol 106, tested with dexter-interfaces 0.1.0).
Start the official Dexter-1 0.8B MLX server on loopback port 18765. Use
the same DEXTER_SERVER_KEY in the client and server environments. Keep the
server alive between calls to avoid model loading on each request.
The model and 30 Hz control rate are checked on connection. The operator
chooses and verifies precision on the server.

The integer ROI is 16:9 in the input image. Right and bottom are exclusive.
Supply a cursor-free frame and a virtual starting point inside the ROI.
Each label identifies one visual instruction. The API shares one connection,
warmup and cropped frame across 1–12 independent Play sessions. Each session
uses the official step player with a virtual cursor and a six-second limit.
An invalid gesture, timeout or protocol error fails the whole batch.
A clean release establishes a candidate point only. Validate it with fresh
Rule evidence before acting. Never replace a failed selection with all items.

## Example

From the repository root, run a read-only prediction on a local frame.

```sh
python tools/dexter/locator.py frame.png --roi 0 0 1600 900 --cursor 800 450 \
  --targets '{"A":"Click the blue crystal","B":"Click the round stone"}'
python -m unittest tools.dexter.test_locator
```

A Python caller can pass `result["anchors"]` directly to the Action's
`inputs.anchors` when its item labels and native geometry match. The result
also reports model, protocol, total elapsed milliseconds, and frame count
and timing per label. Frames are steps on a fixed image. Obtain a new
observation after any change in the application.

See the [inventory Action](../../Rules/PathOfExileSteam.exe/Actions/compact-bottom-row/TASK.md)
for a consumer that can also plan a whole row locally without inference.
