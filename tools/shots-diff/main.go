// Command shots-diff compares two screenshot directories created by
// `vp run shots <label>` pixel-by-pixel using Go's stdlib image/png decoder.
//
//	vp run shots:diff before after
//	go run ./tools/shots-diff [--dir .design/shots] [--strict-pairs] <before> <after>
//
// Only non-identical files (changed, resized, added, removed) are listed so
// agents never waste tokens opening unchanged screenshots.
package main

import (
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const defaultShotsDir = ".design/shots"

type status string

const (
	statusUnchanged status = "unchanged"
	statusChanged   status = "changed"
	statusResized   status = "resized"
	statusAdded     status = "added"
	statusRemoved   status = "removed"
)

type entry struct {
	name       string
	status     status
	beforeSize image.Point
	afterSize  image.Point
	diffPixels int64
	total      int64
	diffBounds image.Rectangle
}

type report struct {
	entries   []entry
	changed   int
	resized   int
	added     int
	removed   int
	unchanged int
}

func main() {
	code := run(os.Args[1:], os.Stdout, os.Stderr)
	if code != 0 {
		os.Exit(code)
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	// vp run may forward a literal `--` before user flags/args; strip a leading one.
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("shots-diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	baseDir := fs.String("dir", defaultShotsDir, "directory holding labelled screenshot folders")
	strictPairs := fs.Bool("strict-pairs", false, "exit non-zero if any PNG exists on only one side")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) != 2 {
		fmt.Fprintln(stderr, "Usage: vp run shots:diff [--strict-pairs] <before> <after>")
		return 2
	}
	beforeLabel, afterLabel := rest[0], rest[1]
	if err := validateLabel(beforeLabel); err != nil {
		fmt.Fprintln(stderr, "shots-diff:", err)
		return 2
	}
	if err := validateLabel(afterLabel); err != nil {
		fmt.Fprintln(stderr, "shots-diff:", err)
		return 2
	}

	rep, err := compareDirs(filepath.Join(*baseDir, beforeLabel), filepath.Join(*baseDir, afterLabel))
	if err != nil {
		fmt.Fprintln(stderr, "shots-diff:", err)
		return 1
	}

	for _, e := range rep.entries {
		switch e.status {
		case statusChanged:
			pct := 0.0
			if e.total > 0 {
				pct = float64(e.diffPixels) * 100 / float64(e.total)
			}
			b := e.diffBounds
			fmt.Fprintf(stdout, "CHANGED  %s  (%d/%d px, %.4f%%, bbox %d,%d..%d,%d)\n", e.name, e.diffPixels, e.total, pct, b.Min.X, b.Min.Y, b.Max.X, b.Max.Y)
		case statusResized:
			fmt.Fprintf(stdout, "RESIZED  %s  (%dx%d -> %dx%d)\n", e.name, e.beforeSize.X, e.beforeSize.Y, e.afterSize.X, e.afterSize.Y)
		case statusAdded:
			fmt.Fprintf(stdout, "ADDED    %s  (missing in %s)\n", e.name, beforeLabel)
		case statusRemoved:
			fmt.Fprintf(stdout, "REMOVED  %s  (missing in %s)\n", e.name, afterLabel)
		}
	}
	fmt.Fprintf(stdout, "shots-diff: %d changed, %d resized, %d added, %d removed, %d unchanged\n",
		rep.changed, rep.resized, rep.added, rep.removed, rep.unchanged)

	if *strictPairs && (rep.added > 0 || rep.removed > 0) {
		return 1
	}
	return 0
}

func validateLabel(label string) error {
	if label == "" || label == "." || label == ".." || strings.ContainsAny(label, `/\`) {
		return fmt.Errorf("invalid label %q", label)
	}
	return nil
}

func compareDirs(beforeDir, afterDir string) (report, error) {
	beforeFiles, err := listPNGs(beforeDir)
	if err != nil {
		return report{}, fmt.Errorf("before dir %s: %w", beforeDir, err)
	}
	afterFiles, err := listPNGs(afterDir)
	if err != nil {
		return report{}, fmt.Errorf("after dir %s: %w", afterDir, err)
	}
	if len(beforeFiles) == 0 && len(afterFiles) == 0 {
		return report{}, errors.New("no PNG files found in either directory")
	}

	seen := map[string]bool{}
	var names []string
	for n := range beforeFiles {
		seen[n] = true
		names = append(names, n)
	}
	for n := range afterFiles {
		if !seen[n] {
			names = append(names, n)
		}
	}
	slices.Sort(names)

	var rep report
	for _, name := range names {
		_, inBefore := beforeFiles[name]
		_, inAfter := afterFiles[name]
		switch {
		case !inBefore:
			rep.entries = append(rep.entries, entry{name: name, status: statusAdded})
			rep.added++
		case !inAfter:
			rep.entries = append(rep.entries, entry{name: name, status: statusRemoved})
			rep.removed++
		default:
			e, err := comparePNG(name, filepath.Join(beforeDir, name), filepath.Join(afterDir, name))
			if err != nil {
				return report{}, err
			}
			rep.entries = append(rep.entries, e)
			switch e.status {
			case statusChanged:
				rep.changed++
			case statusResized:
				rep.resized++
			case statusUnchanged:
				rep.unchanged++
			}
		}
	}
	return rep, nil
}

func listPNGs(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			out[e.Name()] = true
		}
	}
	return out, nil
}

func comparePNG(name, beforePath, afterPath string) (entry, error) {
	bImg, err := decodePNG(beforePath)
	if err != nil {
		return entry{}, fmt.Errorf("%s (before): %w", name, err)
	}
	aImg, err := decodePNG(afterPath)
	if err != nil {
		return entry{}, fmt.Errorf("%s (after): %w", name, err)
	}
	bSize := bImg.Bounds().Size()
	aSize := aImg.Bounds().Size()
	if bSize != aSize {
		return entry{
			name:       name,
			status:     statusResized,
			beforeSize: bSize,
			afterSize:  aSize,
		}, nil
	}
	var diff int64
	minX, minY, maxX, maxY := bSize.X, bSize.Y, -1, -1
	bMin, aMin := bImg.Bounds().Min, aImg.Bounds().Min
	for y := range bSize.Y {
		for x := range bSize.X {
			br, bg, bb, ba := bImg.At(bMin.X+x, bMin.Y+y).RGBA()
			ar, ag, ab, aa := aImg.At(aMin.X+x, aMin.Y+y).RGBA()
			if br != ar || bg != ag || bb != ab || ba != aa {
				diff++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	total := int64(bSize.X) * int64(bSize.Y)
	st := statusUnchanged
	var bounds image.Rectangle
	if diff > 0 {
		st = statusChanged
		bounds = image.Rect(minX, minY, maxX+1, maxY+1)
	}
	return entry{
		name:       name,
		status:     st,
		beforeSize: bSize,
		afterSize:  aSize,
		diffPixels: diff,
		total:      total,
		diffBounds: bounds,
	}, nil
}

func decodePNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, format, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	if format != "png" {
		return nil, fmt.Errorf("expected png, got %s", format)
	}
	return img, nil
}
