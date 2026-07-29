package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"forcey/internal/protocol"
)

const processQueryLimitedInformation = 0x1000

var (
	procOpenProcess               = kernel32.NewProc("OpenProcess")
	procIsProcessCritical         = kernel32.NewProc("IsProcessCritical")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
)

var protectedProcessNames = map[string]string{
	"system":                      "Windows kernel",
	"system idle process":         "Windows kernel",
	"registry":                    "Windows registry",
	"memory compression":          "Windows memory manager",
	"smss.exe":                    "Windows session manager",
	"csrss.exe":                   "Windows client/server runtime",
	"wininit.exe":                 "Windows startup process",
	"services.exe":                "Windows service controller",
	"lsass.exe":                   "Windows security authority",
	"winlogon.exe":                "Windows sign-in process",
	"svchost.exe":                 "Windows service host",
	"fontdrvhost.exe":             "Windows font driver host",
	"dwm.exe":                     "Windows desktop compositor",
	"sihost.exe":                  "Windows shell infrastructure",
	"taskhostw.exe":               "Windows task host",
	"audiodg.exe":                 "Windows audio engine",
	"explorer.exe":                "Windows shell",
	"searchhost.exe":              "Windows search shell",
	"startmenuexperiencehost.exe": "Windows Start menu",
	"shellexperiencehost.exe":     "Windows shell experience",
	"runtimebroker.exe":           "Windows app broker",
	"forcey.exe":                  "another active Forcey job",
	"forcey-gui.exe":              "Forcey's Explorer interface",
	"icacls.exe":                  "Forcey's permission helper",
	"attrib.exe":                  "Forcey's attribute helper",
	"handle.exe":                  "Forcey's blocker-inspection helper",
	"handle64.exe":                "Forcey's blocker-inspection helper",
	"taskkill.exe":                "Forcey's blocker-termination helper",
}

type processSnapshotEntry struct {
	parentPID int
	name      string
}

func classifyBlockingProcesses(locks []handleLock, launcherPID int) (eligible, protected []protocol.BlockingProcess) {
	type aggregate struct {
		name  string
		pid   int
		files map[string]bool
	}

	byPID := map[int]*aggregate{}
	for _, lock := range locks {
		item := byPID[lock.pid]
		if item == nil {
			item = &aggregate{name: lock.process, pid: lock.pid, files: map[string]bool{}}
			byPID[lock.pid] = item
		}
		if lock.path != "" {
			item.files[lock.path] = true
		}
	}

	pids := make([]int, 0, len(byPID))
	for pid := range byPID {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	processes := snapshotProcesses()

	for _, pid := range pids {
		item := byPID[pid]
		imagePath, apiCritical, queried := queryProcessSafety(pid)
		name := strings.TrimSpace(item.name)
		if name == "" && imagePath != "" {
			name = filepath.Base(imagePath)
		}
		if name == "" {
			name = "unknown process"
		}

		files := make([]string, 0, len(item.files))
		for path := range item.files {
			files = append(files, path)
		}
		sort.Strings(files)

		entry := protocol.BlockingProcess{
			Name:  name,
			PID:   pid,
			Path:  imagePath,
			Files: files,
		}
		safetyName := name
		if imagePath != "" {
			safetyName = filepath.Base(imagePath)
		}
		if !queried {
			entry.Reason = "Forcey could not verify that this process is safe to terminate"
			protected = append(protected, entry)
		} else if runtimeProtected, reason := isForceyRuntimeProcessInSnapshot(pid, launcherPID, safetyName, processes); runtimeProtected {
			entry.Reason = reason
			protected = append(protected, entry)
		} else if critical, reason := isProtectedProcess(pid, safetyName, apiCritical); critical {
			entry.Reason = reason
			protected = append(protected, entry)
		} else {
			eligible = append(eligible, entry)
		}
	}
	return eligible, protected
}

func queryProcessSafety(pid int) (imagePath string, critical bool, queried bool) {
	if pid <= 0 {
		return "", true, false
	}
	handle, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if handle == 0 {
		return "", false, false
	}
	defer procCloseHandle.Call(handle)
	queried = true

	var criticalFlag int32
	if result, _, _ := procIsProcessCritical.Call(handle, uintptr(unsafe.Pointer(&criticalFlag))); result != 0 {
		critical = criticalFlag != 0
	}

	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	if result, _, _ := procQueryFullProcessImageName.Call(
		handle,
		0,
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&size)),
	); result != 0 && size > 0 {
		imagePath = syscallUTF16ToString(buffer[:size])
	}
	return imagePath, critical, queried
}

