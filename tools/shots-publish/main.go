// Command shots-publish publishes ONLY explicitly selected, reviewed
// before/after PNGs from .design/shots/ to an unmerged screenshots/<topic>
// branch via git plumbing (no checkout, no dirtying the worktree, no
// manifest.json). Each publish replaces the whole before/ and after/ tree on
// the branch tip while parenting on the previous commit (fast-forward push);
// earlier commit SHAs remain immutable so previously embedded URLs keep working.
//
//	vp run shots:publish my-topic --files home-dark-desktop,results-dark-desktop
//	vp run shots:publish my-topic --files home-dark-desktop --push
//
// Default is a dry run that lists the exact files and destination branch.
// Immutable GitHub Markdown URLs are printed only after a successful --push.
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
	"regexp"
	"slices"
	"strings"
)

const defaultShotsDir = ".design/shots"

var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

type fileItem struct {
	rel  string // e.g. "before/home-dark-desktop.png"
	name string // e.g. "home-dark-desktop.png"
	path string // absolute or repo-relative disk path
	size int64
}

type config struct {
	topic     string
	files     []string
	shotsDir  string
	before    string
	after     string
	remote    string
	push      bool
	afterOnly bool
}

func main() {
	code := run(os.Args[1:], ".", os.Stdout, os.Stderr)
	if code != 0 {
		os.Exit(code)
	}
}

func run(args []string, repoDir string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("shots-publish", flag.ContinueOnError)
	fs.SetOutput(stderr)
	filesFlag := fs.String("files", "", "comma-separated reviewed PNG basenames to publish (required)")
	shotsDir := fs.String("dir", defaultShotsDir, "directory holding labelled screenshot folders")
	before := fs.String("before", "before", "label for before screenshots")
	after := fs.String("after", "after", "label for after screenshots")
	remote := fs.String("remote", "origin", "git remote to push screenshots/<topic> to")
	push := fs.Bool("push", false, "actually create and push the commit (default is dry run)")
	afterOnly := fs.Bool("after-only", false, "allow publishing after/ images only (for brand-new screens)")

	// Go's flag package stops parsing at the first positional argument, so allow
	// `<topic> --files ...` as well as `--files ... <topic>`.
	topic, flagArgs := extractTopic(args)
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if topic == "" && fs.NArg() == 1 {
		topic = fs.Arg(0)
	} else if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "Usage: vp run shots:publish <topic> --files name1,name2 [--push] [--after-only]")
		return 2
	}
	if topic == "" || strings.TrimSpace(*filesFlag) == "" {
		fmt.Fprintln(stderr, "Usage: vp run shots:publish <topic> --files name1,name2 [--push] [--after-only]")
		return 2
	}

	files, err := parseFileList(*filesFlag)
	if err != nil {
		fmt.Fprintln(stderr, "shots-publish:", err)
		return 2
	}
	cfg := config{
		topic:     topic,
		files:     files,
		shotsDir:  *shotsDir,
		before:    *before,
		after:     *after,
		remote:    *remote,
		push:      *push,
		afterOnly: *afterOnly,
	}
	if err := publish(repoDir, cfg, stdout); err != nil {
		fmt.Fprintln(stderr, "shots-publish:", err)
		return 1
	}
	return 0
}

