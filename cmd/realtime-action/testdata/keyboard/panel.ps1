# Isolated WinForms input surface for signed-in Windows acceptance.
# It consumes only its own window events. No screen reader or input driver.
param(
    [Parameter(Mandatory)][ValidateSet('mixed','chord','hold','text','cancel','suite',
        'mod-shift','mod-ctrl','mod-both','mod-suite')][string]$Scenario,
    [Parameter(Mandatory)][ValidatePattern('^stream-accept-[0-9]+$')][string]$RunName,
    [switch]$FormChild,
    [ValidatePattern('^[0-9a-f]{32}$')][string]$ResultId
)

$ErrorActionPreference = 'Stop'
$modified = $Scenario.StartsWith('mod-')
$suite = $Scenario -in @('suite','mod-suite')
$lifetime = if ($suite) { 300000 } else { 103000 }
if (!$FormChild) {
    # A separate normal process gives the panel its own bindable PID when
    # launched by a hidden, finite WindowsAgent PowerShell invocation.
    $ResultId = [Guid]::NewGuid().ToString('N')
    $out = Join-Path $env:TEMP ($ResultId + '.json')
    try {
        $options = @('-NoLogo','-NoProfile','-NonInteractive','-File',('"' + $PSCommandPath + '"'),
            '-Scenario',$Scenario,'-RunName',$RunName,'-FormChild','-ResultId',$ResultId)
        $child = Start-Process -FilePath (Join-Path $PSHOME 'powershell.exe') -ArgumentList $options -WindowStyle Normal -PassThru
        if (!$child.WaitForExit($lifetime + 7000) -or $child.ExitCode -ne 0) { throw 'Panel did not exit cleanly' }
        $report = Get-Content -LiteralPath $out -Raw | ConvertFrom-Json
        if ($report.pid -ne $child.Id) { throw 'Unexpected panel PID' }
        $report | ConvertTo-Json -Depth 5 -Compress
    } finally {
        if (Test-Path -LiteralPath $out) { Remove-Item -LiteralPath $out -Force }
    }
    exit
}
if (!$ResultId) { throw 'Missing result ID' }
$out = Join-Path $env:TEMP ($ResultId + '.json')
$advance = $null
$ready = $null
if ($suite) {
    # Manually advance between independent, detached episodes without
    # leaving the test window. Neither event supplies any input or answer.
    $cases = if ($modified) { @('mod-shift','mod-ctrl','mod-both') } else { @('mixed','chord','hold','text','cancel') }
    $script:position = 0
    $script:Scenario = $cases[0]
    $tag = "Local\$RunName-$PID"
    $advance = [Threading.EventWaitHandle]::new($false, 'AutoReset', "$tag-next")
    $ready = [Threading.EventWaitHandle]::new($false, 'AutoReset', "$tag-ready")
}
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class PanelFocus {
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("kernel32.dll")] public static extern IntPtr GetConsoleWindow();
}
'@
[Windows.Forms.Application]::EnableVisualStyles()
$form = New-Object Windows.Forms.Form
$form.Text = $RunName
$form.StartPosition = 'Manual'
$form.FormBorderStyle = 'None'
$form.Bounds = [Windows.Forms.Screen]::PrimaryScreen.Bounds
$form.TopMost = $true
$form.KeyPreview = $true
$form.BackColor = [Drawing.Color]::FromArgb(248,248,248)
$display = New-Object Windows.Forms.Label
$display.AutoSize = $false
$display.UseMnemonic = $false
$display.Size = New-Object Drawing.Size([int]($form.Width * 0.50), [int]($form.Height * 0.40))
$display.Location = New-Object Drawing.Point([int]($form.Width * 0.25), [int]($form.Height * 0.30))
$display.TextAlign = 'MiddleCenter'
$display.Font = New-Object Drawing.Font('Segoe UI', [single]($form.Width / 24), [Drawing.FontStyle]::Bold)
$display.ForeColor = [Drawing.Color]::White
$display.BackColor = [Drawing.Color]::RoyalBlue
$display.Text = if ($Scenario -eq 'mixed') { 'START' } else { 'READY' }
$form.Controls.Add($display)

