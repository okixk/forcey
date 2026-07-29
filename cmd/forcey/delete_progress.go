package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

type deletionScan struct {
	items       int64
	bytes       int64
	directories int64
	entries     []plannedEntry
}

type plannedEntry struct {
	path       string
	attributes uint32
	size       int64
}

var activeDeletionPlan deletionScan

func removeTargets(targets []string, permanent bool) {
	if permanent {
		permanentlyDeleteTargets(targets)
		return
	}
	recycleTargets(targets)
}

func permanentlyDeleteTargets(targets []string) {
	ordered := append([]string(nil), targets...)
	sort.Slice(ordered, func(i, j int) bool {
		return len(ordered[i]) > len(ordered[j])
	})

	scan := activeDeletionPlan
	if len(scan.entries) == 0 {
		scan = scanDeletionTargets(ordered)
	}
	if activeProgress != nil {
		activeProgress.beginOperation(scan.items, scan.bytes, "Permanently deleting")
	}

	for _, target := range ordered {
		deleteTargetIncrementally(target)
	}
}

func scanDeletionTargets(targets []string) deletionScan {
	var result deletionScan
	if activeProgress != nil {
		activeProgress.beginScan()
	}

	for _, target := range targets {
		walkTreeNoReparse(target, func(path string, attributes uint32) {
			result.items++
			entry := plannedEntry{path: path, attributes: attributes}
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				entry.size = info.Size()
				result.bytes += entry.size
			}
			if attributes&fileAttributeDirectory != 0 {
				result.directories++
			}
			result.entries = append(result.entries, entry)
			if activeProgress != nil && (result.items < 100 || result.items%128 == 0) {
				activeProgress.scanProgress(path, result.items, result.bytes)
			}
		})
	}
	activeDeletionPlan = result
	if activeProgress != nil {
		activeProgress.scanned(result.items, result.bytes, result.directories)
	}

	return result
}

func deleteTargetIncrementally(target string) {
	info, err := os.Lstat(target)
	if err != nil {
		progressAdvance(target, 0)
		return
	}

	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(target)
		progressAdvance(target, regularFileSize(info))
		return
	}

	directories := make([]string, 0, 64)
	_ = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				directories = append(directories, path)
				return filepath.SkipDir
			}
			if entry == nil && path == target {
				directories = append(directories, target)
			} else {
				progressAdvance(path, 0)
			}
			return nil
		}

		if entry.IsDir() {
			directories = append(directories, path)
			return nil
		}

		var size int64
		if entryInfo, infoErr := entry.Info(); infoErr == nil {
			size = regularFileSize(entryInfo)
		}
		_ = os.Remove(path)
		progressAdvance(path, size)
		return nil
	})

	for index := len(directories) - 1; index >= 0; index-- {
		_ = os.Remove(directories[index])
		progressAdvance(directories[index], 0)
	}
}

func regularFileSize(info fs.FileInfo) int64 {
	if info != nil && info.Mode().IsRegular() && info.Size() > 0 {
		return info.Size()
	}
	return 0
}

func progressAdvance(path string, size int64) {
	if activeProgress != nil {
		activeProgress.advance(path, size)
	}
}
