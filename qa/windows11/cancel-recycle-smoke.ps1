param([Parameter(Mandatory)][string]$Forcey, [int]$DelayMilliseconds = 0)
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:TEMP ('forcey-cancel-recycle-' + [guid]::NewGuid())
$status = Join-Path $env:TEMP ('forcey-cancel-status-' + [guid]::NewGuid() + '.json')
$cancel = Join-Path $env:TEMP ('forcey-cancel-recycle-' + [guid]::NewGuid() + '.request')
$token = [guid]::NewGuid().ToString('N')
New-Item -ItemType Directory -Path $root | Out-Null
$sentinel = Join-Path $env:TEMP ('forcey-sentinel-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $sentinel | Out-Null
[IO.File]::WriteAllText((Join-Path $sentinel 'must-survive.txt'), 'sentinel')
1..300 | ForEach-Object {
    $directory = Join-Path $root ('d' + $_)
    New-Item -ItemType Directory -Path $directory | Out-Null
    1..200 | ForEach-Object { [IO.File]::WriteAllText((Join-Path $directory "f$_.txt"), 'x') }
}
cmd.exe /c mklink /J (Join-Path $root 'outside-junction') $sentinel | Out-Null
$process = Start-Process -FilePath $Forcey -ArgumentList @('--background','--no-progress','--status-file',$status,'--cancel-file',$cancel,'--cancel-token',$token,'--',$root) -PassThru
$deadline = [DateTime]::UtcNow.AddSeconds(30)
$sawDeleting = $false
while ([DateTime]::UtcNow -lt $deadline -and -not $process.HasExited) {
    Start-Sleep -Milliseconds 50
    if (Test-Path -LiteralPath $status) {
        try { if ((Get-Content -LiteralPath $status -Raw | ConvertFrom-Json).State -eq 'deleting') { $sawDeleting = $true; break } } catch { }
    }
}
$requestedAt = $null
if ($sawDeleting) { if ($DelayMilliseconds -gt 0) { Start-Sleep -Milliseconds $DelayMilliseconds }; $requestedAt = [DateTime]::UtcNow; [IO.File]::WriteAllText($cancel, $token, [Text.UTF8Encoding]::new($false)) }
$process.WaitForExit()
$latency = if ($requestedAt) { [math]::Round(([DateTime]::UtcNow - $requestedAt).TotalMilliseconds) } else { $null }
[pscustomobject]@{ Root=$root;Sentinel=$sentinel;Status=$status;CancelFile=$cancel; SawDeleting=$sawDeleting; ExitCode=$process.ExitCode; TargetRemains=(Test-Path -LiteralPath $root); SentinelSurvives=(Test-Path -LiteralPath (Join-Path $sentinel 'must-survive.txt')); CancelLatencyMilliseconds=$latency } | ConvertTo-Json -Compress
