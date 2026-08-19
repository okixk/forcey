package main

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1

	fofSilent           = 0x0004
	fofNoConfirmation   = 0x0010
	fofAllowUndo        = 0x0040
	fofNoConfirmMkdir   = 0x0200
	fofNoErrorUI        = 0x0400
	fofxRecycleOnDelete = 0x00080000

	sigdnFileSystemPath = 0x80058000
	eNoInterface        = 0x80004002
	hresultCancelled    = 0x800704C7
)

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

var (
	ole32Recycle   = syscall.NewLazyDLL("ole32.dll")
	shell32Recycle = syscall.NewLazyDLL("shell32.dll")

	procCoInitializeEx              = ole32Recycle.NewProc("CoInitializeEx")
	procCoUninitialize              = ole32Recycle.NewProc("CoUninitialize")
	procCoCreateInstance            = ole32Recycle.NewProc("CoCreateInstance")
	procCoTaskMemFree               = ole32Recycle.NewProc("CoTaskMemFree")
	procSHCreateItemFromParsingName = shell32Recycle.NewProc("SHCreateItemFromParsingName")

	clsidFileOperation             = guid{0x3AD05575, 0x8857, 0x4850, [8]byte{0x92, 0x77, 0x11, 0xB8, 0x5B, 0xDB, 0x8E, 0x09}}
	iidIUnknown                    = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIFileOperation              = guid{0x947AAB5F, 0x0A5C, 0x4C13, [8]byte{0xB4, 0xD6, 0x4B, 0xF7, 0x83, 0x6F, 0xC9, 0xF8}}
	iidIFileOperationProgressSink  = guid{0x04B0F1A7, 0x9490, 0x44BC, [8]byte{0x96, 0xE1, 0x42, 0x96, 0xA3, 0x12, 0x52, 0xE2}}
	iidIShellItem                  = guid{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	fileOperationProgressSinkTable = iFileOperationProgressSinkVTable{
		queryInterface:   syscall.NewCallback(progressSinkQueryInterface),
		addRef:           syscall.NewCallback(progressSinkAddRef),
		release:          syscall.NewCallback(progressSinkRelease),
		startOperations:  syscall.NewCallback(progressSinkStartOperations),
		finishOperations: syscall.NewCallback(progressSinkFinishOperations),
		preRenameItem:    syscall.NewCallback(progressSinkPreRenameItem),
		postRenameItem:   syscall.NewCallback(progressSinkPostRenameItem),
		preMoveItem:      syscall.NewCallback(progressSinkPreMoveItem),
		postMoveItem:     syscall.NewCallback(progressSinkPostMoveItem),
		preCopyItem:      syscall.NewCallback(progressSinkPreCopyItem),
		postCopyItem:     syscall.NewCallback(progressSinkPostCopyItem),
		preDeleteItem:    syscall.NewCallback(progressSinkPreDeleteItem),
		postDeleteItem:   syscall.NewCallback(progressSinkPostDeleteItem),
		preNewItem:       syscall.NewCallback(progressSinkPreNewItem),
		postNewItem:      syscall.NewCallback(progressSinkPostNewItem),
		updateProgress:   syscall.NewCallback(progressSinkUpdateProgress),
		resetTimer:       syscall.NewCallback(progressSinkResetTimer),
		pauseTimer:       syscall.NewCallback(progressSinkPauseTimer),
		resumeTimer:      syscall.NewCallback(progressSinkResumeTimer),
	}
)

type iFileOperation struct {
	vtable *iFileOperationVTable
}

type iFileOperationVTable struct {
	queryInterface          uintptr
	addRef                  uintptr
	release                 uintptr
	advise                  uintptr
	unadvise                uintptr
	setOperationFlags       uintptr
	setProgressMessage      uintptr
	setProgressDialog       uintptr
	setProperties           uintptr
	setOwnerWindow          uintptr
	applyPropertiesToItem   uintptr
	applyPropertiesToItems  uintptr
	renameItem              uintptr
	renameItems             uintptr
	moveItem                uintptr
	moveItems               uintptr
	copyItem                uintptr
	copyItems               uintptr
	deleteItem              uintptr
	deleteItems             uintptr
	newItem                 uintptr
	performOperations       uintptr
	getAnyOperationsAborted uintptr
}

type iShellItem struct {
	vtable *iShellItemVTable
}

type iShellItemVTable struct {
	queryInterface uintptr
	addRef         uintptr
	release        uintptr
	bindToHandler  uintptr
	getParent      uintptr
	getDisplayName uintptr
	getAttributes  uintptr
	compare        uintptr
}

type iFileOperationProgressSink struct {
	vtable      *iFileOperationProgressSinkVTable
	references  int32
	reporter    *progressReporter
	base        float64
	span        float64
	currentPath string
	failedPath  string
	failedHR    uint32
}

type iFileOperationProgressSinkVTable struct {
	queryInterface   uintptr
	addRef           uintptr
	release          uintptr
	startOperations  uintptr
	finishOperations uintptr
	preRenameItem    uintptr
	postRenameItem   uintptr
	preMoveItem      uintptr
	postMoveItem     uintptr
	preCopyItem      uintptr
	postCopyItem     uintptr
	preDeleteItem    uintptr
	postDeleteItem   uintptr
	preNewItem       uintptr
	postNewItem      uintptr
	updateProgress   uintptr
	resetTimer       uintptr
	pauseTimer       uintptr
	resumeTimer      uintptr
}

var transientRecycleNoticeShown bool

func recycleTargets(targets []string) {
	if len(targets) == 0 {
		return
	}

	if activeProgress != nil {
		activeProgress.beginOperation(0, 0, "Moving to Recycle Bin")
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
	if !hresultSucceeded(hr) {
		warn(fmt.Sprintf("CoInitializeEx failed: 0x%08X", uint32(hr)))
		return
	}
	defer procCoUninitialize.Call()

	count := float64(len(targets))
	for index, target := range targets {
		if activeCancellationCheck != nil && activeCancellationCheck() {
			return
		}
		base := float64(index) / count
		span := 1 / count
		sink := &iFileOperationProgressSink{
			vtable:      &fileOperationProgressSinkTable,
			references:  1,
			reporter:    activeProgress,
			base:        base,
			span:        span,
			currentPath: target,
		}
		if activeProgress != nil {
			activeProgress.current(target)
		}
		var pinner runtime.Pinner
		pinner.Pin(sink)
		slowNotice := time.AfterFunc(2*time.Second, func() {
			if activeProgress != nil {
				activeProgress.setMessage("Windows is taking longer than usual with this operation. Forcey is still working - no action needed.")
			}
		})
		err := recyclePaths([]string{target}, sink)
		slowNotice.Stop()
		if err != nil {
			if sink != nil && sink.failedHR == 0x80270021 {
				if activeProgress != nil {
					activeProgress.setMessage("Windows seems to be busy with these files. Forcey is still working - no action needed.")
				}
				if !transientRecycleNoticeShown {
					warn("Windows seems to be busy with these files.")
					info("This can happen briefly after copying, extracting, downloading, or scanning many files.")
					info("Forcey is still working - no action needed.")
					transientRecycleNoticeShown = true
				}
			}
			warn(fmt.Sprintf("Recycle Bin attempt failed for %q: %v", target, err))
		}
		pinner.Unpin()
		if activeProgress != nil {
			activeProgress.estimate(target, base+span)
		}
		runtime.KeepAlive(sink)
	}
}

func recyclePaths(paths []string, sink *iFileOperationProgressSink) error {
	var operation *iFileOperation
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOperation)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOperation)),
		uintptr(unsafe.Pointer(&operation)),
	)
	if !hresultSucceeded(hr) || operation == nil || operation.vtable == nil {
		return fmt.Errorf("CoCreateInstance(IFileOperation) failed: 0x%08X", uint32(hr))
	}
	defer syscall.SyscallN(operation.vtable.release, uintptr(unsafe.Pointer(operation)))

	flags := uintptr(fofSilent | fofNoConfirmation | fofAllowUndo | fofNoConfirmMkdir | fofNoErrorUI | fofxRecycleOnDelete)
	hr, _, _ = syscall.SyscallN(
		operation.vtable.setOperationFlags,
		uintptr(unsafe.Pointer(operation)),
		flags,
	)
	if !hresultSucceeded(hr) {
		return fmt.Errorf("IFileOperation.SetOperationFlags failed: 0x%08X", uint32(hr))
	}

	for _, path := range paths {
		if activeCancellationCheck != nil && activeCancellationCheck() {
			return fmt.Errorf("Recycle Bin operation was cancelled")
		}
		pathPointer, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		var item *iShellItem
		hr, _, _ = procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(pathPointer)), 0, uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&item)))
		if !hresultSucceeded(hr) || item == nil || item.vtable == nil {
			return fmt.Errorf("SHCreateItemFromParsingName failed: 0x%08X", uint32(hr))
		}
		hr, _, _ = syscall.SyscallN(operation.vtable.deleteItem, uintptr(unsafe.Pointer(operation)), uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(sink)))
		syscall.SyscallN(item.vtable.release, uintptr(unsafe.Pointer(item)))
		if !hresultSucceeded(hr) {
			return fmt.Errorf("IFileOperation.DeleteItem failed: 0x%08X", uint32(hr))
		}
	}

	performHR, _, _ := syscall.SyscallN(
		operation.vtable.performOperations,
		uintptr(unsafe.Pointer(operation)),
	)

	var aborted int32
	abortedHR, _, _ := syscall.SyscallN(
		operation.vtable.getAnyOperationsAborted,
		uintptr(unsafe.Pointer(operation)),
		uintptr(unsafe.Pointer(&aborted)),
	)
	if !hresultSucceeded(abortedHR) {
		return fmt.Errorf("IFileOperation.GetAnyOperationsAborted failed: 0x%08X", uint32(abortedHR))
	}
	if activeCancellationCheck != nil && activeCancellationCheck() {
		return fmt.Errorf("Recycle Bin operation was cancelled by Forcey")
	}
	if sink != nil && sink.failedHR != 0 {
		return fmt.Errorf("Recycle Bin deletion failed for %q: HRESULT 0x%08X", sink.failedPath, sink.failedHR)
	}
	if uint32(performHR) == hresultCancelled {
		return fmt.Errorf("Windows Shell reported cancellation: HRESULT 0x%08X", uint32(performHR))
	}
	if !hresultSucceeded(performHR) {
		return fmt.Errorf("IFileOperation.PerformOperations failed: 0x%08X", uint32(performHR))
	}
	if aborted != 0 {
		return fmt.Errorf("Windows Shell aborted one or more Recycle Bin operations (PerformOperations HRESULT 0x%08X)", uint32(performHR))
	}
	runtime.KeepAlive(sink)
	return nil
}

