// Command setup-worktree makes a fresh checkout ready to build and test: it
// installs JS deps (and with them the git hook), downloads Go modules and
// compiles the packages, tests and `go tool` binaries so the first
// `vp run check` doesn't pay for all of it. T3 Code runs it from t3.json when
// it creates a worktree.
//
//	go run ./tools/setup-worktree
//
// T3 runs setup in the background, so an agent can start before it ends.
// .t3/setup-running holds this PID until setup ends with .t3/setup-done or
// .t3/setup-failed (with the output tail), so agents wait instead of racing it
// with their own `vp install`.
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
	"syscall"
)

const markerDir = ".t3"

var (
	running = filepath.Join(markerDir, "setup-running")
	done    = filepath.Join(markerDir, "setup-done")
	failed  = filepath.Join(markerDir, "setup-failed")
)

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

func main() {
	if err := os.MkdirAll(markerDir, 0o755); err != nil {
		fatal(err)
	}
	for _, m := range []string{done, failed} {
		if err := os.Remove(m); err != nil && !errors.Is(err, os.ErrNotExist) {
			fatal(err)
		}
	}
	if err := os.WriteFile(running, fmt.Appendf(nil, "%d\n", os.Getpid()), 0o644); err != nil {
		fatal(err)
	}

	// A cancelled setup must still leave a marker, or agents would wait
	// forever. Cancelling the context kills the running step.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := run(ctx)
	if ctx.Err() != nil {
		err = errors.New("cancelled")
	}
	_ = os.Remove(running)
	if err != nil {
		_ = os.WriteFile(failed, []byte(err.Error()+"\n"), 0o644)
		fatal(err)
	}
	if err := os.WriteFile(done, nil, 0o644); err != nil {
		fatal(err)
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
type tailWriter struct{ buf []byte }

const tailSize = 8 << 10

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > tailSize {
		t.buf = t.buf[len(t.buf)-tailSize:]
	}
	return len(p), nil
}

func (t *tailWriter) String() string { return strings.TrimSpace(string(t.buf)) }

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "setup-worktree:", err)
	os.Exit(1)
}
