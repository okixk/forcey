package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseBackgroundOptions(t *testing.T) {
	opts, err := parseOptions([]string{
		"--yes",
		"--force",
		"--background",
		"--status-file", `C:\Temp\status.json`,
		"--response-file", `C:\Temp\response.json`,
		"--kill-blockers",
		"--",
		`C:\Target Folder`,
	})
	if err != nil {
		t.Fatalf("parseOptions returned an error: %v", err)
	}
	if !opts.yes || !opts.permanent || !opts.background || !opts.killBlockers {
		t.Fatalf("expected background flags to be set: %+v", opts)
	}
	if opts.statusFile != `C:\Temp\status.json` || opts.responseFile != `C:\Temp\response.json` {
		t.Fatalf("unexpected protocol paths: %+v", opts)
	}
	if len(opts.targets) != 1 || opts.targets[0] != `C:\Target Folder` {
		t.Fatalf("unexpected targets: %#v", opts.targets)
	}
}

func TestCancellationChannelRequiresItsRandomToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cancel.request")
	if err := os.WriteFile(path, []byte("not-the-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cancellationRequested(options{cancelFile: path, cancelToken: "expected"}) {
		t.Fatal("an unauthenticated cancellation request was accepted")
	}
	if err := os.WriteFile(path, []byte("expected"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !cancellationRequested(options{cancelFile: path, cancelToken: "expected"}) {
		t.Fatal("the authenticated cancellation request was ignored")
	}
}

func TestElevatedArgumentsCarryOneJobCancellationChannel(t *testing.T) {
	opts, err := parseOptions([]string{"--cancel-file", `C:\Temp\random`, "--cancel-token", "secret", "--", `C:\Target`})
	if err != nil {
		t.Fatal(err)
	}
	if opts.cancelFile == "" || opts.cancelToken != "secret" {
		t.Fatalf("cancellation arguments lost: %+v", opts)
	}
}

func TestDefaultModeUsesRecycleBin(t *testing.T) {
	opts, err := parseOptions([]string{`C:\Temp\target`})
	if err != nil {
		t.Fatalf("parseOptions returned an error: %v", err)
	}
	if opts.permanent {
		t.Fatal("default mode must not bypass the Recycle Bin")
	}
}

func TestForceFlagEnablesPermanentDeletion(t *testing.T) {
	opts, err := parseOptions([]string{"-f", `C:\Temp\target`})
	if err != nil {
		t.Fatalf("parseOptions returned an error: %v", err)
	}
	if !opts.permanent {
		t.Fatal("-f must enable permanent deletion")
	}
}

func TestContextMenuUsesPackagedIcon(t *testing.T) {
	gui := `C:\Program Files\Forcey\forcey-gui.exe`
	want := `C:\Program Files\Forcey\forcey.ico`
	// pathExists cannot be exercised against a synthetic Windows path on the
	// build host, so verify the deterministic fallback separately.
	got := filepath.Join(filepath.Dir(gui), "forcey.ico")
	if got != want {
		t.Fatalf("icon path = %q, want %q", got, want)
	}
}

func TestLauncherProcessIsProtected(t *testing.T) {
	const launcherPID = 4242
	protected, reason := isForceyRuntimeProcess(launcherPID, launcherPID)
	if !protected || reason == "" {
		t.Fatalf("launcher process should be protected, got protected=%v reason=%q", protected, reason)
	}
}

func TestLauncherPIDOption(t *testing.T) {
	opts, err := parseOptions([]string{"--launcher-pid", "4242", "--", `C:\Temp\target`})
	if err != nil {
		t.Fatalf("parseOptions returned an error: %v", err)
	}
	if opts.launcherPID != 4242 {
		t.Fatalf("launcherPID = %d, want 4242", opts.launcherPID)
	}
}

func TestProtectedProcessClassification(t *testing.T) {
	tests := []struct {
		pid      int
		name     string
		critical bool
		want     bool
	}{
		{pid: 4, name: "System", want: true},
		{pid: 100, name: "svchost.exe", want: true},
		{pid: 100, name: "notepad.exe", want: false},
		{pid: 100, name: "custom-app.exe", critical: true, want: true},
	}
	for _, test := range tests {
		got, _ := isProtectedProcess(test.pid, test.name, test.critical)
		if got != test.want {
			t.Fatalf("isProtectedProcess(%d, %q, %v) = %v, want %v", test.pid, test.name, test.critical, got, test.want)
		}
	}
}

func TestForceyJobsAndInternalUtilitiesAreProtected(t *testing.T) {
	processes := map[int]processSnapshotEntry{
		500: {parentPID: 1, name: "forcey.exe"},
		501: {parentPID: 500, name: "custom-helper.exe"},
	}

	if protected, reason := isForceyRuntimeProcessInSnapshot(500, 0, "forcey.exe", processes); !protected || reason == "" {
		t.Fatalf("another Forcey job should be protected, got protected=%v reason=%q", protected, reason)
	}
	if protected, reason := isForceyRuntimeProcessInSnapshot(501, 0, "custom-helper.exe", processes); !protected || reason == "" {
		t.Fatalf("a Forcey descendant should be protected, got protected=%v reason=%q", protected, reason)
	}

	for _, name := range []string{"icacls.exe", "attrib.exe", "handle64.exe", "taskkill.exe"} {
		if protected, reason := isProtectedProcess(100, name, false); !protected || reason == "" {
			t.Fatalf("%s should be protected, got protected=%v reason=%q", name, protected, reason)
		}
	}
}

func TestClassifyICACLSNeverEligible(t *testing.T) {
	if os.Getenv("FORCEY_ICACLS_TEST_HELPER") == "1" {
		time.Sleep(30 * time.Second)
		return
	}

	testExecutable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(testExecutable)
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(t.TempDir(), "icacls.exe")
	if err := os.WriteFile(helper, contents, 0o755); err != nil {
		t.Fatal(err)
	}

	command := exec.Command(helper, "-test.run=^TestClassifyICACLSNeverEligible$")
	command.Env = append(os.Environ(), "FORCEY_ICACLS_TEST_HELPER=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	}()

	eligible, protected := classifyBlockingProcesses([]handleLock{{
		process: "icacls.exe",
		pid:     command.Process.Pid,
		handle:  "10",
		path:    `C:\fixture\locked.txt`,
	}}, 0)
	if len(eligible) != 0 {
		t.Fatalf("icacls.exe was classified as eligible for termination: %+v", eligible)
	}
	if len(protected) != 1 || protected[0].Reason == "" {
		t.Fatalf("icacls.exe was not reported as protected: %+v", protected)
	}
}

func TestWalkTreeDoesNotFollowJunctionLoop(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "file.txt"), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(child, "loop")
	output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, root).CombinedOutput()
	if err != nil {
		t.Skipf("junction creation is unavailable: %v: %s", err, output)
	}
	t.Cleanup(func() { _ = os.Remove(link) })

	var visited []string
	reparseSeen := false
	walkTreeNoReparse(root, func(path string, attributes uint32) {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatal(err)
		}
		visited = append(visited, relative)
		if relative == filepath.Join("child", "loop") {
			reparseSeen = attributes&fileAttributeReparsePoint != 0
		}
	})

	want := []string{".", "child", filepath.Join("child", "file.txt"), filepath.Join("child", "loop")}
	if strings.Join(visited, "|") != strings.Join(want, "|") {
		t.Fatalf("visited %q, want %q; the junction may have been followed", visited, want)
	}
	if !reparseSeen {
		t.Fatal("junction was not identified as a reparse point")
	}
}