func progressSinkQueryInterface(this, requestedIID, object uintptr) uintptr {
	if object == 0 || requestedIID == 0 {
		return eNoInterface
	}
	requested := *(*guid)(unsafe.Pointer(requestedIID))
	if requested != iidIUnknown && requested != iidIFileOperationProgressSink {
		*(*uintptr)(unsafe.Pointer(object)) = 0
		return eNoInterface
	}
	*(*uintptr)(unsafe.Pointer(object)) = this
	progressSinkAddRef(this)
	return 0
}

func progressSinkAddRef(this uintptr) uintptr {
	if this == 0 {
		return 0
	}
	sink := (*iFileOperationProgressSink)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&sink.references, 1))
}

func progressSinkRelease(this uintptr) uintptr {
	if this == 0 {
		return 0
	}
	sink := (*iFileOperationProgressSink)(unsafe.Pointer(this))
	remaining := atomic.AddInt32(&sink.references, -1)
	if remaining < 0 {
		atomic.StoreInt32(&sink.references, 0)
		remaining = 0
	}
	return uintptr(remaining)
}

func progressSinkStartOperations(this uintptr) uintptr { return 0 }

func progressSinkFinishOperations(this, result uintptr) uintptr { return 0 }

func progressSinkPreRenameItem(this, flags, item, newName uintptr) uintptr { return 0 }

