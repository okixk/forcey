package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"forcey/internal/protocol"
)

const stallThreshold = 10 * time.Second

var (
	activeProgress     *progressReporter
	procGetConsoleMode = kernel32.NewProc("GetConsoleMode")
)

type progressReporter struct {
	mu sync.Mutex

	statusFile string
	console    bool
	startedAt  time.Time
	stageAt    time.Time
	lastMoveAt time.Time

	status protocol.Status

	stop          chan struct{}
	done          chan struct{}
	lineShown     bool
	consolePaused bool
	spinnerPos    int
}

func newProgressReporter(statusFile string, background, noProgress bool) *progressReporter {
	now := time.Now()
	r := &progressReporter{
		statusFile: statusFile,
		console:    !background && !noProgress && isConsoleFile(os.Stdout),
		startedAt:  now,
		stageAt:    now,
		lastMoveAt: now,
		status: protocol.Status{
			State:   "running",
			Message: "Preparing removal",
		},
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	activeProgress = r
	go r.loop()
	return r
}

func (r *progressReporter) close() {
	if r == nil {
		return
	}
	select {
	case <-r.stop:
	default:
		close(r.stop)
	}
	<-r.done
	r.beforeLog()
	if activeProgress == r {
		activeProgress = nil
	}
}

func (r *progressReporter) loop() {
	defer close(r.done)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.flush(false)
		case <-r.stop:
			r.flush(true)
			return
		}
	}
}

func (r *progressReporter) beginStage(level int, name string) {
	if r == nil {
		return
	}
	now := time.Now()
	r.mu.Lock()
	r.stageAt = now
	r.lastMoveAt = now
	r.status.State = "running"
	r.status.Stage = level
	r.status.StageName = name
	r.status.Message = name
	// Stage labels change, but the job progress never restarts.  A tree can
	// survive into a recovery stage and users must not see a backwards jump.
	r.status.Stalled = false
	r.status.PromptID = ""
	r.status.Blockers = nil
	r.status.Protected = nil
	r.status.Error = ""
	r.mu.Unlock()
	r.flush(false)
}

func (r *progressReporter) scanned(totalItems, totalBytes, directories int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.TotalItems, r.status.TotalBytes, r.status.Directories = totalItems, totalBytes, directories
	r.status.CompletedItems, r.status.CompletedBytes = 0, 0
	r.status.ETASeconds = 0
	r.mu.Unlock()
}

func (r *progressReporter) setMessage(message string) {
	if r == nil || message == "" {
		return
	}
	r.mu.Lock()
	if r.status.State == "running" {
		r.status.Message = message
		r.lastMoveAt = time.Now()
	}
	r.mu.Unlock()
}

func (r *progressReporter) beginScan() {
	if r == nil {
		return
	}
	now := time.Now()
	r.mu.Lock()
	r.stageAt = now
	r.lastMoveAt = now
	r.status.State = "scanning"
	r.status.Message = "Scanning files and folders"
	r.status.CurrentPath = ""
	r.status.CompletedItems = 0
	r.status.TotalItems = 0
	r.status.CompletedBytes = 0
	r.status.TotalBytes = 0
	r.status.ETASeconds = 0
	r.status.EstimatedProgress = false
	r.status.Stalled = false
	r.mu.Unlock()
}

func (r *progressReporter) scanProgress(path string, items, bytes int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "scanning"
	r.status.CurrentPath = path
	r.status.CompletedItems = items
	r.status.CompletedBytes = bytes
	r.lastMoveAt = time.Now()
	r.mu.Unlock()
}

func (r *progressReporter) beginOperation(totalItems, totalBytes int64, message string) {
	if r == nil {
		return
	}
	now := time.Now()
	r.mu.Lock()
	r.stageAt = now
	r.lastMoveAt = now
	r.status.State = "deleting"
	if message == "" {
		message = "Removing"
	}
	r.status.Message = message
	r.status.CurrentPath = ""
	if r.status.TotalItems == 0 {
		r.status.TotalItems = totalItems
	}
	if r.status.TotalBytes == 0 {
		r.status.TotalBytes = totalBytes
	}
	r.status.Stalled = false
	r.mu.Unlock()
}

func (r *progressReporter) current(path string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "deleting"
	r.status.CurrentPath = path
	r.lastMoveAt = time.Now()
	r.status.Stalled = false
	r.mu.Unlock()
}

