package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var version = "dev"

const (
	seeMaskNoCloseProcess  = 0x00000040
	swShownormal           = 1
	infinite               = 0xFFFFFFFF
	fileAttributeDirectory = 0x00000010
	invalidFileAttributes  = 0xFFFFFFFF
)

type options struct {
	yes          bool // accepted as a backwards-compatible no-op
	permanent    bool
	dryRun       bool
	allowSystem  bool
	killBlockers bool
	noProgress   bool
	background   bool
	elevated     bool
	statusFile   string
	responseFile string
	cancelFile   string
	cancelToken  string
	timingFile   string
	launcherPID  int
	help         bool
	showVersion  bool
	showLicense  bool
	targets      []string
}

type handleLock struct {
	process string
	pid     int
	handle  string
	path    string
}

type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIcon        uintptr
	hProcess     syscall.Handle
}

var (
	shell32                 = syscall.NewLazyDLL("shell32.dll")
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procIsUserAnAdmin       = shell32.NewProc("IsUserAnAdmin")
	procShellExecuteExW     = shell32.NewProc("ShellExecuteExW")
	procWaitForSingleObj    = kernel32.NewProc("WaitForSingleObject")
	procGetExitCode         = kernel32.NewProc("GetExitCodeProcess")
	procCloseHandle         = kernel32.NewProc("CloseHandle")
	procGetFileAttrs        = kernel32.NewProc("GetFileAttributesW")
	procSetFileAttrs        = kernel32.NewProc("SetFileAttributesW")
	activeCancellationCheck func() bool
)

type timingEvent struct {
	Name           string `json:"name"`
	AtMilliseconds int64  `json:"atMilliseconds"`
}

var timingStarted time.Time
var timingEvents []timingEvent