func progressSinkPostRenameItem(this, flags, item, newName, result, createdItem uintptr) uintptr {
	return 0
}

func progressSinkPreMoveItem(this, flags, item, destination, newName uintptr) uintptr { return 0 }

func progressSinkPostMoveItem(this, flags, item, destination, newName, result, createdItem uintptr) uintptr {
	return 0
}

func progressSinkPreCopyItem(this, flags, item, destination, newName uintptr) uintptr { return 0 }

func progressSinkPostCopyItem(this, flags, item, destination, newName, result, createdItem uintptr) uintptr {
	return 0
}

func progressSinkPreDeleteItem(this, flags, item uintptr) uintptr {
	sink := progressSinkFromThis(this)
	if sink == nil {
		return 0
	}
	if activeCancellationCheck != nil && activeCancellationCheck() {
		return hresultCancelled
	}
	path := shellItemFileSystemPath(item)
	if path != "" {
		sink.currentPath = path
	}
	if sink.reporter != nil {
		sink.reporter.current(sink.currentPath)
	}
	return 0
}

func progressSinkPostDeleteItem(this, flags, item, result, createdItem uintptr) uintptr {
	sink := progressSinkFromThis(this)
	if sink == nil {
		return 0
	}

	path := shellItemFileSystemPath(item)
	if path == "" {
		path = sink.currentPath
	}

	if !hresultSucceeded(result) {
		if sink.failedHR == 0 {
			sink.failedHR = uint32(result)
			sink.failedPath = path
		}
		return 0
	}

	if sink.reporter != nil {
		sink.reporter.advance(path, 0)
	}
	return 0
}

