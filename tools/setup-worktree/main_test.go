package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAcquireSetupConcurrentOnlyOneWins(t *testing.T) {
	dir := t.TempDir()
	_, running, done, failed := markerPaths(dir)
	// Seed a stale setup-running marker and old outcome markers.
	if err := os.WriteFile(running, []byte("99999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(done, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(failed, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	const contenders = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	var wins atomic.Int32
	var locked atomic.Int32
	var winnerLock io.Closer
	var mu sync.Mutex
	errs := make(chan error, contenders)

	for i := range contenders {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			lock, err := acquireSetup(dir, 1000+id)
			if err == nil {
				wins.Add(1)
				mu.Lock()
				winnerLock = lock
				mu.Unlock()
				return
			}
			if errors.Is(err, errAlreadyLocked) {
				locked.Add(1)
				return
			}
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("unexpected error: %v", err)
	}
	if wins.Load() != 1 || locked.Load() != contenders-1 {
		t.Fatalf("wins=%d locked=%d; want 1 and %d", wins.Load(), locked.Load(), contenders-1)
	}
	if _, err := os.Stat(done); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale setup-done removed, got %v", err)
	}
	if _, err := os.Stat(failed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale setup-failed removed, got %v", err)
	}

	// While held, another acquire fails cleanly.
	if _, err := acquireSetup(dir, 2000); !errors.Is(err, errAlreadyLocked) {
		t.Fatalf("expected errAlreadyLocked while held, got %v", err)
	}

	// Releasing lets the next acquire succeed cleanly.
	if err := winnerLock.Close(); err != nil {
		t.Fatalf("close winner lock: %v", err)
	}
	next, err := acquireSetup(dir, 2001)
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	defer func() { _ = next.Close() }()
	got, err := os.ReadFile(running)
	if err != nil || strings.TrimSpace(string(got)) != "2001" {
		t.Fatalf("running marker = %q, %v; want 2001", got, err)
	}
}

func TestFinishMarkersAtomicAndPreservesRunningOnWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		runErr error
		want   string
		absent string
	}{
		{"success", nil, "setup-done", "setup-failed"},
		{"failure", errors.New("boom"), "setup-failed", "setup-done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			_, running, _, _ := markerPaths(dir)
			if err := os.WriteFile(running, []byte("42\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := finishMarkers(dir, tc.runErr); err != nil {
				t.Fatalf("finishMarkers: %v", err)
			}
			if _, err := os.Stat(running); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected setup-running removed, got %v", err)
			}
			body, err := os.ReadFile(filepath.Join(dir, tc.want))
			if err != nil {
				t.Fatalf("expected %s present, got %v", tc.want, err)
			}
			if tc.runErr != nil && string(body) != "boom\n" {
				t.Fatalf("setup-failed = %q; want %q", body, "boom\n")
			}
			if _, err := os.Stat(filepath.Join(dir, tc.absent)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected %s absent, got %v", tc.absent, err)
			}
		})
	}

	t.Run("preserves running when outcome write fails", func(t *testing.T) {
		dir := t.TempDir()
		_, running, _, failed := markerPaths(dir)
		if err := os.WriteFile(running, []byte("42\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Making setup-failed a directory forces atomic rename to fail.
		if err := os.Mkdir(failed, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := finishMarkers(dir, errors.New("boom")); err == nil {
			t.Fatal("expected finishMarkers error when setup-failed is a directory")
		}
		if _, err := os.Stat(running); err != nil {
			t.Fatalf("expected setup-running preserved on outcome write failure, got %v", err)
		}
	})
}

func TestTailWriterConcurrentWrites(t *testing.T) {
	var tw tailWriter
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_, _ = tw.Write([]byte("line\n"))
			}
		}()
	}
	wg.Wait()
	if got := len(tw.String()); got == 0 || got > tailSize {
		t.Fatalf("unexpected tailWriter length: %d", got)
	}
}
