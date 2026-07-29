# Forcey v1.1.0 Windows 11 physical QA report

## Follow-up development result (2026-07-28)

| Scenario | Result | Evidence |
|---|---|---|
| 12,000-file tree with deep paths, Unicode/emoji, ADS, sparse file and junction sentinel | PASS | Safe deletion completed; external sentinel remained. New timing: 3.524s total, 609ms scan. |
| Cancellation during scanning | PASS | Authenticated request returned Windows exit code 1223; target remained; no IPC/helper process survived. |
| GUI quick job | PASS | Installed `forcey-gui.exe` exited 0 and removed the target. |
| Mixed multi-target job | PASS | File and directory removed together in one safe job. |
| Concurrent jobs | PASS | Two jobs exited 0; both targets removed; no residual helpers. |
| ACL/UAC | PARTIAL | One elevated worker was launched. A deliberately explicit deny ACE for the launching user remained stronger than an Administrators grant, so the target correctly remained. |

The original direct CLI baseline was 2.282s for a simple 12,000-file tree;
the new required pre-scan made the equivalent direct run 3.524s. Recovery
path helper-launch reductions are implemented but have not yet been proven by
a successful elevated ACL benchmark. This follow-up should not be released as
a performance improvement without that measurement and visual desktop QA.

Date: 2026-07-28
Machine: physical Windows laptop, standard medium-integrity user with local
Administrators membership
Build: `forcey 1.1.0` from the supplied Downloads snapshot
Install: `%LOCALAPPDATA%\Programs\Forcey`

## Evidence and method

Explorer windows were launched on the physical desktop. Explorer’s real Shell
namespace was used to enumerate and invoke the registered `Forcey` verb, and
Windows UI Automation/Win32 window inspection was used for progress and
blocker dialogs. GUI jobs were started through the installed
`forcey-gui.exe`, which is the command registered by Explorer.

The supplied snapshot had no Git metadata, `HANDOFF.md`, or prior QA report;
therefore there was no local history or working-tree diff to compare. The
preserved UI-thread fix is present in the source and was left unchanged.

## Scenario matrix

| Scenario | Result | Evidence |
|---|---|---|
| One file | PASS | GUI exit 0; target removed; quick job completed in about 1.0 s; no progress window observed |
| One directory | PASS | GUI exit 0; directory and child removed |
| Multiple selected files | PASS | Two files removed in one GUI job; exit 0 |
| Mixed file and directory | PASS | Fresh mixed file plus directory removed; exit 0 |
| Separate Explorer-style broker requests | PASS | Two GUI instances started 80 ms apart; both exit 0; both targets removed; broker queue cleaned |
| Large directory/progress | PASS | 6,000-file directory; exit 0 in about 7.18 s; progress window visible from about 2.05 s through 6.55 s |
| Slow-job responsiveness | PASS | Ten UI samples while the progress window was visible; all `WM_NULL` responsiveness checks returned successfully |
| Automatic GUI dismissal | PASS | Progress window absent after successful completion |
| Quick-job invisibility | PASS | One-file runs completed before the 900 ms show threshold; no progress window observed |
| Sparkle context-menu icon | PASS | Explorer exposes exactly one `Forcey` verb; registry `Icon` points to installed `forcey.ico`; packaged sparkle artwork inspected |
| No console flash | PASS | No visible console window observed; `forcey-gui.exe` PE subsystem is Windows GUI and the GUI launches the core with `CREATE_NO_WINDOW` |
| ACL/UAC escalation | PASS | Delete-denied file removed after the user approved the secure-desktop UAC prompt; helper completed and cleaned up |
| Blocker reject | PASS | Native blocker dialog showed `Yes`/`No`; rejecting left the locked target in place; final warning was dismissed; no Forcey/helper processes remained |
| Blocker accept | PASS | Native blocker dialog showed `Yes`/`No`; accepting terminated only the eligible locker, removed the target, and completed successfully |

## Installation verification

The final registry state was:

- `MUIVerb=Forcey`
- `MultiSelectModel=Player`
- `Icon=C:\Users\oki\AppData\Local\Programs\Forcey\forcey.ico`
- command: `"C:\Users\oki\AppData\Local\Programs\Forcey\forcey-gui.exe" "%1"`

The installed CLI reported `forcey 1.1.0`. The final `go test ./...` run passed.

## Process cleanup

After the final scenarios, a process snapshot found none of:

- `forcey.exe`
- `forcey-gui.exe`
- `icacls.exe`
- `attrib.exe`
- `handle64.exe`

## Defects and code changes

No suspected product defect reproduced twice. No source code was modified.
The only test-run correction was in the automation harness: native message-box
buttons exposed as UI Automation `Pane` elements were clicked through their
Win32 button handles. This was not a Forcey defect.

## Final verdict

**PASS for the requested v1.1.0 physical Windows QA scope.** The version was
kept exactly at 1.1.0, and no release/publish/tag/push/merge action was taken.
