# Publishing Forcey on WinGet

Forcey now uses a real per-user Inno Setup installer rather than a portable ZIP manifest. This lets `winget install okix.forcey` install the CLI, GUI, icon, PATH entry, and Explorer context menu together. Uninstalling removes those integrations again.

## Release

1. Install Go and Inno Setup 6 on the build machine.
2. Create and push a release tag:

```powershell
git tag v1.1.0
git push origin v1.1.0
```

3. Wait for the Release workflow to publish:

- `forcey-setup-x64.exe`
- `forcey-windows-x64.zip`
- `SHA256SUMS.txt`

## Generate the manifests

```powershell
.\scripts\prepare-winget.ps1 `
  -Repository "okixk/forcey" `
  -Version "1.1.0"
```

Validate and submit:

```powershell
winget install Microsoft.WingetCreate
wingetcreate submit .\winget\manifests\o\okix\forcey\1.1.0
```

Or generate and submit in one step:

```powershell
.\scripts\prepare-winget.ps1 `
  -Repository "okixk/forcey" `
  -Version "1.1.0" `
  -Submit
```

The package identifier is `okix.forcey`. Keep it unchanged after the first accepted submission.

## Installed behavior

After:

```powershell
winget install --id okix.forcey -e
```

users receive:

- the `forcey` command on their user PATH,
- `forcey-gui.exe`,
- the Forcey icon,
- the **Forcey** context-menu entry for single or multiple files and folders.

The Explorer entry always invokes safe Recycle Bin mode. Permanent deletion remains CLI-only through `forcey -f <path>`.