func extractTopic(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

func parseFileList(raw string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		if strings.ContainsAny(name, `/\`) || name == "." || name == ".." || strings.Contains(name, "..") {
			return nil, fmt.Errorf("invalid file name %q (must be a plain basename inside the shot folder)", name)
		}
		if strings.EqualFold(name, "manifest.json") {
			return nil, errors.New("manifest.json must never be published to the screenshots branch")
		}
		if !strings.HasSuffix(strings.ToLower(name), ".png") {
			name += ".png"
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("--files must list at least one PNG basename")
	}
	slices.Sort(out)
	return out, nil
}

func validateLabel(label string) error {
	if label == "" || label == "." || label == ".." || strings.ContainsAny(label, `/\`) {
		return fmt.Errorf("invalid label %q", label)
	}
	return nil
}

func publish(repoDir string, cfg config, out io.Writer) error {
	if err := validateLabel(cfg.before); err != nil {
		return err
	}
	if err := validateLabel(cfg.after); err != nil {
		return err
	}
	branch := "screenshots/" + cfg.topic
	if _, err := git(repoDir, nil, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid topic %q (must form valid branch %q)", cfg.topic, branch)
	}

	var beforeItems, afterItems []fileItem
	for _, name := range cfg.files {
		if !cfg.afterOnly {
			bi, err := checkPNG(filepath.Join(repoDir, cfg.shotsDir, cfg.before, name), "before/"+name, name)
			if err != nil {
				return fmt.Errorf("missing/invalid before image: %w", err)
			}
			beforeItems = append(beforeItems, bi)
		}
		ai, err := checkPNG(filepath.Join(repoDir, cfg.shotsDir, cfg.after, name), "after/"+name, name)
		if err != nil {
			return fmt.Errorf("missing/invalid after image: %w", err)
		}
		afterItems = append(afterItems, ai)
	}

	remoteURL, err := git(repoDir, nil, "remote", "get-url", cfg.remote)
	if err != nil {
		return fmt.Errorf("resolve remote %q: %w", cfg.remote, err)
	}
	remoteURL = strings.TrimSpace(remoteURL)
	repoBase := githubRepoBase(remoteURL)

	if !cfg.push {
		fmt.Fprintf(out, "shots-publish: dry run -> %s %s\n", cfg.remote, branch)
		for _, it := range append(slices.Clone(beforeItems), afterItems...) {
			fmt.Fprintf(out, "  %s (%d bytes)\n", it.rel, it.size)
		}
		fmt.Fprintf(out, "shots-publish: %d files selected; re-run with --push to publish\n", len(beforeItems)+len(afterItems))
		return nil
	}

	// Check if branch already exists on remote so updates are ordinary
	// fast-forward pushes parented on the existing tip.
	refName := "refs/heads/" + branch
	lsOut, err := git(repoDir, nil, "ls-remote", "--heads", cfg.remote, refName)
	if err != nil {
		return fmt.Errorf("check remote branch %s: %w", branch, err)
	}
	parent := ""
	if fields := strings.Fields(lsOut); len(fields) >= 1 {
		remoteSHA := fields[0]
		if _, err := git(repoDir, nil, "fetch", "--no-tags", cfg.remote, refName); err != nil {
			return fmt.Errorf("fetch existing %s: %w", branch, err)
		}
		parent = remoteSHA
	}

	var rootEntries []string
	if len(beforeItems) > 0 {
		tree, err := buildSubtree(repoDir, beforeItems)
		if err != nil {
			return err
		}
		rootEntries = append(rootEntries, fmt.Sprintf("040000 tree %s\tbefore", tree))
	}
	afterTree, err := buildSubtree(repoDir, afterItems)
	if err != nil {
		return err
	}
	rootEntries = append(rootEntries, fmt.Sprintf("040000 tree %s\tafter", afterTree))
	rootTree, err := git(repoDir, []byte(strings.Join(rootEntries, "\n")+"\n"), "mktree")
	if err != nil {
		return err
	}
	rootTree = strings.TrimSpace(rootTree)

	commitSHA := ""
	if parent != "" {
		parentTree, err := git(repoDir, nil, "rev-parse", parent+"^{tree}")
		if err != nil {
			return err
		}
		if strings.TrimSpace(parentTree) == rootTree {
			commitSHA = parent
		}
	}
	if commitSHA == "" {
		commitArgs := []string{"commit-tree", rootTree, "-m", fmt.Sprintf("chore(screenshots): %s", cfg.topic)}
		if parent != "" {
			commitArgs = append(commitArgs, "-p", parent)
		}
		sha, err := git(repoDir, nil, commitArgs...)
		if err != nil {
			return err
		}
		commitSHA = strings.TrimSpace(sha)
		if _, err := git(repoDir, nil, "push", cfg.remote, commitSHA+":"+refName); err != nil {
			return fmt.Errorf("push %s: %w", branch, err)
		}
	}

	fmt.Fprintf(out, "shots-publish: published %d files to %s (%s)\n\n", len(beforeItems)+len(afterItems), branch, commitSHA)
	printMarkdown(out, repoBase, commitSHA, cfg.files, !cfg.afterOnly)
	return nil
}

func checkPNG(path, rel, name string) (fileItem, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return fileItem{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fileItem{}, fmt.Errorf("symlink not allowed: %s", path)
	}
	if !info.Mode().IsRegular() {
		return fileItem{}, fmt.Errorf("not a regular file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return fileItem{}, err
	}
	defer f.Close()
	hdr := make([]byte, len(pngMagic))
	if _, err := io.ReadFull(f, hdr); err != nil {
		return fileItem{}, fmt.Errorf("cannot read PNG header from %s: %w", path, err)
	}
	if !bytes.Equal(hdr, pngMagic) {
		return fileItem{}, fmt.Errorf("not a valid PNG file: %s", path)
	}
	return fileItem{rel: rel, name: name, path: path, size: info.Size()}, nil
}

func buildSubtree(repoDir string, items []fileItem) (string, error) {
	var lines []string
	for _, it := range items {
		data, err := os.ReadFile(it.path)
		if err != nil {
			return "", err
		}
		sha, err := git(repoDir, data, "hash-object", "-w", "--no-filters", "--stdin")
		if err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("100644 blob %s\t%s", strings.TrimSpace(sha), it.name))
	}
	tree, err := git(repoDir, []byte(strings.Join(lines, "\n")+"\n"), "mktree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(tree), nil
}

func printMarkdown(out io.Writer, repoBase, sha string, files []string, hasBefore bool) {
	rawURL := func(side, name string) string {
		if repoBase != "" {
			return fmt.Sprintf("%s/blob/%s/%s/%s?raw=true", repoBase, sha, side, name)
		}
		return fmt.Sprintf("%s/%s", side, name)
	}
	if hasBefore {
		fmt.Fprintln(out, "| View | Before | After |")
		fmt.Fprintln(out, "| --- | --- | --- |")
		for _, name := range files {
			fmt.Fprintf(out, "| `%s` | ![before %s](%s) | ![after %s](%s) |\n",
				name, name, rawURL("before", name), name, rawURL("after", name))
		}
		return
	}
	fmt.Fprintln(out, "| View | After |")
	fmt.Fprintln(out, "| --- | --- |")
	for _, name := range files {
		fmt.Fprintf(out, "| `%s` | ![after %s](%s) |\n", name, name, rawURL("after", name))
	}
}

var sshRemoteRe = regexp.MustCompile(`^(?:ssh://)?git@github\.com[:/]([^/]+)/([^/]+?)(?:\.git)?$`)
var httpsRemoteRe = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+?)(?:\.git)?$`)

func githubRepoBase(remoteURL string) string {
	if m := httpsRemoteRe.FindStringSubmatch(remoteURL); m != nil {
		return "https://github.com/" + m[1] + "/" + m[2]
	}
	if m := sshRemoteRe.FindStringSubmatch(remoteURL); m != nil {
		return "https://github.com/" + m[1] + "/" + m[2]
	}
	return ""
}

func git(repoDir string, stdin []byte, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repoDir
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