func timingMark(name string) {
	if !timingStarted.IsZero() {
		timingEvents = append(timingEvents, timingEvent{Name: name, AtMilliseconds: time.Since(timingStarted).Milliseconds()})
	}
}
func writeTimings(path string) {
	if path == "" {
		return
	}
	contents, err := json.MarshalIndent(timingEvents, "", "  ")
	if err == nil {
		_ = os.WriteFile(path, contents, 0o600)
	}
}

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) > 1 && os.Args[1] == "context-menu" {
		return runContextMenu(os.Args[2:])
	}

	opts, err := parseOptions(os.Args[1:])
	if err != nil {
		fail(err.Error())
		return 2
	}

	if opts.help || len(os.Args) == 1 {
		printHelp()
		return 0
	}

	if opts.showVersion {
		fmt.Printf("forcey %s\n", version)
		return 0
	}

	if opts.showLicense {
		printLicenseNotice()
		return 0
	}

	if opts.launcherPID == 0 {
		opts.launcherPID = os.Getppid()
	}

	reporter := newProgressReporter(opts.statusFile, opts.background, opts.noProgress)
	defer reporter.close()
	timingStarted, timingEvents = time.Now(), nil
	defer writeTimings(opts.timingFile)
	activeCancellationCheck = func() bool { return cancellationRequested(opts) }
	defer func() { activeCancellationCheck = nil }()

	targets, err := resolveTargets(opts.targets)
	if err != nil {
		fail(err.Error())
		return 2
	}

	if len(targets) == 0 {
		info("Nothing to delete.")
		reporter.complete(0, "Nothing to delete")
		return 0
	}

	if err := validateTargets(targets, opts.allowSystem); err != nil {
		fail(err.Error())
		return 4
	}
	// One authoritative, reparse-safe scan drives UI totals and later recovery
	// work.  It is deliberately done once per job, never once per force level.
	timingMark("scan:start")
	scanDeletionTargets(targets)
	timingMark("scan:complete")
	if cancellationRequested(opts) {
		return cancelled(reporter)
	}

	fmt.Println()
	info("Targets:")
	for _, target := range targets {
		fmt.Printf("  - %s\n", target)
	}

	if opts.dryRun {
		fmt.Println()
		info("Dry-run force ladder:")
		for level := 1; level <= 7; level++ {
			fmt.Printf("  %d. %s\n", level, levelDescription(level, opts.permanent))
		}
		info("Nothing was changed.")
		reporter.complete(0, "Dry run completed")
		return 0
	}

	if opts.permanent {
		warn("Permanent mode enabled: the Recycle Bin will be bypassed.")
	} else {
		info("Safe mode: targets will be moved to the Recycle Bin.")
	}

	leaveTargetDirectory(targets)
	removeAction := func(items []string) {
		removeTargets(items, opts.permanent)
	}

	if !opts.elevated {
		remaining := runLevel(1, levelDescription(1, opts.permanent), targets, removeAction)
		if cancellationRequested(opts) {
			return cancelled(reporter)
		}
		if len(remaining) == 0 {
			return success(targets, 1, opts.permanent)
		}

		remaining = runLevel(2, levelDescription(2, opts.permanent), remaining, func(items []string) {
			clearAttributes(items)
			removeAction(items)
		})
		if cancellationRequested(opts) {
			return cancelled(reporter)
		}
		if len(remaining) == 0 {
			return success(targets, 2, opts.permanent)
		}

		if !isAdministrator() {
			printDeleted(targets, remaining)
			return elevate(remaining, opts)
		}

		targets = remaining
	}

	remaining := runLevel(3, levelDescription(3, opts.permanent), targets, removeAction)
	if cancellationRequested(opts) {
		return cancelled(reporter)
	}
	if len(remaining) == 0 {
		return success(targets, 3, opts.permanent)
	}

	remaining = runLevel(4, levelDescription(4, opts.permanent), remaining, func(items []string) {
		clearAttributes(items)
		removeAction(items)
	})
	if cancellationRequested(opts) {
		return cancelled(reporter)
	}
	if len(remaining) == 0 {
		return success(targets, 4, opts.permanent)
	}

	remaining = runLevel(5, levelDescription(5, opts.permanent), remaining, func(items []string) {
		resetPermissions(items)
		clearAttributes(items)
		removeAction(items)
	})
	if cancellationRequested(opts) {
		return cancelled(reporter)
	}
	if len(remaining) == 0 {
		return success(targets, 5, opts.permanent)
	}

	remaining = runLevel(6, levelDescription(6, opts.permanent), remaining, func(items []string) {
		grantDeletionAccess(items)
		clearAttributes(items)
		removeAction(items)
	})
	if cancellationRequested(opts) {
		return cancelled(reporter)
	}
	if len(remaining) == 0 {
		return success(targets, 6, opts.permanent)
	}

	stage(7, levelDescription(7, opts.permanent))
	info("Waiting briefly for transient file handles to close before checking blockers.")
	time.Sleep(750 * time.Millisecond)
	grantDeletionAccess(remaining)
	clearAttributes(remaining)
	removeAction(remaining)
	remaining = existingTargets(remaining)
	if len(remaining) == 0 {
		return success(targets, 7, opts.permanent)
	}

	handleExe, err := getHandleExecutable()
	if err != nil {
		printResults(targets, remaining)
		fail(err.Error())
		return 5
	}

	locks := findLocks(handleExe, remaining)
	if len(locks) == 0 {
		info("No matching open handles were found.")
	} else {
		warn(fmt.Sprintf("Found %d unique locking handle(s).", len(locks)))
	}

	eligible, protected := classifyBlockingProcesses(locks, opts.launcherPID)
	approvedTermination := askToTerminateBlockers(opts, eligible, protected)
	terminationFailures := 0
	if approvedTermination {
		terminationFailures = terminateBlockingProcesses(eligible, opts.launcherPID)
		time.Sleep(500 * time.Millisecond)
		grantDeletionAccess(remaining)
		clearAttributes(remaining)
		removeAction(remaining)
	}
	remaining = existingTargets(remaining)
	printResults(targets, remaining)

	if len(remaining) > 0 {
		message := fmt.Sprintf("%d target(s) survived every force level.", len(remaining))
		if len(eligible) > 0 && !approvedTermination {
			message = fmt.Sprintf("%d target(s) remain because blocking applications were not terminated.", len(remaining))
		} else if terminationFailures > 0 {
			message = fmt.Sprintf("%d target(s) remain because one or more blocking applications could not be terminated safely.", len(remaining))
		} else if len(protected) > 0 {
			message = fmt.Sprintf("%d target(s) remain because protected processes were not terminated.", len(remaining))
		}
		fail(message)
		return 7
	}

	reporter.complete(0, completionMessage(opts.permanent, 7))
	fmt.Printf("✨ %s Blocking applications were only terminated after approval.\n", successMessage(opts.permanent, 7))
	return 0
}

