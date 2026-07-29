package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"forcey/internal/protocol"
)

const (
	createNoWindow = 0x08000000

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmClose         = 0x0010
	wmGetMinMaxInfo = 0x0024
	wmSetFont       = 0x0030
	wmSetIcon       = 0x0080
	wmUser          = 0x0400
	wmCommand       = 0x0111
	wmDpiChanged    = 0x02E0

	pmRemove = 0x0001

	wsPopup            = 0x80000000
	wsCaption          = 0x00C00000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsTabStop          = 0x00010000
	wsOverlappedWindow = 0x00CF0000

	wsExAppWindow  = 0x00040000
	wsExClientEdge = 0x00000200

	ssLeft        = 0x00000000
	ssEndEllipsis = 0x00004000

	esMultiLine = 0x00000004
	esReadOnly  = 0x00000800

	pbsSmooth    = 0x00000001
	pbsMarquee   = 0x00000008
	bsPushButton = 0x00000000

	swShowNoActivate = 4
	swMinimize       = 6
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010

	iconSmall      = 0
	iconBig        = 1
	imageIcon      = 1
	lrLoadFromFile = 0x0010
	lrDefaultSize  = 0x0040

	colorButtonFace = 15

	iccProgressClass = 0x00000020

	pbmSetPos     = wmUser + 2
	pbmSetRange32 = wmUser + 6
	pbmSetState   = wmUser + 16
	pbmSetMarquee = wmUser + 10
	pbstNormal    = 1
	pbstError     = 2
	pbstPaused    = 3

	emSetSel = 0x00B1

	mbOK            = 0x00000000
	mbYesNo         = 0x00000004
	mbIconError     = 0x00000010
	mbIconWarning   = 0x00000030
	mbDefButton2    = 0x00000100
	mbSetForeground = 0x00010000
	mbTopmost       = 0x00040000

	idYes = 6

	smCXScreen = 0
	smCYScreen = 1

	defaultDPI             = 96
	defaultClientWidthDIP  = 720
	defaultClientHeightDIP = 310
	minClientWidthDIP      = 640
	minClientHeightDIP     = 300
)

type point struct {
	x int32
	y int32
}

type rect struct {
	left, top, right, bottom int32
}

type minMaxInfo struct {
	reserved     point
	maxSize      point
	maxPosition  point
	minTrackSize point
	maxTrackSize point
}

type message struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       point
	lPrivate uint32
}

type wndClassEx struct {
	cbSize     uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSmall  uintptr
}

type initCommonControlsEx struct {
	size uint32
	icc  uint32
}

type guiWindow struct {
	hwnd             uintptr
	titleLabel       uintptr
	stageLabel       uintptr
	detailLabel      uintptr
	currentCaption   uintptr
	progressBar      uintptr
	progressText     uintptr
	cancelButton     uintptr
	backgroundButton uintptr
	cancelFile       string
	cancelToken      string
	background       bool
	shown            bool
	pulse            int
	dpi              uint32
	normalFont       uintptr
	titleFont        uintptr
}

type processResult struct {
	exitCode int
	err      error
}

var (
	version = "dev"

	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")

	procRegisterClassExW              = user32.NewProc("RegisterClassExW")
	procCreateWindowExW               = user32.NewProc("CreateWindowExW")
	procDefWindowProcW                = user32.NewProc("DefWindowProcW")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procUpdateWindow                  = user32.NewProc("UpdateWindow")
	procPeekMessageW                  = user32.NewProc("PeekMessageW")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procDispatchMessageW              = user32.NewProc("DispatchMessageW")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procSetWindowTextW                = user32.NewProc("SetWindowTextW")
	procSendMessageW                  = user32.NewProc("SendMessageW")
	procMessageBoxW                   = user32.NewProc("MessageBoxW")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procGetClientRect                 = user32.NewProc("GetClientRect")
	procMoveWindow                    = user32.NewProc("MoveWindow")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procLoadCursorW                   = user32.NewProc("LoadCursorW")
	procLoadImageW                    = user32.NewProc("LoadImageW")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procAdjustWindowRectExForDpi      = user32.NewProc("AdjustWindowRectExForDpi")
	procSetWindowLongPtrW             = user32.NewProc("SetWindowLongPtrW")

	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
	procCreateFontW          = gdi32.NewProc("CreateFontW")
	procDeleteObject         = gdi32.NewProc("DeleteObject")
	procInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")

	windowCallback   = syscall.NewCallback(windowProcedure)
	allowWindowClose bool
	activeGUIWindow  *guiWindow
	procEnableWindow = user32.NewProc("EnableWindow")
)