# Keep the desktop compositor producing frames on an otherwise static panel.
$pulse = New-Object Windows.Forms.Panel
$pulse.Size = New-Object Drawing.Size(28,28)
$pulse.Location = New-Object Drawing.Point(64,64)
$pulse.BackColor = $form.BackColor
$form.Controls.Add($pulse)

$events = New-Object 'System.Collections.Generic.List[string]'
$pressed = New-Object 'System.Collections.Generic.HashSet[string]'
$elapsed = [Diagnostics.Stopwatch]::StartNew()
$script:firstDigit = $true
$script:downAt = $null
$script:duration = $null
$script:shifted = $false
$script:count = 0
$script:own = 0
$script:console = 0
$script:other = 0
$reports = New-Object 'System.Collections.Generic.List[object]'
# Compare only events received by this form. The Windows invocation's
# receipt and the model's decisions are unavailable to the test surface.
$expected = @{
    'mod-shift' = 'down ShiftKey|down Left SHIFT|up Left SHIFT|up ShiftKey'
    'mod-ctrl' = 'down ControlKey|down Left CTRL|up Left CTRL|up ControlKey'
    'mod-both' = 'down ControlKey|down ShiftKey|down Right CTRL+SHIFT|up Right CTRL+SHIFT|up ShiftKey|up ControlKey'
}
function Save-MouseEvent($edge, $eventArgs) {
    $mask = [Windows.Forms.Control]::ModifierKeys
    $mods = @(
        if ($mask -band [Windows.Forms.Keys]::Control) { 'CTRL' }
        if ($mask -band [Windows.Forms.Keys]::Shift) { 'SHIFT' }
        if ($mask -band [Windows.Forms.Keys]::Alt) { 'ALT' }
    )
    $events.Add("$edge $($eventArgs.Button) $($mods -join '+')")
    if (!$display.ClientRectangle.Contains($eventArgs.Location)) { $events.Add('outside') }
}
function Save-PanelEvents {
    $reports.Add([PSCustomObject]@{
        scenario = $script:Scenario
        events = $events.ToArray()
        held = @($pressed)
        durationMs = $script:duration
        shifted = $script:shifted
        textUnits = $script:count
    })
}
$display.Add_MouseDown({
    if ($modified) { Save-MouseEvent 'down' $_ }
})
$display.Add_MouseUp({
    if ($modified) { Save-MouseEvent 'up' $_; return }
    $events.Add('mouse ' + $_.Button)
    if ($Scenario -eq 'mixed' -and $_.Button -eq 'Left' -and $display.Text -eq 'START') {
        $display.Text = '0'
    } else {
        $display.Text = 'UNEXPECTED'
    }
})
$form.Add_KeyDown({
    $k = $_.KeyCode.ToString()
    if ($k -eq 'Escape') { $form.Close(); return }
    if ($Scenario -eq 'text') { return }
    if ($modified) {
        $events.Add('down ' + $k)
        [void]$pressed.Add($k)
        return
    }
    if ($k -notin @('D7','D9','Back','ShiftKey','A','W')) { $form.Close(); return }
    $events.Add('down ' + $k)
    if (!$pressed.Add($k)) { return }
    if ($Scenario -eq 'mixed' -and $display.Text -match '^[0-9]+$') {
        $digits = $display.Text
        if ($k -eq 'Back') {
            $display.Text = if ($digits.Length -le 1) { '0' } else { $digits.Substring(0, $digits.Length-1) }
        } elseif ($k -in @('D7','D9')) {
            # Fault injection in the disposable editor. The first digit
            # has an unexpected visible effect. No key is sent by the form.
            $digit = if ($script:firstDigit) { '6' } else { $k.Substring(1) }
            $script:firstDigit = $false
            $display.Text = if ($digits -eq '0') { $digit } else { $digits + $digit }
        }
        $events.Add('display ' + $display.Text)
    }
    if ($Scenario -eq 'chord' -and $k -eq 'A') {
        $script:shifted = $_.Shift -and $pressed.Contains('ShiftKey')
    }
    if ($Scenario -in @('hold','cancel') -and $k -eq 'W') {
        $script:downAt = $elapsed.ElapsedMilliseconds
        $script:shifted = $_.Shift -and $pressed.Contains('ShiftKey')
        $display.Text = 'HOLDING'
    }
})
$form.Add_KeyUp({
    if ($Scenario -eq 'text') { return }
    $k = $_.KeyCode.ToString()
    if ($modified) {
        $events.Add('up ' + $k)
        [void]$pressed.Remove($k)
        if ($pressed.Count -eq 0) {
            $ok = ($events -join '|') -ceq $expected[$Scenario] -and
                [Windows.Forms.Control]::MouseButtons -eq [Windows.Forms.MouseButtons]::None -and
                [Windows.Forms.Control]::ModifierKeys -eq [Windows.Forms.Keys]::None
            $display.Text = if ($ok) { 'PASSED' } else { 'UNEXPECTED' }
        }
        return
    }
    if (!$pressed.Remove($k)) { return }
    $events.Add('up ' + $k)
    if ($k -eq 'W' -and $null -ne $script:downAt) {
        $script:duration = $elapsed.ElapsedMilliseconds - $script:downAt
    }
    if ($pressed.Count -ne 0) { return }
    if ($Scenario -eq 'chord' -and $script:shifted) { $display.Text = 'SHIFT A' }
    if ($Scenario -in @('hold','cancel') -and $null -ne $script:duration) {
        $display.Text = 'RELEASED'
    }
})
$form.Add_KeyPress({
    if ($Scenario -ne 'text' -or [char]::IsControl($_.KeyChar)) { return }
    if ($script:count -eq 0) { $display.Text = '' }
    if ($script:count -ge 16) { $form.Close(); return }
    $display.Text += $_.KeyChar
    $script:count++
})