func parseOptions(args []string) (options, error) {
	var opts options
	flagsEnabled := true

	for index := 0; index < len(args); index++ {
		arg := args[index]
		if flagsEnabled && arg == "--" {
			flagsEnabled = false
			continue
		}

		if flagsEnabled && strings.HasPrefix(arg, "-") {
			switch arg {
			case "-y", "--yes":
				// Kept so older scripts continue to work. Forcey no longer asks for
				// a typed DELETE confirmation.
				opts.yes = true
			case "-f", "--force", "--permanent":
				opts.permanent = true
			case "-n", "--dry-run":
				opts.dryRun = true
			case "--allow-system":
				opts.allowSystem = true
			case "--kill-blockers":
				opts.killBlockers = true
			case "--no-progress":
				opts.noProgress = true
			case "--background":
				opts.background = true
			case "--elevated":
				opts.elevated = true
			case "--status-file", "--response-file", "--cancel-file", "--cancel-token", "--timing-file", "--launcher-pid":
				if index+1 >= len(args) {
					return opts, fmt.Errorf("%s requires a value", arg)
				}
				index++
				if arg == "--status-file" {
					opts.statusFile = args[index]
				} else if arg == "--response-file" {
					opts.responseFile = args[index]
				} else if arg == "--cancel-file" {
					opts.cancelFile = args[index]
				} else if arg == "--cancel-token" {
					opts.cancelToken = args[index]
				} else if arg == "--timing-file" {
					opts.timingFile = args[index]
				} else {
					pid, parseErr := strconv.Atoi(args[index])
					if parseErr != nil || pid <= 0 {
						return opts, fmt.Errorf("--launcher-pid requires a positive process ID")
					}
					opts.launcherPID = pid
				}
			case "-h", "--help":
				opts.help = true
			case "-v", "--version":
				opts.showVersion = true
			case "--license":
				opts.showLicense = true
			default:
				return opts, fmt.Errorf("unknown option: %s", arg)
			}
			continue
		}

		opts.targets = append(opts.targets, arg)
	}

	if !opts.help && !opts.showVersion && !opts.showLicense && len(opts.targets) == 0 {
		return opts, errors.New("at least one target path is required")
	}

	return opts, nil
}

func printHelp() {
	fmt.Printf(`forcey %s

A safer command for removing stubborn files and directories on Windows.

Usage:
  forcey <path> [<path> ...]
  forcey -f <path> [<path> ...]
  forcey <path> [<path> ...] --dry-run

Default behavior:
  Targets are moved to the Recycle Bin. Forcey only bypasses the Recycle Bin
  when -f/--force is explicitly supplied.

Options:
  -f, --force          Permanently delete and bypass the Recycle Bin
  -n, --dry-run        Show the escalation plan without changing anything
      --kill-blockers  Explicitly terminate eligible blockers at the final level
      --allow-system   Permit protected Windows target locations
      --no-progress    Disable the interactive progress line
  -v, --version        Show the version
      --license        Show the license notice
  -h, --help           Show this help

Explorer integration:
  forcey context-menu install
  forcey context-menu remove
  forcey context-menu status

Examples:
  forcey .\stubborn-folder
  forcey .\folder-one ".\folder two" .\locked-file.exe
  forcey -f C:\Temp\old-folder
  forcey context-menu install

The Explorer command always uses the safe Recycle Bin mode. Blocking
applications are only terminated after a separate confirmation, unless
--kill-blockers was explicitly supplied. Protected Windows processes are
never terminated.
Licensed under GNU AGPL v3.0 only.
`, version)
}

func printLicenseNotice() {
	executable, err := os.Executable()
	if err == nil {
		licensePath := filepath.Join(filepath.Dir(executable), "LICENSE")
		if contents, readErr := os.ReadFile(licensePath); readErr == nil {
			fmt.Print(string(contents))
			return
		}
	}
	fmt.Println("forcey is licensed under the GNU Affero General Public License, version 3 only.")
	fmt.Println("This program comes with absolutely no warranty.")
	fmt.Println("The complete license is available in the source repository and release package.")
}

