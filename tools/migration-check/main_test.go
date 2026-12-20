package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	migDir := filepath.Join(dir, defaultMigrationsDir)
	if err := os.MkdirAll(migDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(migDir, "00001_init.sql"), []byte("-- +goose Up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "init")
	return dir
}

func TestMigrationCheckDetectsBaseCollision(t *testing.T) {
	dir := initRepo(t)
	migDir := filepath.Join(dir, defaultMigrationsDir)

	// Branch adds 00002_feature.sql (untracked first, then committed).
	runGit(t, dir, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(migDir, "00002_feature.sql"), []byte("-- +goose Up\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Main also advances with 00002_lenses.sql (stage only lenses, not untracked feature file).
	runGit(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(migDir, "00002_lenses.sql"), []byte("-- +goose Up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", filepath.ToSlash(filepath.Join(defaultMigrationsDir, "00002_lenses.sql")))
	runGit(t, dir, "commit", "-m", "add lenses")

	// Back on feature with uncommitted 00002_feature.sql -> must fail.
	runGit(t, dir, "checkout", "feature")
	var out, errOut bytes.Buffer
	code := run([]string{"--base", "main"}, dir, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected collision exit 1, got %d; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "00002_feature.sql") || !strings.Contains(errOut.String(), "00002_lenses.sql") {
		t.Fatalf("expected collision details, got:\n%s", errOut.String())
	}

	// Committed 00002_feature.sql on feature -> must also fail.
	runGit(t, dir, "add", filepath.ToSlash(filepath.Join(defaultMigrationsDir, "00002_feature.sql")))
	runGit(t, dir, "commit", "-m", "add feature")
	out.Reset()
	errOut.Reset()
	code = run([]string{"--base", "main"}, dir, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected committed collision exit 1, got %d; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}

	// Renaming via `git mv` to another colliding 00002 name -> must still fail.
	runGit(t, dir, "mv", filepath.ToSlash(filepath.Join(defaultMigrationsDir, "00002_feature.sql")), filepath.ToSlash(filepath.Join(defaultMigrationsDir, "00002_renamed.sql")))
	out.Reset()
	errOut.Reset()
	code = run([]string{"--base", "main"}, dir, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected renamed collision exit 1, got %d; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "00002_renamed.sql") || !strings.Contains(errOut.String(), "00002_lenses.sql") {
		t.Fatalf("expected renamed collision details, got:\n%s", errOut.String())
	}

	// Renumber to 00003_feature.sql -> must pass.
	runGit(t, dir, "mv", filepath.ToSlash(filepath.Join(defaultMigrationsDir, "00002_renamed.sql")), filepath.ToSlash(filepath.Join(defaultMigrationsDir, "00003_feature.sql")))
	runGit(t, dir, "commit", "-m", "renumber feature")
	out.Reset()
	errOut.Reset()
	code = run([]string{"--base", "main"}, dir, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0 after renumber, got %d; stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "ok") {
		t.Fatalf("expected ok summary, got: %s", out.String())
	}
}

func TestMigrationCheckDetectsLocalDuplicatesAndMissingBase(t *testing.T) {
	dir := initRepo(t)
	migDir := filepath.Join(dir, defaultMigrationsDir)

	// Missing base ref warns cleanly without failing unless --require-base.
	var out, errOut bytes.Buffer
	code := run([]string{"--base", "origin/missing"}, dir, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0 when base ref missing, got %d; stderr=%s", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "not available locally") {
		t.Fatalf("expected warning about missing base, got: %s", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = run([]string{"--base", "origin/missing", "--require-base"}, dir, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected exit 1 with --require-base, got %d", code)
	}

	// Local duplicate fails immediately even without base ref.
	if err := os.WriteFile(filepath.Join(migDir, "00001_other.sql"), []byte("-- +goose Up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"--base", "origin/missing"}, dir, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected exit 1 on duplicate local migration, got %d", code)
	}
	if !strings.Contains(errOut.String(), "duplicate local migration 00001") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}
