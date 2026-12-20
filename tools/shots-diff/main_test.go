package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePNG(t *testing.T, path string, w, h int, c color.RGBA, alter func(*image.RGBA)) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	if alter != nil {
		alter(img)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestShotsDiffClassifiesEveryOutcome(t *testing.T) {
	tmp := t.TempDir()
	before := filepath.Join(tmp, "before")
	after := filepath.Join(tmp, "after")
	black := color.RGBA{0, 0, 0, 255}

	// Identical (must be ignored by output listing, counted in summary)
	writePNG(t, filepath.Join(before, "same.png"), 10, 10, black, nil)
	writePNG(t, filepath.Join(after, "same.png"), 10, 10, black, nil)

	// Single-pixel change (must NOT be hidden by any threshold)
	writePNG(t, filepath.Join(before, "tiny.png"), 100, 100, black, nil)
	writePNG(t, filepath.Join(after, "tiny.png"), 100, 100, black, func(img *image.RGBA) {
		img.SetRGBA(0, 0, color.RGBA{1, 0, 0, 255})
	})

	// Resized
	writePNG(t, filepath.Join(before, "size.png"), 10, 10, black, nil)
	writePNG(t, filepath.Join(after, "size.png"), 12, 10, black, nil)

	// Added & removed
	writePNG(t, filepath.Join(after, "new.png"), 10, 10, black, nil)
	writePNG(t, filepath.Join(before, "gone.png"), 10, 10, black, nil)

	// Non-PNG metadata must be ignored
	if err := os.WriteFile(filepath.Join(before, "manifest.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{"--", "--dir", tmp, "before", "after"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr: %s", code, errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"CHANGED  tiny.png  (1/10000 px, 0.0100%, bbox 0,0..1,1)",
		"RESIZED  size.png  (10x10 -> 12x10)",
		"ADDED    new.png  (missing in before)",
		"REMOVED  gone.png  (missing in after)",
		"shots-diff: 1 changed, 1 resized, 1 added, 1 removed, 1 unchanged",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in output:\n%s", want, got)
		}
	}
	if strings.Contains(got, "same.png") || strings.Contains(got, "manifest.json") {
		t.Errorf("unexpected unchanged/non-PNG file in output:\n%s", got)
	}

	// --strict-pairs fails when pairs are missing on either side
	out.Reset()
	errOut.Reset()
	code = run([]string{"--dir", tmp, "--strict-pairs", "before", "after"}, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected exit 1 with --strict-pairs, got %d", code)
	}
}

func TestShotsDiffRejectsEmptyAndMissingDirs(t *testing.T) {
	tmp := t.TempDir()
	emptyA := filepath.Join(tmp, "a")
	emptyB := filepath.Join(tmp, "b")
	if err := os.MkdirAll(emptyA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(emptyB, 0o755); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := run([]string{"--dir", tmp, "a", "b"}, &out, &errOut); code == 0 {
		t.Fatalf("expected failure on empty comparison")
	}
	if !strings.Contains(errOut.String(), "no PNG files") {
		t.Fatalf("unexpected error: %s", errOut.String())
	}

	errOut.Reset()
	if code := run([]string{"--dir", tmp, "../a", "b"}, &out, &errOut); code == 0 {
		t.Fatalf("expected failure on path traversal label")
	}
}
