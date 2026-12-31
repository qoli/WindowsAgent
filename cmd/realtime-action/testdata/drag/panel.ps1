# Standalone Windows acceptance surface. Only consume this form's mouse events.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$form = New-Object System.Windows.Forms.Form
$form.Text = 'Realtime Action - Drag'
$form.StartPosition = 'CenterScreen'
$form.FormBorderStyle = 'FixedDialog'
$form.MaximizeBox = $false
$form.ClientSize = [Drawing.Size]::new(900,440)
$form.BackColor = 'White'
$form.Font = [Drawing.Font]::new('Segoe UI',32)
$source = [Drawing.Rectangle]::new(100,150,200,200)
$slot = [Drawing.Rectangle]::new(600,150,200,200)
$state = @{ label = 'READY'; started = $false; moved = $false }
$form.Add_Paint({
    param($sender,$event)
    $g = $event.Graphics
    $done = $state.label -eq 'PASS'
    $tile = if ($done) { $slot } else { $source }
    $ink = if ($done) { [Drawing.Brushes]::Green } else { [Drawing.Brushes]::Black }
    $g.DrawString($state.label,$sender.Font,$ink,380,35)
    $g.FillRectangle([Drawing.Brushes]::RoyalBlue,$tile)
    $g.DrawRectangle([Drawing.Pens]::Black,$source)
    $g.DrawRectangle([Drawing.Pens]::Black,$slot)
})
$form.Add_MouseDown({
    param($sender,$event)
    if ($state.label -ne 'READY') { return }
    $state.started = $event.Button -eq 'Left' -and $source.Contains($event.Location)
    $sender.Capture = $true
})
$form.Add_MouseMove({
    param($sender,$event)
    if ($state.started -and $event.Button -eq 'Left' -and !$source.Contains($event.Location)) {
        $state.moved = $true
    }
})
$form.Add_MouseUp({
    param($sender,$event)
    if ($state.label -ne 'READY') { return }
    $sender.Capture = $false
    $state.label = if ($state.started -and $state.moved -and $event.Button -eq 'Left' -and $slot.Contains($event.Location)) { 'PASS' } else { 'FAIL' }
    $sender.Invalidate()
})
$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = 120000
$timer.Add_Tick({ $form.Close() })
$timer.Start()
try { [void]$form.ShowDialog() } finally { $timer.Dispose(); $form.Dispose() }
