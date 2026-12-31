# Qwen4 Live Inspector

Run from the repository root with one or more private [episode output
directories](../realtime-action/README.md). Wait for the runner to create
`manifest.json` before attaching.

```sh
go run ./cmd/qwen4-inspector "$OUT" "$PREVIOUS_OUT"
```

Open the printed loopback URL on the same machine. Keep the full URL
private. Stop the inspector with Ctrl+C. This has no effect on the runner.
The viewer creates no additional store and has no control endpoints.

- **Replay** follows new journal events over SSE. Select a turn or stage
  to stop following, then use 回到最新 to resume. Playback advances one
  frame every 1.7 seconds. Times are journal offsets. The unmarked source
  frame is displayed with the configured vision dimensions and an optional
  proposal marker. Receipts confirm delivery only. Proof is a separate frame.
- **Guide** reads the configuration snapshot from the manifest, verifies
  SHA-256 over the original guide string, and compares goal, guide and
  visible condition across episodes. It never reopens the episode source.
- **Performance** summarizes recorded inference requests. A missing
  assessment leaves the stream open and cannot establish liveness.

Rebuild the [Go runner](../realtime-action/README.md) for trace version 2.
The manifest also identifies the episode source path. Each inference.start
records the prompt and requested limit before Ask. The completed turn stores
the same prompt in tokenBudgets even on truncation. Verification.prompt
records the independent verification text returned by the inference path.
These are the text prompts before tokenizer framing. Progress records share
the next durable journal sync. Frames and responses become available at turn
completion. Old runs without prompts are displayed without reconstruction.

Treat the entire output directory as private. Prompts include screen text,
instructions and history. Unparsed decisions and literal TEXT values remain
redacted. Truncated read and locate text is shown only when decodable.
