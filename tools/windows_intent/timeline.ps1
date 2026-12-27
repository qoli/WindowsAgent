# Finite Evidence + passive Visual Log. Tokens stay in this Windows session.
param(
    [Parameter(Mandatory=$true)][ValidatePattern('^[^\\/:"<>|?*\x00-\x1f]+\.exe$')][string]$RuleId,
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-f0-9]{64}$')][string]$Generation,
    [ValidateRange(0,3600)][int]$Seconds=0,
    [string]$RunId='',
    [string]$SessionId='',
    [long]$FromMs=0,
    [long]$UntilMs=0,
    [long]$After=0,
    [switch]$WaitForIndex
)
$ErrorActionPreference='Stop'
$root=Join-Path $env:LOCALAPPDATA 'gameGuide\windows-capture-agent'
$rule=Join-Path $root "Rules\$RuleId\versions\$Generation"
$config=Get-Content -LiteralPath (Join-Path $rule 'VisualLog\config.json') -Encoding UTF8 -Raw | ConvertFrom-Json
$recording=Get-Content -LiteralPath (Join-Path $rule 'Evidence\config.json') -Encoding UTF8 -Raw | ConvertFrom-Json
if ($config.targetExecutable -cne $RuleId -or $recording.targetExecutable -cne $RuleId -or
    $config.evidence.frameTapName -cne $recording.frameTap.name -or $config.runtime -ne 'omlx-visual-log-v2') { throw 'source_rule_mismatch' }

function Read-LocalJson([string]$Url,[string]$TokenFile='',[string]$RequestBody='') {
    $arguments=@{Uri=$Url;UseBasicParsing=$true;TimeoutSec=5;MaximumRedirection=0;ErrorAction='Stop'}
    if ($TokenFile) {
        $token=[IO.File]::ReadAllText((Join-Path $root $TokenFile)).Trim()
        if ($token.Length -lt 32) { throw 'invalid_local_token' }
        $arguments.Headers=@{Authorization='Bearer '+$token}
    }
    if ($RequestBody) {
        $arguments.Method='POST'
        $arguments.ContentType='application/json'
        $arguments.Body=$RequestBody
    }
    $result=Invoke-WebRequest @arguments
    if ($RequestBody -and $result.StatusCode -ne 202) {throw 'recording_not_accepted'}
    if (!$RequestBody -and $result.StatusCode -ne 200) {throw 'status_unavailable'}
    return ($result.Content | ConvertFrom-Json)
}
function Get-UnixMs($Value) {
    return [DateTimeOffset]::Parse([string]$Value,[Globalization.CultureInfo]::InvariantCulture).ToUnixTimeMilliseconds()
}
function Get-VisualState {
    $state=Read-LocalJson 'http://127.0.0.1:8789/v1/visual-log/status' 'visual-log-control.token'
    if ($state.state -notin @('warming','active') -or !$state.sessionId) { throw 'visual_log_unavailable' }
    return $state
}
function Get-RunState([string]$Id) {
    if ($Id -cnotmatch '^evr_[a-f0-9]{32}$') {throw 'invalid_evidence_run'}
    $run=Read-LocalJson "http://127.0.0.1:8792/v1/evidence/runs/$Id" 'evidence.token'
    if ($run.runId -cne $Id -or !$run.finite) {throw 'evidence_run_mismatch'}
    return $run
}

if ((Read-LocalJson 'http://127.0.0.1:8789/healthz').status -ne 'ok' -or
    (Read-LocalJson 'http://127.0.0.1:8792/healthz').status -ne 'ok') {throw 'source_unhealthy'}
