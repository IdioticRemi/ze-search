// Command setup-worktree makes a fresh checkout ready to build and test: it
// installs JS deps (and with them the git hook), downloads Go modules and
// compiles the packages, tests and `go tool` binaries so the first
// `vp run check` doesn't pay for all of it. T3 Code runs it from t3.json when
// it creates a worktree.
//
//	go run ./tools/setup-worktree
//
// T3 runs setup in the background, so an agent can start before it ends.
// .t3/setup.lock provides OS-backed mutual exclusion (automatically released on
// crash/exit); .t3/setup-running, .t3/setup-done, and .t3/setup-failed are
// atomic status markers updated only while holding the lock.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

const markerDir = ".t3"

var errAlreadyLocked = errors.New("already running")

var steps = [][]string{
	// The lockfile must already match: a stale one should fail, not be
	// rewritten. `--yes` answers pnpm's unattended confirmation; stdin is
	// closed so any other prompt fails instead of hanging.
	{"vp", "install", "--frozen-lockfile", "--", "--yes"},
	{"go", "mod", "download"},
	{"go", "build", "./...", "tool"},
	// Compiles every test binary without running any test.
	{"go", "test", "-run", "^$", "./..."},
	// Chromium for the e2e journeys; a no-op when this machine already has it.
	{"vp", "run", "--filter", "web", "e2e:install"},
}

func markerPaths(dir string) (lock, running, done, failed string) {
	return filepath.Join(dir, "setup.lock"),
		filepath.Join(dir, "setup-running"),
		filepath.Join(dir, "setup-done"),
		filepath.Join(dir, "setup-failed")
}

func writeFileAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".setup-marker-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if len(data) > 0 {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// acquireSetup holds an OS-backed exclusive lock on .t3/setup.lock and updates
// status markers while holding it. The lock file is never deleted.
func acquireSetup(dir string, pid int) (io.Closer, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	lockPath, _, _, _ := markerPaths(dir)
	lock, err := acquireLock(lockPath)
	if err != nil {
		return nil, err
	}
	if err := beginMarkers(dir, pid); err != nil {
		_ = finishMarkers(dir, err)
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}

func beginMarkers(dir string, pid int) error {
	_, running, done, failed := markerPaths(dir)
	if err := writeFileAtomic(running, fmt.Appendf(nil, "%d\n", pid)); err != nil {
		return err
	}
	for _, m := range []string{done, failed} {
		if err := os.Remove(m); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// finishMarkers atomically publishes the terminal marker before removing
// setup-running. If publishing fails, setup-running stays intact so observers
// never see a zero-marker gap.
func finishMarkers(dir string, runErr error) error {
	_, running, done, failed := markerPaths(dir)
	var writeErr error
	if runErr != nil {
		writeErr = writeFileAtomic(failed, []byte(runErr.Error()+"\n"))
	} else {
		writeErr = writeFileAtomic(done, nil)
	}
	if writeErr != nil {
		return writeErr
	}
	if remErr := os.Remove(running); remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
		return remErr
	}
	return nil
}

func main() {
	lock, err := acquireSetup(markerDir, os.Getpid())
	if err != nil {
		fatal(err)
	}
	defer func() { _ = lock.Close() }()

	// A cancelled setup must still leave a marker, or agents would wait
	// forever. Cancelling the context kills the running step.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runErr := run(ctx)
	if ctx.Err() != nil {
		runErr = errors.New("cancelled")
	}
	if merr := finishMarkers(markerDir, runErr); merr != nil {
		_ = lock.Close()
		fatal(merr)
	}
	if runErr != nil {
		_ = lock.Close()
		fatal(runErr)
	}
	fmt.Println("setup-worktree: ready")
}

func run(ctx context.Context) error {
	for _, step := range steps {
		fmt.Printf("setup-worktree: %s\n", strings.Join(step, " "))
		var tail tailWriter
		cmd := exec.CommandContext(ctx, step[0], step[1:]...)
		cmd.Stdout = io.MultiWriter(os.Stdout, &tail)
		cmd.Stderr = io.MultiWriter(os.Stderr, &tail)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w\n%s", strings.Join(step, " "), err, tail.String())
		}
	}
	return nil
}

// tailWriter keeps the last few KB of output for the failure marker.
// Safe for concurrent writes from stdout and stderr pipes.
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

const tailSize = 8 << 10

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > tailSize {
		t.buf = t.buf[len(t.buf)-tailSize:]
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "setup-worktree:", err)
	os.Exit(1)
}