func syscallUTF16ToString(value []uint16) string {
	for index, unit := range value {
		if unit == 0 {
			value = value[:index]
			break
		}
	}
	return string(utf16Decode(value))
}

func utf16Decode(value []uint16) []rune {
	result := make([]rune, 0, len(value))
	for index := 0; index < len(value); index++ {
		unit := value[index]
		if unit >= 0xD800 && unit <= 0xDBFF && index+1 < len(value) {
			next := value[index+1]
			if next >= 0xDC00 && next <= 0xDFFF {
				result = append(result, rune(0x10000+(uint32(unit-0xD800)<<10)+uint32(next-0xDC00)))
				index++
				continue
			}
		}
		result = append(result, rune(unit))
	}
	return result
}

func isForceyRuntimeProcess(pid, launcherPID int) (bool, string) {
	return isForceyRuntimeProcessInSnapshot(pid, launcherPID, "", snapshotProcesses())
}

func isForceyRuntimeProcessInSnapshot(pid, launcherPID int, name string, processes map[int]processSnapshotEntry) (bool, string) {
	if pid == os.Getpid() {
		return true, "Forcey's own process"
	}
	if launcherPID > 0 && pid == launcherPID {
		return true, "the terminal or application that launched Forcey; close it or move it out of the target manually"
	}
	if entry, ok := processes[pid]; ok && name == "" {
		name = entry.name
	}
	if isForceyExecutableName(name) {
		return true, "another active Forcey job"
	}
	if reason, ok := protectedProcessNames[strings.ToLower(filepath.Base(strings.TrimSpace(name)))]; ok {
		return true, reason
	}

	visited := map[int]bool{}
	for current := pid; current > 0 && !visited[current]; {
		visited[current] = true
		entry, ok := processes[current]
		if !ok {
			break
		}
		if current != pid && isForceyExecutableName(entry.name) {
			return true, "a helper process belonging to an active Forcey job"
		}
		if entry.parentPID == os.Getpid() {
			return true, "a helper process belonging to this Forcey job"
		}
		current = entry.parentPID
	}
	return false, ""
}

func isForceyExecutableName(name string) bool {
	switch strings.ToLower(filepath.Base(strings.TrimSpace(name))) {
	case "forcey.exe", "forcey-gui.exe":
		return true
	default:
		return false
	}
}

