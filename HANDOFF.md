# Forcey v1.1.0 Windows QA handoff

## Follow-up development (2026-07-28)

- Kept version exactly `1.1.0`; rebuilt and installed the ZIP and per-user
  installer. No Git history exists in this supplied snapshot.
- Added one safe, non-reparse-following operation scan for coherent progress;
  native `SetFileAttributesW` cleanup; batched non-recursive `icacls` calls
  only for surviving paths; token-authenticated per-job cancellation; and
  taskbar-minimize background/cancel GUI controls.
- `go test ./...` passed. Installed GUI smoke, mixed multi-target, concurrent
  jobs, 12,000-file/sentinel, and cancellation-during-scan tests passed.
- Direct 12,000-file benchmark: old CLI 2.282s; new CLI 3.524s (scan 609ms).
  This is an honest regression for the uncomplicated Recycle Bin path; the
  recovery-path batching requires further measurement before release.
- One UAC worker launch was observed during ACL testing. An explicit deny ACE
  for the launching user intentionally survived the Administrators grant, so
  that hostile ACL fixture did not complete and is a remaining limitation.

Date: 2026-07-28
Machine: physical Windows laptop (`desktop-n6118sk`)
Scope: build, per-user installation, Explorer integration, and Windows GUI QA

## Snapshot limitations

The supplied Downloads export is a source snapshot, not a Git checkout. It
does not contain `.git`, `HANDOFF.md`, or `qa/windows11/TEST_REPORT.md`, so no
local Git history or pre-existing working-tree diff was available to inspect.
The snapshot does contain the v1.1.0 source, the preserved
`forcey-v1.1.0-ui-thread-fix.patch`, test fixtures, and release artifacts. The
runtime thread-lock change from that patch is present in
`cmd/forcey-gui/main_windows.go` and was not rewritten.

## Build and install

- `go test ./...`: passed (`cmd/forcey`, `cmd/forcey-gui`)
- `build.ps1 -Version 1.1.0`: passed
- Inno Setup 6.7.3 installer and portable ZIP rebuilt
- Installed per-user to `%LOCALAPPDATA%\Programs\Forcey`
- Installed CLI reports exactly `forcey 1.1.0`
- Explorer verb registered as plain `Forcey`, with `MultiSelectModel=Player`
- Command uses the adjacent no-console `forcey-gui.exe`
- Registry icon points to the packaged `forcey.ico`

No push, tag, publish, merge, or release operation was performed.

## QA result

All requested physical Windows scenarios passed. See
`qa/windows11/TEST_REPORT.md` for the complete matrix and observations.

No product defect was reproduced, so no source code fix was made. The only
initial issue was a test-harness mistake in locating native message-box
buttons; the application dialogs themselves behaved correctly after the
buttons were addressed through their Win32 handles.

## Handoff state

- Installed version: 1.1.0
- Context menu: installed and verified
- Final unit tests: passing
- Final residual-process check: no `forcey.exe`, `forcey-gui.exe`, `icacls.exe`,
  `attrib.exe`, or `handle64.exe` process remained
- Test fixtures are under
  `C:\Users\oki\Downloads\Forcey-QA-v1.1.0-1b5bad26b6834cedb029fc052ba82e44`
- User approved the one required secure-desktop UAC prompt