func main() {
	// Win32 windows and their message queues belong to the OS thread that
	// created them. Go may otherwise migrate this goroutine to another thread,
	// causing PeekMessageW to poll the wrong queue and Windows to mark the GUI
	// as not responding during longer jobs.
	runtime.LockOSThread()
	procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	os.Exit(run())
}

func run() int {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		showMessage("Forcey", fmt.Sprintf("Forcey %s", version), mbOK)
		return 0
	}

	if len(os.Args) < 2 {
		showMessage("Forcey", "Select one or more files or folders in Explorer and use the Forcey context-menu command.", mbOK|mbIconWarning)
		return 2
	}

	targets, leader, err := collectExplorerSelection(os.Args[1:])
	if err != nil {
		showMessage("Forcey", fmt.Sprintf("Could not collect the Explorer selection: %v", err), mbOK|mbIconError)
		return 2
	}
	if !leader {
		return 0
	}

	corePath, err := findCoreExecutable()
	if err != nil {
		showMessage("Forcey", err.Error(), mbOK|mbIconError)
		return 2
	}

	temporaryDirectory, err := os.MkdirTemp("", "forcey-gui-")
	if err != nil {
		showMessage("Forcey", fmt.Sprintf("Could not create a temporary status directory: %v", err), mbOK|mbIconError)
		return 2
	}
	defer os.RemoveAll(temporaryDirectory)

	statusPath := filepath.Join(temporaryDirectory, "status.json")
	responsePath := filepath.Join(temporaryDirectory, "response.json")
	cancelPath := filepath.Join(temporaryDirectory, "cancel.request")
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		showMessage("Forcey", "Could not create the cancellation channel.", mbOK|mbIconError)
		return 2
	}
	cancelToken := hex.EncodeToString(tokenBytes)
	arguments := []string{
		"--background",
		"--status-file", statusPath,
		"--response-file", responsePath,
		"--cancel-file", cancelPath,
		"--cancel-token", cancelToken,
		"--",
	}
	arguments = append(arguments, targets...)

	command := exec.Command(corePath, arguments...)
	command.Stdin = nil
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	if err := command.Start(); err != nil {
		showMessage("Forcey", fmt.Sprintf("Could not start forcey.exe: %v", err), mbOK|mbIconError)
		return 2
	}

	resultChannel := make(chan processResult, 1)
	go func() {
		err := command.Wait()
		result := processResult{err: err}
		if err == nil {
			result.exitCode = 0
		} else {
			var exitError *exec.ExitError
			if errors.As(err, &exitError) {
				result.exitCode = exitError.ExitCode()
			} else {
				result.exitCode = 1
			}
		}
		resultChannel <- result
	}()

	window, err := createStatusWindow()
	if err != nil {
		_ = command.Process.Kill()
		showMessage("Forcey", fmt.Sprintf("Could not create the progress window: %v", err), mbOK|mbIconError)
		return 2
	}
	window.cancelFile, window.cancelToken = cancelPath, cancelToken
	activeGUIWindow = window
	defer func() { activeGUIWindow = nil }()

	startedAt := time.Now()
	showAfter := 900 * time.Millisecond
	lastPromptID := ""
	lastStatus := protocol.Status{State: "running", Message: "Preparing removal"}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		pumpMessages()
		if status, ok := readStatus(statusPath); ok {
			lastStatus = status
			if status.State == "awaiting_blocker_decision" && status.PromptID != "" && status.PromptID != lastPromptID {
				lastPromptID = status.PromptID
				terminate := askBlockerQuestion(status)
				_ = writeDecision(responsePath, protocol.Decision{PromptID: status.PromptID, Terminate: terminate})
			}
		}

		select {
		case result := <-resultChannel:
			if status, ok := readStatus(statusPath); ok {
				lastStatus = status
			}
			closeStatusWindow(window)
			if result.exitCode == 1223 {
				showMessage("Forcey", "Cancelled. Items already moved to the Recycle Bin were not restored.", mbOK|mbIconWarning)
			} else if result.exitCode != 0 {
				message := finalErrorMessage(lastStatus, result)
				icon := uintptr(mbIconError)
				if strings.Contains(strings.ToLower(lastStatus.Error), "not terminated") {
					icon = mbIconWarning
				}
				showMessage("Forcey", message, mbOK|icon)
			}
			return result.exitCode
		default:
		}

		if !window.shown && time.Since(startedAt) >= showAfter {
			window.show()
		}
		if window.shown {
			window.update(lastStatus)
		}
		<-ticker.C
	}
}