$clock = New-Object Windows.Forms.Timer
$clock.Interval = 23
$clock.Add_Tick({
    $win = [PanelFocus]::GetForegroundWindow()
    if ($win -eq $form.Handle) {
        $script:own++
    } elseif ($win -eq [PanelFocus]::GetConsoleWindow()) {
        $script:console++
        if ($script:console -in @(8,24) -and !$events.Count -and !$script:other -and !$script:count) {
            $form.Activate()
        }
    } else {
        $script:other++
    }
    if ($pulse.BackColor.R -eq 248) { $pulse.BackColor = [Drawing.Color]::FromArgb(235,235,235) }
    else { $pulse.BackColor = $form.BackColor }
    if ($suite -and $advance.WaitOne(0)) {
        if ($win -ne $form.Handle -or $pressed.Count -ne 0 -or $script:position + 1 -ge $cases.Count -or
            ($modified -and $display.Text -ne 'PASSED')) {
            $form.Close()
            return
        }
        Save-PanelEvents
        $script:position++
        $script:Scenario = $cases[$script:position]
        $events.Clear()
        $script:downAt = $null
        $script:duration = $null
        $script:shifted = $false
        $script:count = 0
        $display.Text = 'READY'
        $display.Refresh()
        [void]$ready.Set()
    }
    if ($elapsed.ElapsedMilliseconds -ge $lifetime) { $form.Close() }
})
$form.Add_Shown({
    $form.Activate()
    $form.Text = $RunName
    $clock.Start()
})
try {
    [void]$form.ShowDialog()
    Save-PanelEvents
    [PSCustomObject]@{
        pid = $PID
        cases = $reports.ToArray()
        own = $script:own
        console = $script:console
        other = $script:other
    } | ConvertTo-Json -Depth 5 -Compress | Set-Content -LiteralPath $out -Encoding UTF8
} finally {
    if ($suite) { $advance.Dispose(); $ready.Dispose() }
    $clock.Dispose()
    $display.Font.Dispose()
    $form.Dispose()
}
