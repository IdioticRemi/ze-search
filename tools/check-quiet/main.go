// Command check-quiet runs `vp run check` and writes the full output to a log
// file while printing a compact summary (or the failing tail) to stdout/stderr.
// It never duplicates the check pipeline. (When invoked via `go run`, Go
// collapses any non-zero child exit code to 1; the binary itself forwards the
// child exit code.)
//
//	vp run check:quiet
//	go run ./tools/check-quiet [--log .design/check.log] [--tail 80]
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const defaultLogPath = ".design/check.log"

func main() {
	code := run(os.Args[1:], os.Stdout, os.Stderr, execVPCheck)
	if code != 0 {
		os.Exit(code)
	}
}

type runner func(log io.Writer) (int, error)

func execVPCheck(log io.Writer) (int, error) {
	cmd := exec.Command("vp", "run", "check")
	cmd.Stdout = log
	cmd.Stderr = log
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 1, err
}

func run(args []string, stdout, stderr io.Writer, runCheck runner) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("check-quiet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logPath := fs.String("log", defaultLogPath, "file to write complete check output to")
	tailLines := fs.Int("tail", 80, "number of trailing log lines to print on failure")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "check-quiet: unexpected arguments %q\n", fs.Args())
		return 2
	}

	if err := os.MkdirAll(filepath.Dir(*logPath), 0o755); err != nil {
		fmt.Fprintln(stderr, "check-quiet:", err)
		return 1
	}
	f, err := os.Create(*logPath)
	if err != nil {
		fmt.Fprintln(stderr, "check-quiet:", err)
		return 1
	}

	var buf bytes.Buffer
	mw := io.MultiWriter(f, &buf)
	start := time.Now()
	code, runErr := runCheck(mw)
	elapsed := time.Since(start).Round(100 * time.Millisecond)
	closeErr := f.Close()
	if runErr != nil {
		fmt.Fprintf(stderr, "check: FAIL (%s) — %v — log: %s\n", elapsed, runErr, *logPath)
		return code
	}
	if closeErr != nil {
		fmt.Fprintf(stderr, "check-quiet: close log: %v\n", closeErr)
		return 1
	}

	if code == 0 {
		fmt.Fprintf(stdout, "check: PASS (%s) — log: %s\n", elapsed, *logPath)
		return 0
	}

	fmt.Fprintf(stderr, "check: FAIL (exit %d, %s) — log: %s\n", code, elapsed, *logPath)
	for _, line := range tail(buf.String(), *tailLines) {
		fmt.Fprintln(stderr, line)
	}
	return code
}

func tail(s string, n int) []string {
	if n <= 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
