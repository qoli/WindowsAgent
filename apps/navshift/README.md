# Navshift

Navshift is a controller-first Windows interaction layer. The current milestone
contains the native HUD foundation: a click-through, non-activating Win32
overlay rendered with Direct2D and DirectWrite, plus DualSense-driven boxed
navigation and mouse interaction testing.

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

With the connected Sony DualSense controller, D-pad moves the synthetic selected
box and immediately warps the real Windows cursor to its center. The right stick
fine-adjusts that real cursor. A injects one left click and B injects one right
click at the current cursor position. Each injection fails explicitly if Windows
does not accept every event.

Y currently reports refresh intent only; it does not launch OmniParser yet.
OmniParser v2 capability has been validated independently, and its parsed-content
adapter now emits the same neutral `UiSnapshot` contract as the synthetic adapter.
See [the validation report](docs/omniparser-v2-validation.md).

`--duration-ms N` is available for finite test runs. Without it the HUD stays
open until the process is closed. DirectInput 8 with an attached Sony controller
is the only controller source; missing or ambiguous devices fail explicitly and
do not switch providers.

This milestone does not yet connect Y to capture/inference/snapshot replacement.
It also does not implement App Mode switching or Game Mode.
