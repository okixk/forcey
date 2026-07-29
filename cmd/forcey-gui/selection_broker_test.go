package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
)

func TestCollectExplorerSelectionCombinesProcesses(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)

	const count = 24
	type result struct {
		targets []string
		leader  bool
		err     error
	}
	results := make(chan result, count)
	start := make(chan struct{})
	var waitGroup sync.WaitGroup

	for index := 0; index < count; index++ {
		waitGroup.Add(1)
		go func(index int) {
			defer waitGroup.Done()
			<-start
			target := filepath.Join(cache, fmt.Sprintf("target-%02d", index))
			targets, leader, err := collectExplorerSelection([]string{target})
			results <- result{targets: targets, leader: leader, err: err}
		}(index)
	}
	close(start)
	waitGroup.Wait()
	close(results)

	leaders := 0
	var targets []string
	for result := range results {
		if result.err != nil {
			t.Fatalf("collectExplorerSelection returned an error: %v", result.err)
		}
		if result.leader {
			leaders++
			targets = result.targets
		}
	}
	if leaders != 1 {
		t.Fatalf("leader count = %d, want 1", leaders)
	}
	if len(targets) != count {
		t.Fatalf("combined target count = %d, want %d: %#v", len(targets), count, targets)
	}

	sort.Strings(targets)
	for index := 0; index < count; index++ {
		want := filepath.Join(cache, fmt.Sprintf("target-%02d", index))
		if targets[index] != want {
			t.Fatalf("target %d = %q, want %q", index, targets[index], want)
		}
	}

	queueDirectory := filepath.Join(cache, "Forcey", "ExplorerSelection")
	entries, err := os.ReadDir(queueDirectory)
	if err != nil {
		t.Fatalf("could not inspect selection queue: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("selection queue was not empty after collection: %#v", entries)
	}
}