func findCoreExecutable() (string, error) {
	executable, err := os.Executable()
	if err == nil {
		candidate := filepath.Join(filepath.Dir(executable), "forcey.exe")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	if path, err := exec.LookPath("forcey.exe"); err == nil {
		return path, nil
	}
	return "", errors.New("forcey.exe was not found next to forcey-gui.exe or on PATH")
}

func loadWindowIcon() uintptr {
	executable, err := os.Executable()
	if err != nil {
		return 0
	}
	path := filepath.Join(filepath.Dir(executable), "forcey.ico")
	if _, err := os.Stat(path); err != nil {
		return 0
	}
	pointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	icon, _, _ := procLoadImageW.Call(
		0,
		uintptr(unsafe.Pointer(pointer)),
		imageIcon,
		0,
		0,
		lrLoadFromFile|lrDefaultSize,
	)
	return icon
}

func createStatusWindow() (*guiWindow, error) {
	commonControls := initCommonControlsEx{
		size: uint32(unsafe.Sizeof(initCommonControlsEx{})),
		icc:  iccProgressClass,
	}
	procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&commonControls)))

	instance, _, _ := procGetModuleHandleW.Call(0)
	className := utf16Ptr("ForceyProgressWindow")
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	windowIcon := loadWindowIcon()
	class := wndClassEx{
		cbSize:     uint32(unsafe.Sizeof(wndClassEx{})),
		wndProc:    windowCallback,
		instance:   instance,
		icon:       windowIcon,
		cursor:     cursor,
		background: colorButtonFace + 1,
		className:  className,
		iconSmall:  windowIcon,
	}
	if result, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); result == 0 {
		return nil, fmt.Errorf("RegisterClassExW failed: %v", callErr)
	}

	dpi := uint32(defaultDPI)
	if value, _, _ := procGetDpiForSystem.Call(); value != 0 {
		dpi = uint32(value)
	}
	style := uint32(wsOverlappedWindow)
	exStyle := uint32(wsExAppWindow)
	windowRect := rect{
		right:  scaleDIP(defaultClientWidthDIP, dpi),
		bottom: scaleDIP(defaultClientHeightDIP, dpi),
	}
	procAdjustWindowRectExForDpi.Call(
		uintptr(unsafe.Pointer(&windowRect)),
		uintptr(style),
		0,
		uintptr(exStyle),
		uintptr(dpi),
	)
	width := windowRect.right - windowRect.left
	height := windowRect.bottom - windowRect.top
	screenWidth, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenHeight, _, _ := procGetSystemMetrics.Call(smCYScreen)
	x := (int32(screenWidth) - width) / 2
	y := (int32(screenHeight) - height) / 2

	hwnd, _, callErr := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr("Forcey"))),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW failed: %v", callErr)
	}
	if windowIcon != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, windowIcon)
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, windowIcon)
	}
	// The system DPI and the DPI of the monitor containing the new window may
	// differ. Size the actual HWND from its monitor DPI before placing children.
	if value, _, _ := procGetDpiForWindow.Call(hwnd); value != 0 && uint32(value) != dpi {
		dpi = uint32(value)
		windowRect = rect{
			right:  scaleDIP(defaultClientWidthDIP, dpi),
			bottom: scaleDIP(defaultClientHeightDIP, dpi),
		}
		procAdjustWindowRectExForDpi.Call(
			uintptr(unsafe.Pointer(&windowRect)),
			uintptr(style),
			0,
			uintptr(exStyle),
			uintptr(dpi),
		)
		width = windowRect.right - windowRect.left
		height = windowRect.bottom - windowRect.top
		x = (int32(screenWidth) - width) / 2
		y = (int32(screenHeight) - height) / 2
		procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
	}

	window := &guiWindow{hwnd: hwnd, dpi: dpi}
	window.titleLabel = createChild(hwnd, "STATIC", "Moving items to the Recycle Bin", wsChild|wsVisible|ssLeft|ssEndEllipsis)
	window.stageLabel = createChild(hwnd, "STATIC", "Preparing removal", wsChild|wsVisible|ssLeft|ssEndEllipsis)
	window.progressBar = createChild(hwnd, "msctls_progress32", "", wsChild|wsVisible|pbsSmooth)
	window.progressText = createChild(hwnd, "STATIC", "", wsChild|wsVisible|ssLeft|ssEndEllipsis)
	window.currentCaption = createChild(hwnd, "STATIC", "Current item", wsChild|wsVisible|ssLeft)
	window.detailLabel = createChildEx(hwnd, wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esMultiLine|esReadOnly)
	window.backgroundButton = createChild(hwnd, "BUTTON", "Run in background", wsChild|wsVisible|wsTabStop|bsPushButton)
	window.cancelButton = createChild(hwnd, "BUTTON", "Stop after current operation", wsChild|wsVisible|wsTabStop|bsPushButton)

	if window.titleLabel == 0 || window.stageLabel == 0 || window.detailLabel == 0 || window.currentCaption == 0 ||
		window.progressBar == 0 || window.progressText == 0 || window.cancelButton == 0 || window.backgroundButton == 0 {
		procDestroyWindow.Call(hwnd)
		return nil, errors.New("one or more progress controls could not be created")
	}

	window.recreateFonts()
	window.layout()
	procSendMessageW.Call(window.progressBar, pbmSetRange32, 0, 1000)
	// Command IDs are assigned after creation so keyboard navigation remains
	// conventional without introducing a resource compiler.
	procSetWindowLongPtrW.Call(window.backgroundButton, ^uintptr(11), 1001) // GWLP_ID
	procSetWindowLongPtrW.Call(window.cancelButton, ^uintptr(11), 1002)
	return window, nil
}

