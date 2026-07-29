package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	selectionQuietPeriod = 650 * time.Millisecond
	selectionPollPeriod  = 40 * time.Millisecond
	selectionWaitLimit   = 15 * time.Second
	selectionLockMaxAge  = 30 * time.Second
	selectionRequestAge  = 5 * time.Minute
)

type selectionRequest struct {
	Targets []string `json:"targets"`
	Created int64    `json:"created_unix_nano"`
}

// collectExplorerSelection combines the separate processes that Explorer starts
// for a classic multi-selection verb into one Forcey job. The process that owns
// the broker lock returns the complete target list; the remaining processes
// return leader=false after their request has been consumed.
func collectExplorerSelection(args []string) (targets []string, leader bool, err error) {
	queueDirectory, err := selectionQueueDirectory()
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(queueDirectory, 0o700); err != nil {
		return nil, false, fmt.Errorf("could not create Explorer selection queue: %w", err)
	}
	cleanupOldSelectionFiles(queueDirectory)

	requestPath, err := writeSelectionRequest(queueDirectory, args)
	if err != nil {
		return nil, false, err
	}

	lockPath := filepath.Join(queueDirectory, "broker.lock")
	deadline := time.Now().Add(selectionWaitLimit)
	for {
		if _, statErr := os.Stat(requestPath); errors.Is(statErr, os.ErrNotExist) {
			return nil, false, nil
		}

		lock, lockErr := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if lockErr == nil {
			_, _ = fmt.Fprintf(lock, "%d\n", os.Getpid())
			_ = lock.Close()

			// Another leader may have consumed this request immediately before
			// this process acquired the lock. Do not become an empty second leader.
			if _, statErr := os.Stat(requestPath); errors.Is(statErr, os.ErrNotExist) {
				_ = os.Remove(lockPath)
				return nil, false, nil
			}
			defer os.Remove(lockPath)

			selection, drainErr := drainSelectionQueue(queueDirectory)
			if drainErr != nil {
				return nil, true, drainErr
			}
			return selection, true, nil
		}
		if !errors.Is(lockErr, os.ErrExist) {
			_ = os.Remove(requestPath)
			return nil, false, fmt.Errorf("could not coordinate Explorer selection: %w", lockErr)
		}

		if _, statErr := os.Stat(requestPath); errors.Is(statErr, os.ErrNotExist) {
			return nil, false, nil
		}

		if lockIsStale(lockPath) {
			_ = os.Remove(lockPath)
			continue
		}
		if time.Now().After(deadline) {
			_ = os.Remove(requestPath)
			return nil, false, errors.New("timed out while combining the Explorer selection")
		}
		time.Sleep(selectionPollPeriod)
	}
}

func selectionQueueDirectory() (string, error) {
	cacheDirectory, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("could not locate the current user's cache directory: %w", err)
	}
	return filepath.Join(cacheDirectory, "Forcey", "ExplorerSelection"), nil
}

func writeSelectionRequest(queueDirectory string, args []string) (string, error) {
	request := selectionRequest{
		Targets: append([]string(nil), args...),
		Created: time.Now().UnixNano(),
	}
	contents, err := json.Marshal(request)
	if err != nil {
		return "", fmt.Errorf("could not encode Explorer selection: %w", err)
	}

	file, err := os.CreateTemp(queueDirectory, "selection-*.json.tmp")
	if err != nil {
		return "", fmt.Errorf("could not queue Explorer selection: %w", err)
	}
	temporaryPath := file.Name()
	finalPath := strings.TrimSuffix(temporaryPath, ".tmp")
	removeTemporary := true
	defer func() {
		if removeTemporary {
			_ = os.Remove(temporaryPath)
		}
	}()

	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return "", fmt.Errorf("could not secure Explorer selection queue file: %w", err)
	}
	if _, err := file.Write(contents); err != nil {
		_ = file.Close()
		return "", fmt.Errorf("could not write Explorer selection queue file: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("could not finish Explorer selection queue file: %w", err)
	}
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		return "", fmt.Errorf("could not publish Explorer selection queue file: %w", err)
	}
	removeTemporary = false
	return finalPath, nil
}

func drainSelectionQueue(queueDirectory string) ([]string, error) {
	lastChange := time.Now()
	deadline := time.Now().Add(selectionWaitLimit)
	lastSignature := ""

	for {
		paths, signature, err := selectionRequestFiles(queueDirectory)
		if err != nil {
			return nil, err
		}
		if signature != lastSignature {
			lastSignature = signature
			lastChange = time.Now()
		}
		if len(paths) > 0 && (time.Since(lastChange) >= selectionQuietPeriod || time.Now().After(deadline)) {
			break
		}
		if len(paths) == 0 && time.Now().After(deadline) {
			return nil, errors.New("Explorer selection queue became empty before it could be collected")
		}
		time.Sleep(selectionPollPeriod)
	}

	paths, _, err := selectionRequestFiles(queueDirectory)
	if err != nil {
		return nil, err
	}
	var targets []string
	seen := make(map[string]bool)
	for _, path := range paths {
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("could not read queued Explorer selection: %w", readErr)
		}
		var request selectionRequest
		if json.Unmarshal(contents, &request) != nil {
			_ = os.Remove(path)
			continue
		}
		for _, target := range request.Targets {
			key := strings.ToLower(filepath.Clean(target))
			if !seen[key] {
				seen[key] = true
				targets = append(targets, target)
			}
		}
		_ = os.Remove(path)
	}
	if len(targets) == 0 {
		return nil, errors.New("Explorer did not provide any usable target paths")
	}
	return targets, nil
}

func selectionRequestFiles(queueDirectory string) ([]string, string, error) {
	matches, err := filepath.Glob(filepath.Join(queueDirectory, "selection-*.json"))
	if err != nil {
		return nil, "", fmt.Errorf("could not inspect Explorer selection queue: %w", err)
	}
	sort.Strings(matches)
	var signature strings.Builder
	for _, path := range matches {
		info, statErr := os.Stat(path)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return nil, "", fmt.Errorf("could not inspect Explorer selection request: %w", statErr)
		}
		fmt.Fprintf(&signature, "%s:%d:%d;", filepath.Base(path), info.Size(), info.ModTime().UnixNano())
	}
	return matches, signature.String(), nil
}

func lockIsStale(path string) bool {
	info, err := os.Stat(path)
	return err == nil && time.Since(info.ModTime()) > selectionLockMaxAge
}

func cleanupOldSelectionFiles(queueDirectory string) {
	entries, err := os.ReadDir(queueDirectory)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || (!strings.HasPrefix(entry.Name(), "selection-") && entry.Name() != "broker.lock") {
			continue
		}
		path := filepath.Join(queueDirectory, entry.Name())
		info, statErr := entry.Info()
		if statErr == nil && time.Since(info.ModTime()) > selectionRequestAge {
			_ = os.Remove(path)
		}
	}
}
