package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func writeTestPNG(t *testing.T, path string, c color.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.SetRGBA(0, 0, c)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func setupGitPair(t *testing.T) (repo, bare string) {
	t.Helper()
	bare = filepath.Join(t.TempDir(), "remote.git")
	runGit(t, ".", "init", "--bare", bare)
	repo = t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")
	runGit(t, repo, "remote", "add", "origin", bare)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "init")
	return repo, bare
}

func TestShotsPublishDryRunAndPushAndFastForwardUpdate(t *testing.T) {
	repo, bare := setupGitPair(t)
	writeTestPNG(t, filepath.Join(repo, defaultShotsDir, "before", "home-dark-desktop.png"), color.RGBA{10, 10, 10, 255})
	writeTestPNG(t, filepath.Join(repo, defaultShotsDir, "after", "home-dark-desktop.png"), color.RGBA{20, 20, 20, 255})
	// manifest.json exists in shot folder and must NOT be published.
	if err := os.WriteFile(filepath.Join(repo, defaultShotsDir, "after", "manifest.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry run creates nothing on remote.
	var out, errOut bytes.Buffer
	code := run([]string{"ui-fix", "--files", "home-dark-desktop"}, repo, &out, &errOut)
	if code != 0 {
		t.Fatalf("dry run failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "dry run -> origin screenshots/ui-fix") {
		t.Fatalf("unexpected dry run output:\n%s", out.String())
	}
	if refs := strings.TrimSpace(runGit(t, bare, "branch", "--list")); refs != "" {
		t.Fatalf("dry run must not push branches, got %q", refs)
	}

	// Push publishes only the explicitly listed PNG pair.
	out.Reset()
	errOut.Reset()
	code = run([]string{"--", "ui-fix", "--files", "home-dark-desktop", "--push"}, repo, &out, &errOut)
	if code != 0 {
		t.Fatalf("push failed (%d): %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "| `home-dark-desktop.png` |") {
		t.Fatalf("expected markdown table after push, got:\n%s", out.String())
	}
	tree := runGit(t, bare, "ls-tree", "-r", "--name-only", "refs/heads/screenshots/ui-fix")
	wantTree := "after/home-dark-desktop.png\nbefore/home-dark-desktop.png\n"
	if tree != wantTree {
		t.Fatalf("unexpected published tree:\ngot:\n%s\nwant:\n%s", tree, wantTree)
	}
	firstSHA := strings.TrimSpace(runGit(t, bare, "rev-parse", "refs/heads/screenshots/ui-fix"))

	// Updating with a changed image creates a child commit (fast-forward, no force-push).
	writeTestPNG(t, filepath.Join(repo, defaultShotsDir, "after", "home-dark-desktop.png"), color.RGBA{99, 20, 20, 255})
	out.Reset()
	errOut.Reset()
	code = run([]string{"ui-fix", "--files", "home-dark-desktop.png", "--push"}, repo, &out, &errOut)
	if code != 0 {
		t.Fatalf("update push failed (%d): %s", code, errOut.String())
	}
	parentSHA := strings.TrimSpace(runGit(t, bare, "rev-parse", "refs/heads/screenshots/ui-fix^"))
	if parentSHA != firstSHA {
		t.Fatalf("expected fast-forward child of %s, got parent %s", firstSHA, parentSHA)
	}

	// Working branch & cleanliness must remain untouched.
	if br := strings.TrimSpace(runGit(t, repo, "branch", "--show-current")); br != "main" {
		t.Fatalf("expected to remain on main, got %q", br)
	}
}

func TestShotsPublishValidation(t *testing.T) {
	repo, _ := setupGitPair(t)
	badFile := filepath.Join(repo, defaultShotsDir, "after", "fake.png")
	if err := os.MkdirAll(filepath.Dir(badFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badFile, []byte("not a png"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := [][]string{
		{"bad..topic", "--files", "home"},
		{"ok-topic", "--files", "../escape"},
		{"ok-topic", "--files", "manifest.json"},
		{"ok-topic", "--files", "fake", "--after-only"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		if code := run(args, repo, &out, &errOut); code == 0 {
			t.Errorf("expected failure for args %v, got stdout=%s", args, out.String())
		}
	}

	if got := githubRepoBase("git@github.com:IdioticRemi/ze-search.git"); got != "https://github.com/IdioticRemi/ze-search" {
		t.Errorf("unexpected ssh repo base: %q", got)
	}
	if got := githubRepoBase("https://github.com/IdioticRemi/ze-search.git"); got != "https://github.com/IdioticRemi/ze-search" {
		t.Errorf("unexpected https repo base: %q", got)
	}
}