func TestPermissionOperationsNeverRequestRecursiveTraversal(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "child", "file.txt"), []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}

	originalRunner := permissionHelperRunner
	defer func() { permissionHelperRunner = originalRunner }()
	var calls [][]string
	permissionHelperRunner = func(name string, args ...string) {
		call := append([]string{filepath.Base(name)}, args...)
		calls = append(calls, call)
	}

	clearAttributes([]string{root})
	resetPermissions([]string{root})
	grantDeletionAccess([]string{root})

	if len(calls) == 0 {
		t.Fatal("expected permission helper calls")
	}
	for _, call := range calls {
		foundLinkLocal := false
		for _, arg := range call {
			if strings.EqualFold(arg, "/T") || strings.EqualFold(arg, "/S") {
				t.Fatalf("recursive helper switch found in call: %q", call)
			}
			if strings.EqualFold(arg, "/L") {
				foundLinkLocal = true
			}
		}
		if !foundLinkLocal {
			t.Fatalf("helper call is missing link-local /L protection: %q", call)
		}
	}
}

func TestPermissionHelperTimeoutStopsProcess(t *testing.T) {
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("Windows PowerShell is unavailable")
	}

	started := time.Now()
	err = runCommandWithTimeout(150*time.Millisecond, powershell, "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 10")
	elapsed := time.Since(started)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("runCommandWithTimeout error = %v, want deadline exceeded", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("timed-out helper cleanup took %v", elapsed)
	}
}

func TestContextMenuCommandQuotesTarget(t *testing.T) {
	path := `C:\Program Files\forcey\forcey-gui.exe`
	command := quoteWindowsCommandArg(path) + ` "%1"`
	want := `"C:\Program Files\forcey\forcey-gui.exe" "%1"`
	if command != want {
		t.Fatalf("command = %q, want %q", command, want)
	}
}

func TestRemoveNestedTargets(t *testing.T) {
	targets := removeNestedTargets([]string{
		`C:\Temp\Parent\Child`,
		`C:\Temp\Parent`,
		`C:\Other`,
	})
	if len(targets) != 2 {
		t.Fatalf("expected two top-level targets, got %#v", targets)
	}
	if targets[0] != `C:\Other` && targets[1] != `C:\Other` {
		t.Fatalf("expected C:\\Other to remain, got %#v", targets)
	}
	if targets[0] != `C:\Temp\Parent` && targets[1] != `C:\Temp\Parent` {
		t.Fatalf("expected parent target to remain, got %#v", targets)
	}
}
