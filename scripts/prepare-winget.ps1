[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidatePattern("^[^/]+/[^/]+$")]
    [string]$Repository,

    [string]$Version = "1.1.0",

    [string]$ReleaseDate = (Get-Date -Format "yyyy-MM-dd"),

    [switch]$Submit
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$identifier = "okix.forcey"
$owner = $Repository.Split("/")[0]
$installerUrl = "https://github.com/$Repository/releases/download/v$Version/forcey-setup-x64.exe"
$repositoryUrl = "https://github.com/$Repository"
$manifestDirectory = Join-Path $root "winget\manifests\o\okix\forcey\$Version"
$tempDirectory = Join-Path ([IO.Path]::GetTempPath()) "forcey-winget-$Version"
$installer = Join-Path $tempDirectory "forcey-setup-x64.exe"

Remove-Item -LiteralPath $tempDirectory -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Path $tempDirectory -Force | Out-Null
New-Item -ItemType Directory -Path $manifestDirectory -Force | Out-Null

Write-Host "Downloading release installer..."
Invoke-WebRequest -Uri $installerUrl -OutFile $installer
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $installer).Hash
$encoding = [Text.UTF8Encoding]::new($false)

$versionManifest = @"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.version.1.12.0.schema.json

PackageIdentifier: $identifier
PackageVersion: $Version
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.12.0
"@

$installerManifest = @"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.installer.1.12.0.schema.json

PackageIdentifier: $identifier
PackageVersion: $Version
InstallerLocale: en-US
InstallerType: inno
Scope: user
Commands:
- forcey
Installers:
- Architecture: x64
  InstallerUrl: $installerUrl
  InstallerSha256: $hash
  MinimumOSVersion: 10.0.17763.0
  UpgradeBehavior: install
ReleaseDate: $ReleaseDate
ManifestType: installer
ManifestVersion: 1.12.0
"@

$localeManifest = @"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.defaultLocale.1.12.0.schema.json

PackageIdentifier: $identifier
PackageVersion: $Version
PackageLocale: en-US
Publisher: okix
PublisherUrl: https://github.com/$owner
PublisherSupportUrl: $repositoryUrl/issues
PackageName: Forcey
PackageUrl: $repositoryUrl
License: GNU Affero General Public License v3.0 only
LicenseUrl: $repositoryUrl/blob/v$Version/LICENSE
Copyright: Copyright (C) 2026 okix
ShortDescription: Safely remove stubborn Windows files with Recycle Bin defaults and force escalation.
Description: Forcey moves files and folders to the Recycle Bin by default, escalates permissions only when required, provides CLI and background progress, integrates into Explorer, and can optionally terminate non-critical blocking applications after explicit approval. Permanent deletion requires the explicit -f flag.
Moniker: forcey
Tags:
- cli
- delete
- filesystem
- locked-files
- recycle-bin
- windows
ReleaseNotes: Makes the Recycle Bin the safe default, adds explicit -f permanent deletion, supports multi-selection in Explorer, ships an original sparkle icon, protects the launching terminal from blocker termination, fixes the interactive blocker prompt, and removes the typed DELETE confirmation.
ReleaseNotesUrl: $repositoryUrl/releases/tag/v$Version
ManifestType: defaultLocale
ManifestVersion: 1.12.0
"@

[IO.File]::WriteAllText((Join-Path $manifestDirectory "$identifier.yaml"), $versionManifest.TrimStart(), $encoding)
[IO.File]::WriteAllText((Join-Path $manifestDirectory "$identifier.installer.yaml"), $installerManifest.TrimStart(), $encoding)
[IO.File]::WriteAllText((Join-Path $manifestDirectory "$identifier.locale.en-US.yaml"), $localeManifest.TrimStart(), $encoding)

Write-Host "Manifests created: $manifestDirectory"
Write-Host "Installer SHA256: $hash"

if (Get-Command winget -ErrorAction SilentlyContinue) {
    winget validate $manifestDirectory
    if ($LASTEXITCODE -ne 0) {
        throw "WinGet manifest validation failed."
    }
} else {
    Write-Warning "winget was not found; validate the manifest on a Windows machine before submission."
}

if ($Submit) {
    if (-not (Get-Command wingetcreate -ErrorAction SilentlyContinue)) {
        throw "wingetcreate is not installed. Run: winget install Microsoft.WingetCreate"
    }
    wingetcreate submit $manifestDirectory
    if ($LASTEXITCODE -ne 0) {
        throw "WinGet manifest submission failed."
    }
}
