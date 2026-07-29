param([Parameter(Mandatory)][string]$GUI)
$ErrorActionPreference = 'Stop'
$path = Join-Path $env:TEMP ('forcey-gui-smoke-' + [guid]::NewGuid() + '.txt')
[IO.File]::WriteAllText($path, 'smoke')
$process = Start-Process -FilePath $GUI -ArgumentList @($path) -PassThru
$process.WaitForExit()
[pscustomobject]@{ ExitCode = $process.ExitCode; Deleted = -not (Test-Path -LiteralPath $path) } | ConvertTo-Json -Compress
