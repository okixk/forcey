param([Parameter(Mandatory)][string]$Forcey)

$ErrorActionPreference = 'Stop'
$root = Join-Path $env:TEMP ('forcey-cancel-smoke-' + [guid]::NewGuid())
$cancel = Join-Path $env:TEMP ('forcey-cancel-smoke-' + [guid]::NewGuid() + '.request')
$token = [guid]::NewGuid().ToString('N')
New-Item -ItemType Directory -Path $root | Out-Null
1..100 | ForEach-Object {
    $directory = Join-Path $root "d$_"
    New-Item -ItemType Directory -Path $directory | Out-Null
    1..250 | ForEach-Object { [IO.File]::WriteAllText((Join-Path $directory "f$_.txt"), 'x') }
}
$process = Start-Process -FilePath $Forcey -ArgumentList @('--background', '--no-progress', '--cancel-file', $cancel, '--cancel-token', $token, '--', $root) -PassThru
Start-Sleep -Milliseconds 120
[IO.File]::WriteAllText($cancel, $token, [Text.UTF8Encoding]::new($false))
$process.WaitForExit()
[pscustomobject]@{ Root = $root; CancelFile = $cancel; ExitCode = $process.ExitCode; TargetRemains = Test-Path -LiteralPath $root } | ConvertTo-Json -Compress