func createChild(parent uintptr, className, text string, style uint32) uintptr {
	return createChildEx(parent, 0, className, text, style)
}

func createChildEx(parent uintptr, exStyle uint32, className, text string, style uint32) uintptr {
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(utf16Ptr(className))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(style),
		0, 0, 0, 0,
		parent, 0, 0, 0,
	)
	return hwnd
}

func scaleDIP(value int32, dpi uint32) int32 {
	if dpi == 0 {
		dpi = defaultDPI
	}
	return int32((int64(value)*int64(dpi) + defaultDPI/2) / defaultDPI)
}

func createNativeFont(pointSize int32, weight int32, dpi uint32) uintptr {
	height := -int32((int64(pointSize)*int64(dpi) + 36) / 72)
	font, _, _ := procCreateFontW.Call(
		uintptr(int64(height)), 0, 0, 0, uintptr(weight),
		0, 0, 0,
		1, // DEFAULT_CHARSET
		0, 0,
		5, // CLEARTYPE_QUALITY
		0,
		uintptr(unsafe.Pointer(utf16Ptr("Segoe UI"))),
	)
	return font
}

func (window *guiWindow) recreateFonts() {
	if window == nil {
		return
	}
	oldNormal, oldTitle := window.normalFont, window.titleFont
	window.normalFont = createNativeFont(9, 400, window.dpi)
	window.titleFont = createNativeFont(12, 600, window.dpi)

	for _, control := range []uintptr{
		window.stageLabel, window.detailLabel, window.currentCaption,
		window.progressText, window.backgroundButton, window.cancelButton,
	} {
		procSendMessageW.Call(control, wmSetFont, window.normalFont, 1)
	}
	procSendMessageW.Call(window.titleLabel, wmSetFont, window.titleFont, 1)

	if oldNormal != 0 {
		procDeleteObject.Call(oldNormal)
	}
	if oldTitle != 0 {
		procDeleteObject.Call(oldTitle)
	}
}

