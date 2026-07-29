param([Parameter(Mandatory)][string]$Forcey, [Parameter(Mandatory)][int]$Files)
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:TEMP ('forcey-batch-benchmark-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $root | Out-Null
$directories = [Math]::Ceiling($Files / 200)
for ($i=1; $i -le $directories; $i++) {
  $directory = Join-Path $root "d$i"; New-Item -ItemType Directory -Path $directory | Out-Null
  $limit = [Math]::Min(200, $Files - (($i-1)*200))
  for ($j=1; $j -le $limit; $j++) { [IO.File]::WriteAllText((Join-Path $directory "f$j.txt"), 'x') }
}
$sw=[Diagnostics.Stopwatch]::StartNew(); & $Forcey --background --no-progress $root; $code=$LASTEXITCODE; $sw.Stop()
[pscustomobject]@{Files=$Files;ExitCode=$code;Seconds=[math]::Round($sw.Elapsed.TotalSeconds,3);Deleted=(-not (Test-Path -LiteralPath $root))}|ConvertTo-Json -Compress