func (r *progressReporter) estimate(path string, fraction float64) {
	if r == nil {
		return
	}
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	r.mu.Lock()
	r.status.State = "deleting"
	r.status.Message = "Moving to Recycle Bin"
	r.status.CurrentPath = path
	if r.status.TotalItems > 0 {
		candidate := int64(fraction*float64(r.status.TotalItems) + .5)
		if candidate > r.status.CompletedItems {
			r.status.CompletedItems = candidate
		}
	} else {
		r.status.TotalItems, r.status.CompletedItems = 1000, int64(fraction*1000+.5)
	}
	r.status.EstimatedProgress = true
	r.lastMoveAt = time.Now()
	r.status.Stalled = false
	r.mu.Unlock()
}

func (r *progressReporter) advance(path string, size int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "deleting"
	r.status.CurrentPath = path
	if r.status.TotalItems == 0 || r.status.CompletedItems < r.status.TotalItems {
		r.status.CompletedItems++
	}
	if r.status.TotalItems > 0 && r.status.CompletedItems > r.status.TotalItems {
		r.status.TotalItems = r.status.CompletedItems
	}
	if size > 0 {
		r.status.CompletedBytes += size
		if r.status.TotalBytes > 0 && r.status.CompletedBytes > r.status.TotalBytes {
			r.status.TotalBytes = r.status.CompletedBytes
		}
	}
	r.lastMoveAt = time.Now()
	r.status.Stalled = false
	r.mu.Unlock()
}

func (r *progressReporter) cancelled(message string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State, r.status.Message, r.status.ExitCode = "cancelled", message, 1223
	r.status.CancellationRequested = true
	r.mu.Unlock()
	r.flush(true)
}

func (r *progressReporter) awaitingDecision(promptID string, blockers, protected []protocol.BlockingProcess) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "awaiting_blocker_decision"
	r.status.Message = "Blocking applications found"
	r.status.PromptID = promptID
	r.status.Blockers = blockers
	r.status.Protected = protected
	r.status.Stalled = false
	r.mu.Unlock()
	r.flush(true)
}

func (r *progressReporter) recordBlockers(blockers, protected []protocol.BlockingProcess) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.Blockers = blockers
	r.status.Protected = protected
	r.mu.Unlock()
}

func (r *progressReporter) resume(message string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "running"
	r.status.Message = message
	r.status.PromptID = ""
	r.lastMoveAt = time.Now()
	r.mu.Unlock()
}

func (r *progressReporter) complete(exitCode int, message string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "completed"
	r.status.Message = message
	r.status.ExitCode = exitCode
	r.status.Error = ""
	r.status.Stalled = false
	r.mu.Unlock()
	r.flush(true)
}

func (r *progressReporter) failed(exitCode int, message string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.status.State = "failed"
	r.status.Message = "Removal did not fully complete"
	r.status.Error = message
	r.status.ExitCode = exitCode
	r.status.Stalled = false
	r.mu.Unlock()
	r.flush(true)
}

func (r *progressReporter) pauseConsole() {
	if r == nil || !r.console {
		return
	}
	r.mu.Lock()
	r.consolePaused = true
	if r.lineShown {
		fmt.Printf("\r%-120s\r", "")
		r.lineShown = false
	}
	r.mu.Unlock()
}

func (r *progressReporter) resumeConsole() {
	if r == nil || !r.console {
		return
	}
	r.mu.Lock()
	r.consolePaused = false
	r.lastMoveAt = time.Now()
	r.mu.Unlock()
}

