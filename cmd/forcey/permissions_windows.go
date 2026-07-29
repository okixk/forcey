package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	fileAttributeReparsePoint = 0x00000400
	permissionHelperTimeout   = 30 * time.Second
	permissionHelperWaitDelay = 2 * time.Second
)

var permissionHelperRunner = runPermissionHelper

// walkTreeNoReparse visits root and every entry below it in pre-order. The
// visitor runs before a directory is opened so permission repairs on the
// directory can make its children enumerable. Reparse points are visited as
// objects, but are never opened or traversed.
func walkTreeNoReparse(root string, visit func(path string, attributes uint32)) {
	pending := []string{root}
	for len(pending) > 0 {
		if activeCancellationCheck != nil && activeCancellationCheck() {
			return
		}
		index := len(pending) - 1
		path := pending[index]
		pending = pending[:index]

		attributes, _ := getFileAttributes(path)
		visit(path, attributes)

		// Recheck after the visitor: it may have repaired access, and a path
		// must still be a real directory (not a junction or other reparse
		// point) immediately before Forcey attempts to enumerate it.
		attributes, ok := getFileAttributes(path)
		if !ok ||
			attributes&fileAttributeDirectory == 0 ||
			attributes&fileAttributeReparsePoint != 0 {
			continue
		}

		entries, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		// os.ReadDir sorts by name. Push in reverse so the iterative walk
		// retains that deterministic order without risking deep recursion.
		for entryIndex := len(entries) - 1; entryIndex >= 0; entryIndex-- {
			pending = append(pending, filepath.Join(path, entries[entryIndex].Name()))
		}
	}
}

func getFileAttributes(path string) (uint32, bool) {
	pointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return invalidFileAttributes, false
	}
	attributes, _, _ := procGetFileAttrs.Call(uintptr(unsafe.Pointer(pointer)))
	value := uint32(attributes)
	return value, value != invalidFileAttributes
}

func clearAttributes(targets []string) {
	forEachPlannedPath(targets, func(path string, attributes uint32) {
		// Reparse objects are deliberately skipped: this path-based API has no
		// OPEN_REPARSE_POINT equivalent, and safety is more important than
		// changing a link's attributes.
		if attributes == invalidFileAttributes || attributes&fileAttributeReparsePoint != 0 {
			return
		}
		wanted := attributes &^ uint32(0x1|0x2|0x4) // READONLY, HIDDEN, SYSTEM
		if wanted == 0 {
			wanted = 0x80
		} // FILE_ATTRIBUTE_NORMAL
		pointer, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return
		}
		procSetFileAttrs.Call(uintptr(unsafe.Pointer(pointer)), uintptr(wanted))
	})
}

func resetPermissions(targets []string) {
	icacls := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
	batchPermissionPaths(targets, func(paths []string) { permissionHelperRunner(icacls, append(paths, "/reset", "/C", "/L", "/Q")...) })
}

func grantDeletionAccess(targets []string) {
	icacls := filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
	const administrators = "*S-1-5-32-544"

	batchPermissionPaths(targets, func(paths []string) {
		permissionHelperRunner(icacls, append(paths, "/setowner", administrators, "/C", "/L", "/Q")...)
	})
	// A non-inheriting grant is intentional: enumeration is planned locally and
	// no helper is ever asked to recurse through a reparse point.
	batchPermissionPaths(targets, func(paths []string) {
		permissionHelperRunner(icacls, append(paths, "/grant:r", administrators+":F", "/C", "/L", "/Q")...)
	})
}

func forEachPlannedPath(targets []string, visit func(string, uint32)) {
	used := false
	for _, entry := range activeDeletionPlan.entries {
		if activeCancellationCheck != nil && activeCancellationCheck() {
			return
		}
		for _, target := range targets {
			if sameOrInside(entry.path, target) {
				if _, err := os.Lstat(entry.path); err == nil {
					visit(entry.path, entry.attributes)
				}
				used = true
				break
			}
		}
	}
	if used {
		return
	}
	for _, target := range targets {
		if activeCancellationCheck != nil && activeCancellationCheck() {
			return
		}
		walkTreeNoReparse(target, func(path string, attributes uint32) {
			if activeCancellationCheck == nil || !activeCancellationCheck() {
				visit(path, attributes)
			}
		})
	}
}

func batchPermissionPaths(targets []string, run func([]string)) {
	batch := make([]string, 0, 96)
	chars := 0
	forEachPlannedPath(targets, func(path string, _ uint32) {
		if len(batch) >= 96 || chars+len(path)+3 > 24000 {
			run(batch)
			batch, chars = nil, 0
		}
		batch, chars = append(batch, path), chars+len(path)+3
	})
	if len(batch) > 0 {
		run(batch)
	}
}

func runPermissionHelper(name string, args ...string) {
	err := runCommandWithTimeout(permissionHelperTimeout, name, args...)
	if errors.Is(err, context.DeadlineExceeded) {
		warn("Permission helper timed out and was stopped: " + strings.ToLower(filepath.Base(name)))
	}
}

func runCommandWithTimeout(timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.WaitDelay = permissionHelperWaitDelay
	err := cmd.Run()
	if ctx.Err() != nil {
		// CommandContext kills the process and Run waits for cleanup before
		// returning, so no permission helper survives its deadline.
		return ctx.Err()
	}
	return err
}
