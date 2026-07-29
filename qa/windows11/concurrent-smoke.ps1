param([Parameter(Mandatory)][string]$Forcey)
$ErrorActionPreference = 'Stop'
$roots = 1..2 | ForEach-Object {
    $root = Join-Path $env:TEMP ('forcey-concurrent-' + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $root | Out-Null
    1..40 | ForEach-Object { [IO.File]::WriteAllText((Join-Path $root "f$_.txt"), 'x') }
    $root
}
$jobs = $roots | ForEach-Object { Start-Process -FilePath $Forcey -ArgumentList @('--background', '--no-progress', '--', $_) -PassThru }
$jobs | ForEach-Object { $_.WaitForExit() }
[pscustomobject]@{ ExitCodes = @($jobs | ForEach-Object ExitCode); Deleted = @($roots | ForEach-Object { -not (Test-Path -LiteralPath $_) }) } | ConvertTo-Json -Compress