func (r *progressReporter) beforeLog() {
	if r == nil || !r.console {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lineShown {
		fmt.Printf("\r%-120s\r", "")
		r.lineShown = false
	}
}

func (r *progressReporter) flush(force bool) {
	if r == nil {
		return
	}
	now := time.Now()
	r.mu.Lock()
	status := r.status
	status.ElapsedSeconds = now.Sub(r.startedAt).Seconds()
	if status.State == "deleting" && status.CompletedItems >= 16 && status.TotalItems > status.CompletedItems && now.Sub(r.startedAt) >= 2*time.Second {
		perItem := now.Sub(r.startedAt).Seconds() / float64(status.CompletedItems)
		eta := int64(perItem * float64(status.TotalItems-status.CompletedItems))
		if eta > 0 && (status.ETASeconds == 0 || abs64(eta-status.ETASeconds) >= 2) {
			status.ETASeconds = eta
		}
	}
	if (status.State == "deleting" || status.State == "scanning" || status.State == "running") && now.Sub(r.lastMoveAt) >= stallThreshold {
		status.Stalled = true
		if status.Message == "Permanently deleting" || status.Message == "Moving to Recycle Bin" || status.Message == "Scanning files and folders" {
			status.Message = "This item is taking unusually long; blockers will be checked at the end"
		}
	}
	r.status.ETASeconds = status.ETASeconds
	r.status.Stalled = status.Stalled
	r.status.Message = status.Message
	r.spinnerPos++
	spinnerPos := r.spinnerPos
	console := r.console
	showConsole := force || now.Sub(r.stageAt) >= 700*time.Millisecond || r.lineShown
	r.mu.Unlock()

	if r.statusFile != "" {
		writeStatusFile(r.statusFile, status)
	}
	if console && showConsole && status.State != "awaiting_blocker_decision" && status.State != "completed" && status.State != "failed" {
		line := formatConsoleProgress(status, spinnerPos)
		r.mu.Lock()
		if !r.consolePaused {
			fmt.Printf("\r%-120s", truncateDisplay(line, 120))
			r.lineShown = true
		}
		r.mu.Unlock()
	}
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func writeStatusFile(path string, status protocol.Status) {
	contents, err := json.Marshal(status)
	if err != nil {
		return
	}
	if directory := filepath.Dir(path); directory != "." {
		_ = os.MkdirAll(directory, 0o700)
	}
	// The GUI retries malformed reads, so truncating a tiny JSON file is simpler
	// and more reliable across volumes than rename-based replacement on Windows.
	_ = os.WriteFile(path, contents, 0o600)
}

func formatConsoleProgress(status protocol.Status, spinnerPos int) string {
	spinner := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	spin := string(spinner[spinnerPos%len(spinner)])

	switch status.State {
	case "scanning":
		return fmt.Sprintf("[forcey] %s Scanning… %s", spin, compactCount(status.CompletedItems, "item"))
	case "deleting":
		verb := status.Message
		if verb == "" {
			verb = "Removing"
		}
		if status.TotalItems <= 1 {
			return fmt.Sprintf("[forcey] %s %s %s", spin, verb, compactPath(status.CurrentPath))
		}
		fraction := float64(status.CompletedItems) / float64(status.TotalItems)
		if fraction < 0 {
			fraction = 0
		}
		if fraction > 1 {
			fraction = 1
		}
		filled := int(fraction * 24)
		bar := strings.Repeat("█", filled) + strings.Repeat("░", 24-filled)
		eta := ""
		if status.ETASeconds > 0 {
			eta = " · ETA " + formatDuration(time.Duration(status.ETASeconds)*time.Second)
		}
		if status.EstimatedProgress {
			return fmt.Sprintf("[forcey] %s %3.0f%%  Windows estimate%s", bar, fraction*100, eta)
		}
		return fmt.Sprintf("[forcey] %s %3.0f%%  %d/%d%s", bar, fraction*100, status.CompletedItems, status.TotalItems, eta)
	default:
		message := status.Message
		if message == "" {
			message = status.StageName
		}
		return fmt.Sprintf("[forcey] %s %s", spin, message)
	}
}

func compactCount(count int64, singular string) string {
	word := singular
	if count != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", count, word)
}

func compactPath(path string) string {
	if path == "" {
		return "current item"
	}
	base := filepath.Base(path)
	if base == "." || base == string(os.PathSeparator) || base == "" {
		return path
	}
	return base
}

func formatDuration(value time.Duration) string {
	seconds := int(value.Round(time.Second).Seconds())
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	seconds %= 60
	if minutes < 60 {
		return fmt.Sprintf("%dm%02ds", minutes, seconds)
	}
	hours := minutes / 60
	minutes %= 60
	return fmt.Sprintf("%dh%02dm", hours, minutes)
}

func truncateDisplay(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}

func isConsoleFile(file *os.File) bool {
	if file == nil {
		return false
	}
	var mode uint32
	result, _, _ := procGetConsoleMode.Call(file.Fd(), uintptr(unsafe.Pointer(&mode)))
	return result != 0
}

func cleanStatusMessage(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return value
}
