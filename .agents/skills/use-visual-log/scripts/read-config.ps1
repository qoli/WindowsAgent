param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^[A-Za-z0-9_.-]+$')]
    [string]$RuleId
)

$ErrorActionPreference = 'Stop'
$captureTask = Get-ScheduledTask -TaskPath '\' -TaskName 'gameGuide Windows Capture Agent'
$bin = Split-Path $captureTask.Actions[0].Execute
$rulesRoot = Join-Path (Split-Path $bin) 'Rules'
$active = Get-Content -LiteralPath (Join-Path $rulesRoot 'active.json') -Raw -Encoding UTF8 | ConvertFrom-Json
$entry = $active.rules.PSObject.Properties[$RuleId]
if ($active.schemaVersion -ne 1 -or !$entry -or $entry.Name -cne $RuleId -or $RuleId -notmatch '\.exe$' -or $entry.Value.generation -cnotmatch '^[a-f0-9]{64}$') {
    throw 'No valid active Visual Log Rule'
}
$configPath = Join-Path $rulesRoot "$RuleId\versions\$($entry.Value.generation)\VisualLog\config.json"
if (-not (Test-Path -LiteralPath $configPath -PathType Leaf)) {
    throw "Visual Log configuration is unavailable for matched Rule $RuleId"
}
Get-Content -LiteralPath $configPath -Raw -Encoding UTF8
