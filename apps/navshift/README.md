# Navshift

Navshift is a controller-first Windows interaction layer. The current milestone
contains only the native HUD foundation: a click-through, non-activating Win32
overlay rendered with Direct2D and DirectWrite, plus DualSense-driven HUD testing.

## Build on Windows

Use a Visual Studio 2022 Developer PowerShell:

```powershell
cmake -S . -B .build\windows-amd64 -A x64
cmake --build .build\windows-amd64 --config Release
ctest --test-dir .build\windows-amd64 -C Release --output-on-failure
```

## HUD diagnostic

The normal HUD excludes itself from Windows screen capture:

```powershell
.\navshift.exe --demo --log-file C:\absolute\path\navshift-hud.jsonl
```

Visual acceptance requires the explicit diagnostic flag. It never becomes a
silent fallback if capture exclusion fails:

```powershell
.\navshift.exe --demo --allow-capture --log-file C:\absolute\path\navshift-hud.jsonl
```

With the connected Sony DualSense controller, D-pad moves the synthetic selected box,
the right stick moves a HUD-only pointer, and A/B/Y show their interpreted
action in the status panel. These inputs do not inject mouse actions yet.

`--duration-ms N` is available for finite test runs. Without it the HUD stays
open until the process is closed. DirectInput 8 with an attached Sony controller
is the only controller source; missing or ambiguous devices fail explicitly and
do not switch providers.

This milestone does not inject controller input into Windows applications. It
also does not implement ScreenParser, App Mode switching, or Game Mode.
