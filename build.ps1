[CmdletBinding()]
param(
    [string]$Version = "1.1.0"
)

$ErrorActionPreference = "Stop"
$root = $PSScriptRoot
$dist = Join-Path $root "dist"
$release = Join-Path $dist "release"
$archive = Join-Path $dist "forcey-windows-x64.zip"
$setup = Join-Path $dist "forcey-setup-x64.exe"

Remove-Item -LiteralPath $dist -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Path $release -Force | Out-Null

$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"

go build `
    -buildvcs=false `
    -trimpath `
    -ldflags "-s -w -X main.version=$Version" `
    -o (Join-Path $release "forcey.exe") `
    .\cmd\forcey

go build `
    -buildvcs=false `
    -trimpath `
    -ldflags "-s -w -H=windowsgui -X main.version=$Version" `
    -o (Join-Path $release "forcey-gui.exe") `
    .\cmd\forcey-gui

Copy-Item (Join-Path $root "assets\forcey.ico") $release
Copy-Item (Join-Path $root "README.md") $release
Copy-Item (Join-Path $root "LICENSE") $release
Copy-Item (Join-Path $root "THIRD_PARTY.md") $release

Compress-Archive `
    -Path (Join-Path $release "*") `
    -DestinationPath $archive `
    -CompressionLevel Optimal

$iscc = Get-Command ISCC.exe -ErrorAction SilentlyContinue
if (-not $iscc) {
    $candidates = @(
        (Join-Path $env:LOCALAPPDATA "Programs\Inno Setup 6\ISCC.exe"),
        (Join-Path ${env:ProgramFiles(x86)} "Inno Setup 6\ISCC.exe"),
        (Join-Path $env:ProgramFiles "Inno Setup 6\ISCC.exe")
    )
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path -LiteralPath $candidate)) {
            $iscc = Get-Item -LiteralPath $candidate
            break
        }
    }
}

if ($iscc) {
    $isccPath = $iscc.Path
    if (-not $isccPath) {
        $isccPath = $iscc.FullName
    }
    & $isccPath "/DMyAppVersion=$Version" (Join-Path $root "installer\forcey.iss")
    if ($LASTEXITCODE -ne 0) {
        throw "Inno Setup compilation failed."
    }
} else {
    Write-Warning "Inno Setup was not found. The portable ZIP was built, but forcey-setup-x64.exe was not created."
}

$files = @(
    (Join-Path $release "forcey.exe"),
    (Join-Path $release "forcey-gui.exe"),
    (Join-Path $release "forcey.ico"),
    $archive
)
if (Test-Path -LiteralPath $setup) {
    $files += $setup
}
$checksums = foreach ($file in $files) {
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant()
    "$hash  $([IO.Path]::GetFileName($file))"
}
[IO.File]::WriteAllLines(
    (Join-Path $dist "SHA256SUMS.txt"),
    $checksums,
    [Text.UTF8Encoding]::new($false)
)

Write-Host "Built portable archive: $archive"
if (Test-Path -LiteralPath $setup) {
    Write-Host "Built installer: $setup"
}