func snapshotProcesses() map[int]processSnapshotEntry {
	result := map[int]processSnapshotEntry{}
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return result
	}
	defer syscall.CloseHandle(snapshot)

	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := syscall.Process32First(snapshot, &entry); err != nil {
		return result
	}
	for {
		result[int(entry.ProcessID)] = processSnapshotEntry{
			parentPID: int(entry.ParentProcessID),
			name:      syscallUTF16ToString(entry.ExeFile[:]),
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		if err := syscall.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return result
}

func isProtectedProcess(pid int, name string, apiCritical bool) (bool, string) {
	if pid <= 4 {
		return true, "Windows kernel process"
	}
	if apiCritical {
		return true, "Windows marks this process as critical"
	}
	normalized := strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	if reason, ok := protectedProcessNames[normalized]; ok {
		return true, reason
	}
	return false, ""
}

func printBlockingProcesses(title string, processes []protocol.BlockingProcess) {
	if len(processes) == 0 {
		return
	}
	warn(title)
	for _, process := range processes {
		fmt.Printf("  - %s (PID %d)", process.Name, process.PID)
		if process.Reason != "" {
			fmt.Printf(" — %s", process.Reason)
		}
		fmt.Println()
		for index, path := range process.Files {
			if index >= 3 {
				fmt.Printf("      … and %d more handle(s)\n", len(process.Files)-index)
				break
			}
			fmt.Printf("      %s\n", path)
		}
	}
}

func askToTerminateBlockers(opts options, eligible, protected []protocol.BlockingProcess) bool {
	if activeProgress != nil {
		activeProgress.pauseConsole()
		defer activeProgress.resumeConsole()
		activeProgress.recordBlockers(eligible, protected)
	}
	printBlockingProcesses("Applications still blocking removal:", eligible)
	printBlockingProcesses("Protected processes were detected and will not be terminated:", protected)

	if len(eligible) == 0 {
		return false
	}
	if opts.killBlockers {
		warn("--kill-blockers was supplied; terminating eligible blocking applications.")
		return true
	}
	if opts.background && opts.responseFile != "" {
		return waitForBackgroundDecision(opts.responseFile, eligible, protected)
	}
	if !isConsoleFile(os.Stdin) {
		warn("No interactive console is available. Re-run with --kill-blockers to explicitly terminate eligible blockers.")
		return false
	}

	warn("Terminating these applications can discard unsaved work.")
	fmt.Print("Terminate the listed non-system applications now? [y/N]: ")
	reader := bufio.NewReader(os.Stdin)
	answer, _ := reader.ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

func waitForBackgroundDecision(responseFile string, eligible, protected []protocol.BlockingProcess) bool {
	promptID := strconv.FormatInt(time.Now().UnixNano(), 36)
	_ = os.Remove(responseFile)
	if activeProgress != nil {
		activeProgress.awaitingDecision(promptID, eligible, protected)
	}

	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		contents, err := os.ReadFile(responseFile)
		if err == nil {
			var decision protocol.Decision
			if json.Unmarshal(contents, &decision) == nil && decision.PromptID == promptID {
				_ = os.Remove(responseFile)
				if activeProgress != nil {
					activeProgress.resume("Continuing after blocker decision")
				}
				return decision.Terminate
			}
		}
		time.Sleep(150 * time.Millisecond)
	}

	if activeProgress != nil {
		activeProgress.resume("Blocker decision timed out")
	}
	warn("Timed out waiting for the blocker decision; no applications were terminated.")
	return false
}

func terminateBlockingProcesses(processes []protocol.BlockingProcess, launcherPID int) int {
	if len(processes) == 0 {
		return 0
	}
	taskkill := filepath.Join(os.Getenv("SystemRoot"), "System32", "taskkill.exe")
	failures := 0
	processSnapshot := snapshotProcesses()
	for _, process := range processes {
		currentPath, apiCritical, queried := queryProcessSafety(process.PID)
		if !queried {
			warn(fmt.Sprintf("Refusing to terminate PID %d because its safety could not be re-verified", process.PID))
			failures++
			continue
		}
		if currentPath == "" {
			warn(fmt.Sprintf("Refusing to terminate PID %d because its executable path could not be re-verified", process.PID))
			failures++
			continue
		}
		currentName := process.Name
		currentName = filepath.Base(currentPath)
		if process.Path != "" && currentPath != "" && !strings.EqualFold(filepath.Clean(process.Path), filepath.Clean(currentPath)) {
			warn(fmt.Sprintf("Refusing to terminate PID %d because it now belongs to a different executable", process.PID))
			failures++
			continue
		}
		if process.Path == "" && !strings.EqualFold(filepath.Base(process.Name), currentName) {
			warn(fmt.Sprintf("Refusing to terminate PID %d because its process name changed", process.PID))
			failures++
			continue
		}
		if runtimeProtected, reason := isForceyRuntimeProcessInSnapshot(process.PID, launcherPID, currentName, processSnapshot); runtimeProtected {
			warn(fmt.Sprintf("Refusing to terminate protected process %s (PID %d): %s", process.Name, process.PID, reason))
			failures++
			continue
		}
		if critical, reason := isProtectedProcess(process.PID, currentName, apiCritical); critical {
			warn(fmt.Sprintf("Refusing to terminate protected process %s (PID %d): %s", process.Name, process.PID, reason))
			failures++
			continue
		}
		warn(fmt.Sprintf("Terminating %s (PID %d)", process.Name, process.PID))
		cmd := exec.Command(taskkill, "/PID", strconv.Itoa(process.PID), "/F")
		output, err := cmd.CombinedOutput()
		if err != nil {
			message := strings.TrimSpace(string(output))
			if message == "" {
				message = err.Error()
			}
			warn(fmt.Sprintf("Could not terminate PID %d: %s", process.PID, message))
			failures++
		}
	}
	return failures
}