func (window *guiWindow) disposeFonts() {
	if window == nil {
		return
	}
	if window.normalFont != 0 {
		procDeleteObject.Call(window.normalFont)
		window.normalFont = 0
	}
	if window.titleFont != 0 {
		procDeleteObject.Call(window.titleFont)
		window.titleFont = 0
	}
}

func moveControl(hwnd uintptr, x, y, width, height int32) {
	if hwnd != 0 && width > 0 && height > 0 {
		procMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 1)
	}
}

func (window *guiWindow) layout() {
	if window == nil || window.hwnd == 0 {
		return
	}
	var client rect
	if result, _, _ := procGetClientRect.Call(window.hwnd, uintptr(unsafe.Pointer(&client))); result == 0 {
		return
	}
	width, height := client.right-client.left, client.bottom-client.top
	margin := scaleDIP(24, window.dpi)
	contentWidth := width - 2*margin
	if contentWidth <= 0 {
		return
	}

	moveControl(window.titleLabel, margin, scaleDIP(18, window.dpi), contentWidth, scaleDIP(30, window.dpi))
	moveControl(window.stageLabel, margin, scaleDIP(56, window.dpi), contentWidth, scaleDIP(22, window.dpi))
	moveControl(window.progressBar, margin, scaleDIP(90, window.dpi), contentWidth, scaleDIP(20, window.dpi))
	moveControl(window.progressText, margin, scaleDIP(120, window.dpi), contentWidth, scaleDIP(22, window.dpi))

	buttonHeight := scaleDIP(32, window.dpi)
	buttonY := height - margin - buttonHeight
	stopWidth := scaleDIP(210, window.dpi)
	backgroundWidth := scaleDIP(156, window.dpi)
	buttonGap := scaleDIP(10, window.dpi)
	stopX := width - margin - stopWidth
	backgroundX := stopX - buttonGap - backgroundWidth
	moveControl(window.backgroundButton, backgroundX, buttonY, backgroundWidth, buttonHeight)
	moveControl(window.cancelButton, stopX, buttonY, stopWidth, buttonHeight)

	captionY := scaleDIP(154, window.dpi)
	pathY := scaleDIP(177, window.dpi)
	pathBottom := buttonY - scaleDIP(14, window.dpi)
	moveControl(window.currentCaption, margin, captionY, contentWidth, scaleDIP(20, window.dpi))
	moveControl(window.detailLabel, margin, pathY, contentWidth, pathBottom-pathY)
}

func minimumWindowSize(dpi uint32) (int32, int32) {
	style := uint32(wsOverlappedWindow)
	exStyle := uint32(wsExAppWindow)
	value := rect{
		right:  scaleDIP(minClientWidthDIP, dpi),
		bottom: scaleDIP(minClientHeightDIP, dpi),
	}
	procAdjustWindowRectExForDpi.Call(
		uintptr(unsafe.Pointer(&value)),
		uintptr(style),
		0,
		uintptr(exStyle),
		uintptr(dpi),
	)
	return value.right - value.left, value.bottom - value.top
}

func (window *guiWindow) show() {
	if window == nil || window.shown {
		return
	}
	procShowWindow.Call(window.hwnd, swShowNoActivate)
	procUpdateWindow.Call(window.hwnd)
	window.shown = true
}

