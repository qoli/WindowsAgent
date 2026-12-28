# Windows screen annotations

Use the [Windows OSD skill](../../.agents/skills/use-windows-osd/SKILL.md) from a local Codex conversation to point out something on the configured PC. A conversation can draw an arrow, outline an area, attach short labels or show a message. It can update or clear its own layer while the foreground application keeps focus.

This feature works independently of [F9](../windows_intent/README.md), Rules, the event stream and the Action OSD. The two companions share the XML parser, drawing code, local target checks and Mac transport utilities. A standalone annotation does not start a recording or send anything to another conversation.

## Setup

Use a trusted private connection to a signed-in Windows session with the existing Capture Agent, WGC worker, interactive execution and SFTP. Follow [use-windows-pc](../../.agents/skills/use-windows-pc/SKILL.md) including its private PC spec. The Mac client needs the configured clients at `~/.agents/skills/use-windows-pc`, Python 3.10+, Pillow, OpenSSH and the workspace's maintained capture helper under `../gameGuide/tools/pc_screenshot`. Build from the checkout root with the Go version in `go.mod`.

```bash
tools/windows_osd/build.sh
tools/windows_osd/osd.sh install
```

The installer reads the GUI binary back and checks its SHA-256. To update, let existing overlays expire and their hosts exit before running the same commands. The installer checks the installed hash against its receipt and keeps a previous binary when replacing it. No service or scheduled task is required.

To make the skill discoverable outside the checkout, link its directory into the local skill path once, provided that name is free.

```bash
mkdir -p "$HOME/.agents/skills"
ln -s "$PWD/.agents/skills/use-windows-osd" "$HOME/.agents/skills/use-windows-osd"
```

## Use from any local conversation

> 請用 $use-windows-osd 在 Windows 畫面畫箭頭，指出我要看的按鈕。

For manual use inside that conversation, capture once, inspect the returned `image_path` and set `FRAME` to the returned `frame`. Use coordinates measured on **that image**. The numbers below illustrate the XML format.

```bash
OSD="$HOME/.agents/skills/use-windows-osd/scripts/osd"
"$OSD" capture
"$OSD" show --seconds 12 --frame "$FRAME" <<'XML'
<overlay x="40" y="80">
  <text>先看這個數值，再決定是否替換。</text>
  <arrow x1="720" y1="320" x2="820" y2="420">目前數值</arrow>
  <tag x1="790" y1="510" x2="940" y2="560">替換後</tag>
</overlay>
XML
"$OSD" status
"$OSD" clear
```

Use `show --xml FILE` to read a separate document. Each `show` replaces this conversation's entire scene. To remove every mark while keeping the text, send a text-only document. That needs no screenshot. To draw marks alone, omit `text`.

| Element | Contract |
| --- | --- |
| `overlay` | One UTF-8 XML document of at most 4096 bytes. Optional `x` and `y` together give the preferred top-left corner of the message. The default is (12, 82). The renderer avoids marked targets and clamps to screen edges. |
| `text` | Optional first child, at most 180 characters. Use plain text on one line. |
| `tag` | A rectangle from (x1, y1) to (x2, y2). Both dimensions must be at least 6. Area is limited to 30% of the screen. |
| `arrow` | From the label at (x1, y1) to the **tip** at (x2, y2). Any direction, minimum length 20 normalized units. |
| Marks | At most three boxes and arrows combined. Each needs a label of 1–16 characters. At least one message or mark is required. |

Scale each axis independently from 0 to 1000 over the whole primary screen. Round to integers. Escape XML special characters. The parser rejects nested markup, namespaces, extra attributes, directives and control characters. The scene cannot run commands, select another monitor or inject input.

## Runtime contract

`windows-screen-osd-v1` uses the current local `CODEX_THREAD_ID` to derive a separate channel. Identity is supplied by the local Codex process. This prevents accidental cross-thread updates on a trusted workstation. Other software with the same user's privileges shares that trust boundary.

* Mac state is private under `~/.local/state/windowsagent/screen-osd`. Each channel retains only its latest reference JPEG and metadata. `clear` removes them. Expiry hides the Windows layer. It does not erase Desktop conversation history.
* The client commits a bounded request under `%LOCALAPPDATA%\WindowsScreenOSD\<channel>` after staging the XML and optional reference JPEG. Windows verifies both digests and consumes the files. The host is click-through, non-activating and excluded from capture. It exits about five seconds after hiding.
* A scene lasts 1–3600 seconds, 15 by default. On a matching 16:9 viewport Windows chooses three patches per mark from the reference image. It favors detail inside each box or at the arrow tip. Two patches must retain color and edge detail in the same WGC frame, allowing a common shift of at most one native pixel per axis. The drawn coordinates stay fixed. Blank areas alone cannot confirm a target.
* Subsequent checks use the same regions. Each mark can disappear independently. If all fail, text remains visible when supplied. A removed mark needs a new scene to appear again. Verification pixels stay on the PC.
* Inspect the matching request ID, `phase`, `marks`, `requested`, `excluded` and `reason`. A successful draw reports `shown` with `excluded: true`. Only the returned mark count was verified. A mark-only scene can be `suppressed`. `hidden` records expiry or explicit clearing. Treat `failed` and `unconfirmed` as unsuccessful. A launch receipt alone cannot prove a drawing was visible.

## Verification

```bash
go test -race ./internal/osdxml ./internal/screenosd
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/screenosd ./cmd/windows-screen-osd
python3 -B -m unittest discover -s tools/windows_osd
```

On Windows, verify the channel in a signed-in session, draw and replace a scene, check foreground identity and display protection, and confirm expiry and cleanup. A second authorized conversation should start with a distinct channel.
