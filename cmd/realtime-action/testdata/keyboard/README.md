# Signed-in keyboard fixture

[`panel.ps1`](panel.ps1) is a disposable full-screen Windows Forms window.
It reacts to its own events and reports them on close. It cannot inject
input or read any other window. A subtle pulse outside the target keeps
the compositor active. The desktop must be available for the test.
Use a private output directory outside the checkout.

## Run one case

1. Start a fresh instance in the signed-in session with Windows PowerShell
   5.1, an input scenario from [cases.json](cases.json) or
   [modified-clicks.json](modified-clicks.json) and a unique window title
   such as `-Scenario mixed -RunName stream-accept-123456`. Keep the parent
   invocation open. Escape closes the form. It also closes after 103 seconds.
2. Use the maintained capture helper. Require the correct title, foreground
   child PID and executable path, an unmatched Rule and a 2560×1440 primary
   screen. Abort if the desktop is busy or any identity is ambiguous.
3. Copy just that case to a private episode document and add one entry to
   `scope.foregrounds` using the captured executable, PID and path.
   The case files deliberately omit this required binding. Never authorize
   PowerShell in general. Use the [Go check and run commands](../../README.md#check-and-attach)
   with a finite Evidence recording and the same selected model profile.
   Enable input only for a case with a positive action budget.
4. For `cancel`, create `STOP` in the episode directory while the accepted
   hold is running. Expect a halt, no successful receipt and terminal
   cancellation for that invocation. Use the separate read-only `release`
   case on the same still-open form after checking its identity again.
   Never replay the hold to resolve an uncertain outcome.
5. Close only the test window. Compare its report with the invocation IDs,
   ordered keys, durations, release events and the model's readings and
   independent verdict. Check reader detachment and stop only the recording
   owned by this trial. Do not publish screenshots, paths or run metadata.

## Test a modified click

Use `-Scenario mod-suite` to run `mod-shift`, `mod-ctrl` and `mod-both` in
that order, or use one case name to test just that case. Use the reset
procedure below only between detached episodes. The panel independently
records the events it receives.

| Case | Mouse down and up | Keys released after mouse up |
| --- | --- | --- |
| `mod-shift` | Left with Shift | Shift |
| `mod-ctrl` | Left with Control | Control |
| `mod-both` | Right with Control and Shift | Shift, then Control |

The templates assume standard physical keys. When preparing the private
case, the Harness writes the final physical names for the desktop in
both the fixed command and `scope.modifiedClicks`. Do this once before
running `--check`. Keep mapping information out of the episode.

The central rectangle, one combination and one input per case are test
choices. They make accidental extra inputs easy to detect. A task may
authorize multiple combinations, other operations and more actions.
The panel accepts only the complete ordered event sequence with both
mouse edges over the label and no held buttons or modifiers at the end.
Incorrect mouse events, a missing key-up or a wrong order cannot produce
the required `PASSED` transition. Check the entire event list on close too.

## Keep one foreground for the suite

Use `-Scenario suite` to run mixed, chord, hold, text and cancel in that
order in the same disposable process. The suite expires after five
minutes. For each case, check the same foreground on a new capture, start
a new episode with its own grants and wait for reader detachment. Run
release after cancel on the same label without advancing. Preserve the
original desktop foreground identity and check it again after cleanup.

Between completed cases, the test owner can advance one page from a
background PowerShell file in the same Windows session. Set `$RunName`
and `$PanelId` from the verified test window. The local events only reset
the test surface. Do not change the page during an episode, with any keys
held, or while a delivery outcome is uncertain.

```powershell
$tag = "Local\$RunName-$PanelId"
$next = [Threading.EventWaitHandle]::OpenExisting("$tag-next")
$ready = [Threading.EventWaitHandle]::OpenExisting("$tag-ready")
try {
    if (!$next.Set() -or !$ready.WaitOne(3500)) { throw 'No reset acknowledgement' }
} finally {
    $next.Dispose()
    $ready.Dispose()
}
```

## Fixed guide review

| Review item | Decision before launch |
| --- | --- |
| Observation | Qwen4 reads the complete central label, retaining digit order, case and Chinese characters. Unclear readings stay unknown. |
| Goal | Each case names its visible end state. Stop immediately on that state, even at the beginning. Cancellation also requires separate lifecycle and key-up evidence. |
| Plan | In the editor, open START only when visible. Preserve a correct prefix, remove an incorrect suffix one key at a time, then complete the number. The other cases each have one independent input opportunity. |
| Point of interest | Only the central blue panel belongs to the test. Its pulse is irrelevant. An unbound surface or lost focus invalidates the proposal. |
| Action | The mixed case restricts clicks to the center and allows three physical keys. Each modifier case permits a single exact combination on the central panel. Other cases allow a specific chord, timed hold, Unicode text or no input. |
| Verification | After each receipt Qwen4 reads a new frame. An editor change should shorten the wrong suffix or lengthen the correct prefix. Other cases require the full target label. A receipt alone establishes no visual result. |
| Recovery | The first digit in the disposable editor deliberately appears as 6. Backspace can remove one wrong digit on visible evidence. No speculative retry. Wait once on an unchanged effect, then hand off. The mixed budget covers opening, two attempts at a digit, one correction and the remaining digit. |
| Handoff | Unknown, blocked, conflicting or exhausted cases stop. Preserve the last reading, any pending effect and the actual dispatch state. A cancelled trial can only be followed by a separate read-only check. |

The reading question stands alone. The guide body repeats the decision
criteria. In the editor, a lone zero is empty. A wrong suffix requires
deletion, a correct incomplete prefix allows one digit, and the exact
target ends the episode. This gives progress after the single injected
fault. The guide never supplies a current observation or a location.
A repeated READY after delivery triggers a wait, then handoff. A blocked
proposal gives no evidence of an effect. A second veto stops the episode.
For the text case, a missing character or incorrect case fails the exact
condition. HOLDING and RELEASED have different outcomes. The release
case grants no input. No case needs persistent task memory or a second
decision maker.

For each modifier case, the only progress is `READY` becoming `PASSED`.
Qwen4 reads the label, chooses the command, locates the visible target
and checks a new frame. Initial `PASSED` needs zero input. After a
delivery, unchanged `READY` permits one wait. Another unchanged reading,
`UNEXPECTED`, occlusion, unknown state or veto requires handoff.
The one-action budget forbids a second attempt. The normal path uses
two decisions and the wait path uses three, both within five. The
independent proof checks for exactly `PASSED`. The panel trace checks
event order separately, without supplying facts or choices to Qwen4.