func (window *guiWindow) update(status protocol.Status) {
	if window == nil {
		return
	}
	title := "Moving items to the Recycle Bin"
	switch status.State {
	case "scanning":
		title = "Preparing items for the Recycle Bin"
	case "awaiting_blocker_decision":
		title = "Waiting for an application"
	case "failed":
		title = "Forcey could not finish"
	}
	setWindowText(window.titleLabel, title)

	stage := status.StageName
	if status.Stage > 0 {
		stage = fmt.Sprintf("Level %d/7 · %s", status.Stage, status.StageName)
	}
	if stage == "" {
		stage = "Preparing removal"
	}
	setWindowText(window.stageLabel, stage)

	detail := status.Message
	if status.CurrentPath != "" && (status.State == "deleting" || status.State == "scanning") {
		detail = status.CurrentPath
		setWindowText(window.currentCaption, "Current item")
	} else {
		setWindowText(window.currentCaption, "Status")
	}
	setWindowText(window.detailLabel, detail)
	// A single-line read-only edit gives long paths standard keyboard selection,
	// copying, and horizontal scrolling. Keep the leading portion visible after
	// each status update; users can press End or use the arrow keys for the rest.
	procSendMessageW.Call(window.detailLabel, emSetSel, 0, 0)

	position := 0
	state := uintptr(pbstNormal)
	text := status.Message
	if status.State == "scanning" {
		procSendMessageW.Call(window.progressBar, pbmSetMarquee, 1, 30)
		text = fmt.Sprintf("Scanning items… %d items · %d directories", status.CompletedItems, status.Directories)
	} else if status.TotalItems > 1 || status.CompletedItems > 0 {
		procSendMessageW.Call(window.progressBar, pbmSetMarquee, 0, 0)
		position = int(float64(status.CompletedItems) / float64(status.TotalItems) * 1000)
		if position < 0 {
			position = 0
		}
		if position > 1000 {
			position = 1000
		}
		if status.EstimatedProgress {
			text = fmt.Sprintf("%.0f%% · Windows estimate", float64(status.CompletedItems)/float64(status.TotalItems)*100)
		} else {
			text = fmt.Sprintf("%d / %d items", status.CompletedItems, status.TotalItems)
		}
		if status.ETASeconds > 0 {
			text += " · about " + humanDuration(time.Duration(status.ETASeconds)*time.Second) + " remaining"
		}
	} else {
		procSendMessageW.Call(window.progressBar, pbmSetMarquee, 1, 30)
		if status.State == "scanning" && status.CompletedItems > 0 {
			text = fmt.Sprintf("Scanning… %d items found", status.CompletedItems)
		} else if status.State == "deleting" {
			text = status.Message
			if text == "" {
				text = "Removing current item…"
			}
		}
	}
	if status.Stalled {
		state = pbstPaused
		text = "This item is taking unusually long; Forcey will check blockers at the end"
	}
	if status.State == "failed" {
		state = pbstError
	}
	procSendMessageW.Call(window.progressBar, pbmSetState, state, 0)
	procSendMessageW.Call(window.progressBar, pbmSetPos, uintptr(position), 0)
	setWindowText(window.progressText, text)
}

func askBlockerQuestion(status protocol.Status) bool {
	var builder strings.Builder
	builder.WriteString("Forcey removed everything it could first.\n\n")
	builder.WriteString("These applications still block the remaining files:\n")
	for index, process := range status.Blockers {
		if index >= 8 {
			fmt.Fprintf(&builder, "• … and %d more\n", len(status.Blockers)-index)
			break
		}
		fmt.Fprintf(&builder, "• %s (PID %d)\n", process.Name, process.PID)
	}
	builder.WriteString("\nTerminate them now and retry?\nUnsaved work in those applications may be lost.")
	if len(status.Protected) > 0 {
		builder.WriteString("\n\nProtected processes were detected too; Forcey will never terminate them.")
	}
	result := showMessage("Forcey · Blocking applications", builder.String(), mbYesNo|mbIconWarning|mbDefButton2)
	return result == idYes
}

func finalErrorMessage(status protocol.Status, result processResult) string {
	if status.Error != "" {
		message := status.Error
		if len(status.Protected) > 0 {
			message += "\n\nOne or more protected processes may still hold the target."
		}
		return message
	}
	if result.err != nil {
		return fmt.Sprintf("The removal did not fully complete (exit code %d).", result.exitCode)
	}
	return "The removal did not fully complete."
}

