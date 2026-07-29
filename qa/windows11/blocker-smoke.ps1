param([Parameter(Mandatory)][string]$Forcey, [Parameter(Mandatory)][bool]$Terminate)
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:TEMP ('forcey-blocker-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $root | Out-Null
$file = Join-Path $root 'locked.txt'; [IO.File]::WriteAllText($file, 'locked')
$holderCode = "`$s=[IO.File]::Open('$($file.Replace("'","''"))',[IO.FileMode]::Open,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None); Start-Sleep -Seconds 90; `$s.Dispose()"
$holder = Start-Process -FilePath powershell.exe -ArgumentList @('-NoProfile','-NonInteractive','-Command',$holderCode) -PassThru
Start-Sleep -Milliseconds 500
$status = Join-Path $env:TEMP ('forcey-blocker-status-' + [guid]::NewGuid() + '.json')
$response = Join-Path $env:TEMP ('forcey-blocker-response-' + [guid]::NewGuid() + '.json')
$job = Start-Process -FilePath $Forcey -ArgumentList @('--background','--no-progress','--elevated','--status-file',$status,'--response-file',$response,'--',$root) -PassThru
$deadline = [DateTime]::UtcNow.AddSeconds(70); $prompt=$null
while ([DateTime]::UtcNow -lt $deadline -and -not $job.HasExited) {
  Start-Sleep -Milliseconds 150
  if (Test-Path $status) { try { $s=Get-Content $status -Raw|ConvertFrom-Json; if($s.State -eq 'awaiting_blocker_decision'){ $prompt=$s; break } } catch {} }
}
if ($prompt) { [pscustomobject]@{promptId=$prompt.promptId;terminate=$Terminate}|ConvertTo-Json -Compress|Set-Content -LiteralPath $response -NoNewline }
$job.WaitForExit()
$holder.Refresh(); $holderAlive=-not $holder.HasExited
if ($holderAlive) { Stop-Process -Id $holder.Id -Force; $holder.WaitForExit() }
[pscustomobject]@{Root=$root;Status=$status;Response=$response;Prompted=($null -ne $prompt);ExitCode=$job.ExitCode;TargetRemains=(Test-Path $root);HolderAliveAtResult=$holderAlive} | ConvertTo-Json -Compress