func resolveTargets(rawTargets []string) ([]string, error) {
	seen := map[string]bool{}
	var targets []string

	for _, raw := range rawTargets {
		expanded := expandWindowsEnvironment(raw)
		absolute, err := filepath.Abs(expanded)
		if err != nil {
			return nil, fmt.Errorf("invalid path %q: %w", raw, err)
		}
		clean := filepath.Clean(absolute)
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true

		exists, err := pathExists(clean)
		if err != nil {
			return nil, fmt.Errorf("cannot inspect %q: %w", clean, err)
		}
		if !exists {
			warn(fmt.Sprintf("Target does not exist, skipping: %s", clean))
			continue
		}
		targets = append(targets, clean)
	}

	return removeNestedTargets(targets), nil
}

func removeNestedTargets(targets []string) []string {
	ordered := append([]string(nil), targets...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return len(ordered[i]) < len(ordered[j])
	})
	filtered := make([]string, 0, len(ordered))
	for _, target := range ordered {
		redundant := false
		for _, parent := range filtered {
			if sameOrInside(target, parent) {
				redundant = true
				break
			}
		}
		if !redundant {
			filtered = append(filtered, target)
		}
	}
	return filtered
}

func expandWindowsEnvironment(value string) string {
	re := regexp.MustCompile(`%([^%]+)%`)
	value = re.ReplaceAllStringFunc(value, func(match string) string {
		name := strings.Trim(match, "%")
		if replacement, ok := os.LookupEnv(name); ok {
			return replacement
		}
		return match
	})
	return os.ExpandEnv(value)
}

func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	if errors.Is(err, os.ErrPermission) {
		return true, nil
	}
	return false, err
}