func readStatus(path string) (protocol.Status, bool) {
	contents, err := os.ReadFile(path)
	if err != nil || len(contents) == 0 {
		return protocol.Status{}, false
	}
	var status protocol.Status
	if json.Unmarshal(contents, &status) != nil || status.State == "" {
		return protocol.Status{}, false
	}
	return status, true
}

func writeDecision(path string, decision protocol.Decision) error {
	contents, err := json.Marshal(decision)
	if err != nil {
		return err
	}
	return os.WriteFile(path, contents, 0o600)
}

func closeStatusWindow(window *guiWindow) {
	if window == nil || window.hwnd == 0 {
		return
	}
	allowWindowClose = true
	procDestroyWindow.Call(window.hwnd)
	pumpMessages()
}

func pumpMessages() {
	var msg message
	for {
		result, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
		if result == 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func windowProcedure(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmSize:
		if activeGUIWindow != nil && activeGUIWindow.hwnd == hwnd {
			activeGUIWindow.layout()
		}
		return 0
	case wmGetMinMaxInfo:
		info := (*minMaxInfo)(unsafe.Pointer(lParam))
		dpi := uint32(defaultDPI)
		if activeGUIWindow != nil && activeGUIWindow.hwnd == hwnd {
			dpi = activeGUIWindow.dpi
		} else if value, _, _ := procGetDpiForWindow.Call(hwnd); value != 0 {
			dpi = uint32(value)
		}
		info.minTrackSize.x, info.minTrackSize.y = minimumWindowSize(dpi)
		return 0
	case wmDpiChanged:
		if activeGUIWindow != nil && activeGUIWindow.hwnd == hwnd {
			dpi := uint32(wParam & 0xffff)
			if dpi == 0 {
				dpi = defaultDPI
			}
			suggested := (*rect)(unsafe.Pointer(lParam))
			procSetWindowPos.Call(
				hwnd,
				0,
				uintptr(suggested.left),
				uintptr(suggested.top),
				uintptr(suggested.right-suggested.left),
				uintptr(suggested.bottom-suggested.top),
				swpNoZOrder|swpNoActivate,
			)
			activeGUIWindow.dpi = dpi
			activeGUIWindow.recreateFonts()
			activeGUIWindow.layout()
		}
		return 0
	case wmCommand:
		if activeGUIWindow != nil {
			switch uint16(wParam) {
			case 1001:
				activeGUIWindow.background = true
				procShowWindow.Call(hwnd, swMinimize)
				return 0
			case 1002:
				if activeGUIWindow.cancelFile != "" {
					_ = os.WriteFile(activeGUIWindow.cancelFile, []byte(activeGUIWindow.cancelToken), 0o600)
					setWindowText(activeGUIWindow.cancelButton, "Stopping…")
					procEnableWindow.Call(activeGUIWindow.cancelButton, 0)
					setWindowText(activeGUIWindow.detailLabel, "Stopping after Windows completes the current operation…")
				}
				return 0
			}
		}
	case wmClose:
		if !allowWindowClose {
			return 0
		}
	case wmDestroy:
		if activeGUIWindow != nil && activeGUIWindow.hwnd == hwnd {
			activeGUIWindow.disposeFonts()
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

func setWindowText(hwnd uintptr, text string) {
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(text))))
}

func showMessage(title, text string, flags uintptr) uintptr {
	result, _, _ := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		flags|mbSetForeground|mbTopmost,
	)
	return result
}

func utf16Ptr(value string) *uint16 {
	pointer, _ := syscall.UTF16PtrFromString(value)
	return pointer
}

func humanDuration(value time.Duration) string {
	seconds := int(value.Round(time.Second).Seconds())
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	seconds %= 60
	if minutes < 60 {
		return fmt.Sprintf("%dm %02ds", minutes, seconds)
	}
	hours := minutes / 60
	minutes %= 60
	return fmt.Sprintf("%dh %02dm", hours, minutes)
}