func progressSinkPreNewItem(this, flags, destination, newName uintptr) uintptr { return 0 }

func progressSinkPostNewItem(this, flags, destination, newName, templateName, attributes, result, newItem uintptr) uintptr {
	return 0
}

func progressSinkUpdateProgress(this, total, completed uintptr) uintptr {
	sink := progressSinkFromThis(this)
	if activeCancellationCheck != nil && activeCancellationCheck() {
		return hresultCancelled
	}
	if sink == nil || sink.reporter == nil || total == 0 {
		return 0
	}
	fraction := float64(completed) / float64(total)
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	sink.reporter.estimate(sink.currentPath, sink.base+sink.span*fraction)
	return 0
}

func progressSinkResetTimer(this uintptr) uintptr  { return 0 }
func progressSinkPauseTimer(this uintptr) uintptr  { return 0 }
func progressSinkResumeTimer(this uintptr) uintptr { return 0 }

func progressSinkFromThis(this uintptr) *iFileOperationProgressSink {
	if this == 0 {
		return nil
	}
	return (*iFileOperationProgressSink)(unsafe.Pointer(this))
}

func shellItemFileSystemPath(item uintptr) string {
	if item == 0 {
		return ""
	}
	shellItem := (*iShellItem)(unsafe.Pointer(item))
	if shellItem.vtable == nil || shellItem.vtable.getDisplayName == 0 {
		return ""
	}
	var value *uint16
	hr, _, _ := syscall.SyscallN(
		shellItem.vtable.getDisplayName,
		item,
		sigdnFileSystemPath,
		uintptr(unsafe.Pointer(&value)),
	)
	if !hresultSucceeded(hr) || value == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(value)))

	buffer := (*[32768]uint16)(unsafe.Pointer(value))
	length := 0
	for length < len(buffer) && buffer[length] != 0 {
		length++
	}
	return syscall.UTF16ToString(buffer[:length])
}

func hresultSucceeded(value uintptr) bool {
	return int32(uint32(value)) >= 0
}
