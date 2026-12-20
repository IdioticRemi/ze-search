package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckQuietPassAndFail(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "check.log")

	var out, errOut bytes.Buffer
	code := run([]string{"--log", logFile}, &out, &errOut, func(w io.Writer) (int, error) {
		fmt.Fprintln(w, "line 1\nline 2\nok")
		return 0, nil
	})
	if code != 0 {
		t.Fatalf("expected 0, got %d; stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "check: PASS") || strings.Contains(out.String(), "line 1") {
		t.Fatalf("expected compact pass summary, got: %s", out.String())
	}
	saved, err := os.ReadFile(logFile)
	if err != nil || !strings.Contains(string(saved), "line 1") {
		t.Fatalf("expected full log written to %s", logFile)
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"--log", logFile, "--tail", "2"}, &out, &errOut, func(w io.Writer) (int, error) {
		fmt.Fprintln(w, "noise 1\nnoise 2\nnoise 3\nFAIL pkg/foo\nboom")
		return 3, nil
	})
	if code != 3 {
		t.Fatalf("expected exact exit code 3, got %d", code)
	}
	if !strings.Contains(errOut.String(), "check: FAIL (exit 3") ||
		!strings.Contains(errOut.String(), "FAIL pkg/foo") ||
		!strings.Contains(errOut.String(), "boom") ||
		strings.Contains(errOut.String(), "noise 1") {
		t.Fatalf("unexpected failure tail:\n%s", errOut.String())
	}
}
