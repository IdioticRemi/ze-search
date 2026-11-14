// Command gen-check regenerates web/src/gen with tygo and fails if the
// result differs from what was on disk, i.e. someone changed internal/api
// without running `vp run gen`. Unlike `git diff`, it works on uncommitted
// changes too. The regenerated file is left in place so a rerun passes.
//
//	go run ./tools/gen-check
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
)

const generated = "web/src/gen/api.ts"

func main() {
	before, err := os.ReadFile(generated)
	if err != nil && !os.IsNotExist(err) {
		fail(err)
	}
	cmd := exec.Command("go", "tool", "tygo", "generate")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fail(fmt.Errorf("tygo: %w", err))
	}
	after, err := os.ReadFile(generated)
	if err != nil {
		fail(err)
	}
	if !bytes.Equal(normalize(before), normalize(after)) {
		fail(fmt.Errorf("%s was out of date with internal/api; it has been regenerated, review and commit it", generated))
	}
}

// normalize ignores CRLF vs LF differences from Windows checkouts.
func normalize(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gen-check:", err)
	os.Exit(1)
}
