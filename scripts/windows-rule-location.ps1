# Resolve only the installed interactive Capture task. No command or path
# comes from a Rule, a remote guide, or a client-supplied destination.
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$task = Get-ScheduledTask -TaskPath '\' -TaskName 'gameGuide Windows Capture Agent'
if (@($task.Actions).Count -ne 1 -or $task.State -ne 'Running' -or $task.Principal.LogonType -ne 'Interactive') {
    throw 'An active interactive Capture task is required'
}
$action = $task.Actions[0]
$agent = [IO.Path]::GetFullPath($action.Execute)
$bin = Split-Path $agent
$root = Split-Path $bin
if ((Split-Path $agent -Leaf) -ine 'windows-capture-agent.exe' -or (Split-Path $bin -Leaf) -ine 'bin') {
    throw 'Unexpected Capture binary layout'
}
foreach ($item in @($root, $bin, (Join-Path $root 'Rules'), $agent)) {
    if ((Get-Item -LiteralPath $item).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Refusing linked installation' }
}
function Assert-Setting([string]$Name, [string]$Expected, [bool]$Optional = $false) {
    $found = [regex]::Matches($action.Arguments, '(?:^|\s)' + $Name + '(?:\s+|=)(?:"([^"]+)"|(\S+))(?=\s|$)')
    if ($Optional -and $found.Count -eq 0) { return }
    if ($found.Count -ne 1) { throw "Unexpected configured $Name" }
    $actual = $found[0].Groups[1].Value + $found[0].Groups[2].Value
    if ([IO.Path]::GetFullPath($actual) -ine $Expected) { throw "Unsupported installed $Name" }
}
Assert-Setting '--data-dir' $root
Assert-Setting '--rules-dir' (Join-Path $root 'Rules')
Assert-Setting '--ocr-runtime-root' (Join-Path $root 'runtimes\ppocr-w480') $true
[ordered]@{
    root = $root
    versioned = Test-Path -LiteralPath (Join-Path $root 'Rules\active.json') -PathType Leaf
    installer = Test-Path -LiteralPath (Join-Path $bin 'windows-rule-install.exe') -PathType Leaf
} | ConvertTo-Json -Compress