$visual=Get-VisualState
$created=$false
if ($Seconds -gt 0) {
    if ($RunId -or $SessionId -or $FromMs -or $UntilMs -or $After) {throw 'unexpected_resume_parameters'}
    $status=Read-LocalJson 'http://127.0.0.1:8792/v1/evidence/status' 'evidence.token'
    if (!$status.finite -or $Seconds -gt $status.maxDurationSeconds) {throw 'invalid_duration'}
    $FromMs=[DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
    $SessionId=$visual.sessionId
    $After=$visual.lastSequence
    if ($status.state -in @('idle','completed','failed')) {
        $body=@{durationSeconds=$Seconds}|ConvertTo-Json -Compress
        # No replay after an uncertain start. A concurrent owner's run wins.
        try {
            $status=Read-LocalJson 'http://127.0.0.1:8792/v1/evidence/runs' 'evidence.token' $body
            if ($status.durationSeconds -ne $Seconds -or !$status.requestedAt -or !$status.endsAt -or !$status.finite) {throw 'evidence_acceptance_mismatch'}
            $created=$true
        } catch {
            if (!$_.Exception.Response -or [int]$_.Exception.Response.StatusCode -ne 409) {throw}
            $status=Read-LocalJson 'http://127.0.0.1:8792/v1/evidence/status' 'evidence.token'
        }
    }
    if ($status.state -notin @('starting','recording','stopping')) {throw 'evidence_not_active'}
    $RunId=$status.runId
    $UntilMs=[Math]::Min([long](Get-UnixMs $status.endsAt), [long]($FromMs+1000*$Seconds))
    $deadline=[DateTimeOffset]::UtcNow.AddSeconds(9)
    do {
        $run=Get-RunState $RunId
        if ($run.state -ne 'starting') {break}
        Start-Sleep -Milliseconds 250
    } while ([DateTimeOffset]::UtcNow -lt $deadline)
} else {
    if ($FromMs -le 0 -or $UntilMs -le $FromMs -or $After -lt 0 -or $SessionId -cne $visual.sessionId) {throw 'invalid_watch_identity'}
    $run=Get-RunState $RunId
}
if ($SessionId -cne $visual.sessionId -or $UntilMs -gt (Get-UnixMs $run.endsAt)) {throw 'watch_identity_changed'}
$events=@()
$failures=@()
$deadline=[Math]::Min([long]$UntilMs,[DateTimeOffset]::UtcNow.AddSeconds(9).ToUnixTimeMilliseconds())
if ($WaitForIndex) {
    do {
        $visual=Get-VisualState
        if ($SessionId -cne $visual.sessionId) {throw 'visual_session_changed'}
        $run=Get-RunState $RunId
        $now=[DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
        # Failed model requests advance the event journal, but not the
        # producer's last successful sequence. Check the bounded range at
        # the end of a quiet wait, too.
        if (($visual.lastSequence -gt $After -or $now -ge $deadline) -and $now -gt $FromMs) {
            $from=[DateTimeOffset]::FromUnixTimeMilliseconds($FromMs).UtcDateTime.ToString('o')
            $to=[DateTimeOffset]::FromUnixTimeMilliseconds([Math]::Min([long]$UntilMs,$now)).UtcDateTime.ToString('o')
            $stream=[Uri]::EscapeDataString($config.output.stream)
            do {
                $url="http://127.0.0.1:8788/v1/events/range?from=$from&to=$to&stream=$stream&after=$After&limit=64"
                $page=Read-LocalJson $url 'event-api.token'
                foreach ($event in $page.events) {
                    if ($event.sessionId -cne $SessionId -or $event.source.moduleId -cne $config.moduleId) {continue}
                    if ($event.type -ceq $config.output.failureType) {
                        $failure='sample_failed'
                        if ($event.payload.error -match 'timeout|deadline') {$failure='sample_timeout'}
                        $failures+=@{sequence=$event.sequence;observedAt=$event.observedAt;stage=$event.payload.stage;
                            reason=$failure;captureId=$event.payload.captureId}
                        $After=[Math]::Max([long]$After,[long]$event.sequence)
                        continue
                    }
                    if ($event.type -cne $config.output.observationType -or $event.payload.model.id -cne $config.model.id -or
                        !$event.payload.untrusted) {continue}
                    $events+=@{sequence=$event.sequence;observedAt=$event.observedAt;scheduledAt=$event.payload.evidence.scheduledAt;
                        captureId=$event.payload.evidence.captureId;foreground=$event.foreground.executableName;
                        untrustedDescription=$event.payload.description;model=$event.payload.model.id}
                    $After=[Math]::Max([long]$After,[long]$event.sequence)
                }
                if (!$page.complete) {
                    if ($page.nextCursor -lt $After) {throw 'cursor_regression'}
                    $After=[long]$page.nextCursor
                }
            } while (!$page.complete)
        }
        if ($events.Count -or $now -ge $deadline -or $run.state -ne 'recording') {break}
        Start-Sleep -Milliseconds 500
    } while ($true)
}
[PSCustomObject]@{
    runId=$run.runId;created=$created;state=$run.state;sessionId=$visual.sessionId;visualState=$visual.state;
    lastSequence=$visual.lastSequence;droppedSamples=$visual.droppedSamples;lastDropStage=$visual.lastDropStage;
    requestedAt=$run.requestedAt;startedAt=$run.startedAt;endsAt=$run.endsAt;durationSeconds=$run.durationSeconds;
    frames=$run.frames;gaps=$run.gaps;tapFailures=$run.tapFailures;fromMs=$FromMs;untilMs=$UntilMs;
    cursor=$After;events=@($events|Select-Object -Last 5);failures=@($failures|Select-Object -Last 5)
}|ConvertTo-Json -Depth 5 -Compress