func validateTargets(targets []string, allowSystem bool) error {
	home, _ := os.UserHomeDir()
	profilesRoot := filepath.Dir(home)
	executable, _ := os.Executable()
	systemLocations := []string{
		os.Getenv("SystemRoot"),
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramFiles(x86)"),
		os.Getenv("ProgramData"),
	}

	for _, target := range targets {
		volumeRoot := filepath.VolumeName(target) + `\`
		for _, protected := range []string{volumeRoot, home, profilesRoot} {
			if protected != "" && strings.EqualFold(filepath.Clean(target), filepath.Clean(protected)) {
				return fmt.Errorf("refusing to delete protected path: %s", target)
			}
		}

		if executable != "" && sameOrInside(executable, target) {
			return errors.New("refusing to delete forcey's own executable while it is running")
		}

		if !allowSystem {
			for _, systemLocation := range systemLocations {
				if systemLocation != "" && sameOrInside(target, systemLocation) {
					return fmt.Errorf("protected system target: %s; use --allow-system only when absolutely certain", target)
				}
			}
		}
	}

	return nil
}

func sameOrInside(candidate, parent string) bool {
	candidate = filepath.Clean(candidate)
	parent = filepath.Clean(parent)
	if strings.EqualFold(candidate, parent) {
		return true
	}
	prefix := parent
	if !strings.HasSuffix(prefix, string(os.PathSeparator)) {
		prefix += string(os.PathSeparator)
	}
	return strings.HasPrefix(strings.ToLower(candidate), strings.ToLower(prefix))
}

func leaveTargetDirectory(targets []string) {
	cwd, err := os.Getwd()
	if err != nil {
		return
	}

	inside := false
	for _, target := range targets {
		if sameOrInside(cwd, target) {
			inside = true
			break
		}
	}
	if !inside {
		return
	}

	safe := filepath.Dir(cwd)
	for {
		blocked := false
		for _, target := range targets {
			if sameOrInside(safe, target) {
				blocked = true
				break
			}
		}
		if !blocked {
			break
		}
		next := filepath.Dir(safe)
		if next == safe {
			safe = filepath.VolumeName(cwd) + `\`
			break
		}
		safe = next
	}

	_ = os.Chdir(safe)
	info(fmt.Sprintf("forcey's helper process temporarily moved to: %s", safe))
}

func runLevel(level int, description string, targets []string, action func([]string)) []string {
	stage(level, description)
	action(targets)
	return existingTargets(targets)
}

func existingTargets(targets []string) []string {
	remaining := make([]string, 0, len(targets))
	for _, target := range targets {
		exists, _ := pathExists(target)
		if exists {
			remaining = append(remaining, target)
		}
	}
	return remaining
}

func isAdministrator() bool {
	result, _, _ := procIsUserAnAdmin.Call()
	return result != 0
}

func elevate(targets []string, opts options) int {
	warn(fmt.Sprintf("%d target(s) remain; administrator rights are required.", len(targets)))
	executable, err := os.Executable()
	if err != nil {
		fail(fmt.Sprintf("cannot locate forcey.exe: %v", err))
		return 5
	}

	args := []string{"--elevated"}
	if opts.permanent {
		args = append(args, "--force")
	}
	if opts.allowSystem {
		args = append(args, "--allow-system")
	}
	if opts.killBlockers {
		args = append(args, "--kill-blockers")
	}
	if opts.noProgress {
		args = append(args, "--no-progress")
	}
	if opts.background {
		args = append(args, "--background")
	}
	if opts.statusFile != "" {
		args = append(args, "--status-file", opts.statusFile)
	}
	if opts.responseFile != "" {
		args = append(args, "--response-file", opts.responseFile)
	}
	if opts.cancelFile != "" {
		args = append(args, "--cancel-file", opts.cancelFile)
	}
	if opts.cancelToken != "" {
		args = append(args, "--cancel-token", opts.cancelToken)
	}
	if opts.timingFile != "" {
		args = append(args, "--timing-file", opts.timingFile)
	}
	if opts.launcherPID > 0 {
		args = append(args, "--launcher-pid", strconv.Itoa(opts.launcherPID))
	}
	args = append(args, "--")
	args = append(args, targets...)

	if activeProgress != nil {
		activeProgress.setMessage("Waiting for administrator approval")
		activeProgress.close()
	}

	if !opts.background {
		if sudo := windowsSudo(); sudo != "" {
			info("Windows sudo is available and enabled; using sudo.")
			cmd := exec.Command(sudo, append([]string{executable}, args...)...)
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			err := cmd.Run()
			if err == nil {
				return 0
			}
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return exitErr.ExitCode()
			}
			warn("Windows sudo could not start forcey; falling back to the standard UAC prompt.")
		}
	}

	info("Using the standard UAC prompt.")
	code, err := shellExecuteRunAs(executable, args, opts.background)
	if err != nil {
		fail(fmt.Sprintf("elevation failed: %v", err))
		return 5
	}
	return code
}

// cancellationRequested accepts only a token issued by the GUI in its
// private, random per-job directory.  This prevents another process from
// cancelling an unrelated job by guessing a global file name.
func cancellationRequested(opts options) bool {
	if opts.cancelFile == "" || opts.cancelToken == "" {
		return false
	}
	contents, err := os.ReadFile(opts.cancelFile)
	return err == nil && strings.TrimSpace(string(contents)) == opts.cancelToken
}

func cancelled(reporter *progressReporter) int {
	if reporter != nil {
		reporter.cancelled("Cancelled. Items already moved to the Recycle Bin were not restored.")
	}
	return 1223 // ERROR_CANCELLED: distinct, Windows-recognisable cooperative cancellation code.
}

func windowsSudo() string {
	path, err := exec.LookPath("sudo.exe")
	if err != nil {
		return ""
	}

	policyKey := `HKLM\SOFTWARE\Policies\Microsoft\Windows\Sudo`
	for _, valueName := range []string{"EnableSudo", "Enabled"} {
		if value, ok := queryRegistryDword(policyKey, valueName); ok && value == 0 {
			return ""
		}
	}
	value, ok := queryRegistryDword(`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Sudo`, "Enabled")
	if !ok || value == 0 {
		return ""
	}
	return path
}

func queryRegistryDword(key, name string) (uint64, bool) {
	output, err := exec.Command("reg.exe", "query", key, "/v", name).CombinedOutput()
	if err != nil {
		return 0, false
	}
	re := regexp.MustCompile(`(?i)REG_DWORD\s+0x([0-9a-f]+)`)
	match := re.FindStringSubmatch(string(output))
	if len(match) != 2 {
		return 0, false
	}
	value, err := strconv.ParseUint(match[1], 16, 64)
	return value, err == nil
}

func shellExecuteRunAs(executable string, args []string, hidden bool) (int, error) {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(executable)
	parameters, _ := syscall.UTF16PtrFromString(joinWindowsArgs(args))

	show := int32(swShownormal)
	if hidden {
		show = 0
	}
	info := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: parameters,
		nShow:        show,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))

	result, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		return 0, callErr
	}
	defer procCloseHandle.Call(uintptr(info.hProcess))

	procWaitForSingleObj.Call(uintptr(info.hProcess), infinite)
	var exitCode uint32
	result, _, callErr = procGetExitCode.Call(uintptr(info.hProcess), uintptr(unsafe.Pointer(&exitCode)))
	if result == 0 {
		return 0, callErr
	}
	return int(exitCode), nil
}

func joinWindowsArgs(args []string) string {
	escaped := make([]string, len(args))
	for i, arg := range args {
		escaped[i] = syscall.EscapeArg(arg)
	}
	return strings.Join(escaped, " ")
}

func getHandleExecutable() (string, error) {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		return "", errors.New("LOCALAPPDATA is unavailable")
	}

	name := "handle64.exe"
	if runtime.GOARCH == "386" {
		name = "handle.exe"
	}

	directory := filepath.Join(localAppData, "forcey", "bin")
	path := filepath.Join(directory, name)
	if exists, _ := pathExists(path); exists {
		if verifyAuthenticode(path) == nil {
			return path, nil
		}
		_ = os.Remove(path)
	}

	info(fmt.Sprintf("Downloading Microsoft Sysinternals %s; the final force level is needed.", name))
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", err
	}

	client := &http.Client{Timeout: 90 * time.Second}
	response, err := client.Get("https://live.sysinternals.com/" + name)
	if err != nil {
		return "", fmt.Errorf("could not download Sysinternals Handle: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Sysinternals download returned HTTP %d", response.StatusCode)
	}

	file, err := os.CreateTemp(directory, name+".*.download")
	if err != nil {
		return "", err
	}
	temporary := file.Name()
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, hash), response.Body)
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(temporary)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return "", closeErr
	}

	if err := verifyAuthenticode(temporary); err != nil {
		_ = os.Remove(temporary)
		return "", fmt.Errorf("downloaded Sysinternals executable failed signature validation (%s): %w", hex.EncodeToString(hash.Sum(nil)), err)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		// Another Forcey job may have completed the same authenticated
		// download first. Reuse its verified cache entry instead of allowing
		// the two jobs to interfere with one another.
		if verifyAuthenticode(path) == nil {
			return path, nil
		}
		return "", err
	}
	if err := verifyAuthenticode(path); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("cached Sysinternals executable failed final signature validation: %w", err)
	}
	return path, nil
}

func verifyAuthenticode(path string) error {
	escaped := strings.ReplaceAll(path, "'", "''")
	script := fmt.Sprintf("$s=Get-AuthenticodeSignature -LiteralPath '%s'; if($s.Status -eq 'Valid' -and $s.SignerCertificate.Subject -match 'Microsoft'){exit 0}else{exit 1}", escaped)
	for _, shell := range []string{"pwsh.exe", "powershell.exe"} {
		if shellPath, err := exec.LookPath(shell); err == nil {
			cmd := exec.Command(shellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			if cmd.Run() == nil {
				return nil
			}
		}
	}
	return errors.New("Microsoft Authenticode signature could not be verified")
}

func findLocks(handleExe string, targets []string) []handleLock {
	re := regexp.MustCompile(`^(.+?)\s+pid:\s*(\d+)\s+type:\s*\S+\s+([0-9A-Fa-f]+):\s*(.+)$`)
	seen := map[string]bool{}
	var locks []handleLock

	for _, target := range targets {
		output, _ := exec.Command(handleExe, "-accepteula", "-nobanner", target).CombinedOutput()
		for _, line := range strings.Split(string(output), "\n") {
			match := re.FindStringSubmatch(strings.TrimSpace(line))
			if len(match) != 5 {
				continue
			}
			pid, err := strconv.Atoi(match[2])
			if err != nil {
				continue
			}
			lockedPath := strings.TrimSpace(match[4])
			if !sameOrInside(lockedPath, target) {
				continue
			}
			key := fmt.Sprintf("%d:%s", pid, strings.ToLower(match[3]))
			if seen[key] {
				continue
			}
			seen[key] = true
			locks = append(locks, handleLock{
				process: strings.TrimSpace(match[1]),
				pid:     pid,
				handle:  match[3],
				path:    lockedPath,
			})
		}
	}

	sort.Slice(locks, func(i, j int) bool {
		if locks[i].pid == locks[j].pid {
			return locks[i].handle < locks[j].handle
		}
		return locks[i].pid < locks[j].pid
	})
	return locks
}

func printDeleted(original, remaining []string) {
	if activeProgress != nil {
		activeProgress.beforeLog()
	}
	remainingSet := map[string]bool{}
	for _, target := range remaining {
		remainingSet[strings.ToLower(target)] = true
	}
	for _, target := range original {
		if !remainingSet[strings.ToLower(target)] {
			fmt.Printf("  + %s\n", target)
		}
	}
}

func printResults(original, remaining []string) {
	if activeProgress != nil {
		activeProgress.beforeLog()
	}
	remainingSet := map[string]bool{}
	for _, target := range remaining {
		remainingSet[strings.ToLower(target)] = true
	}
	fmt.Println()
	for _, target := range original {
		if remainingSet[strings.ToLower(target)] {
			fmt.Printf("  x %s\n", target)
		} else {
			fmt.Printf("  + %s\n", target)
		}
	}
}

func success(targets []string, level int, permanent bool) int {
	printResults(targets, nil)
	if activeProgress != nil {
		activeProgress.complete(0, completionMessage(permanent, level))
	}
	fmt.Printf("✨ %s\n", successMessage(permanent, level))
	return 0
}

func successMessage(permanent bool, level int) string {
	if permanent {
		return fmt.Sprintf("forcey permanently deleted everything at force level %d.", level)
	}
	return fmt.Sprintf("forcey moved everything to the Recycle Bin at force level %d.", level)
}

func completionMessage(permanent bool, level int) string {
	if permanent {
		return fmt.Sprintf("Permanent deletion completed at force level %d", level)
	}
	return fmt.Sprintf("Moved to Recycle Bin at force level %d", level)
}

func levelDescription(level int, permanent bool) string {
	if permanent {
		switch level {
		case 1:
			return "normal permanent deletion"
		case 2:
			return "clearing restrictive attributes and retrying permanent deletion"
		case 3:
			return "permanent deletion with administrator rights"
		case 4:
			return "administrator attribute cleanup and permanent deletion"
		case 5:
			return "resetting permissions and permanently deleting"
		case 6:
			return "taking ownership and permanently deleting"
		default:
			return "waiting for transient handles, then checking blockers before the final permanent retry"
		}
	}

	switch level {
	case 1:
		return "moving targets to the Recycle Bin"
	case 2:
		return "clearing restrictive attributes and retrying the Recycle Bin"
	case 3:
		return "moving targets to the Recycle Bin with administrator rights"
	case 4:
		return "administrator attribute cleanup and Recycle Bin retry"
	case 5:
		return "resetting permissions and retrying the Recycle Bin"
	case 6:
		return "taking ownership and retrying the Recycle Bin"
	default:
		return "waiting for transient handles, then checking blockers before the final Recycle Bin retry"
	}
}

func stage(level int, description string) {
	timingMark(fmt.Sprintf("level-%d:%s", level, description))
	if activeProgress != nil {
		activeProgress.beforeLog()
		activeProgress.beginStage(level, description)
	}
	fmt.Println()
	fmt.Printf("[forcey] Level %d/7: %s\n", level, description)
}

func info(message string) {
	if activeProgress != nil {
		activeProgress.beforeLog()
		activeProgress.setMessage(cleanStatusMessage(message))
	}
	fmt.Printf("[forcey] %s\n", message)
}

func warn(message string) {
	if activeProgress != nil {
		activeProgress.beforeLog()
		activeProgress.setMessage(cleanStatusMessage(message))
	}
	fmt.Printf("[forcey] %s\n", message)
}

func fail(message string) {
	if activeProgress != nil {
		activeProgress.beforeLog()
		activeProgress.failed(1, cleanStatusMessage(message))
	}
	fmt.Fprintf(os.Stderr, "[forcey] %s\n", message)
}
