// Command migration-check detects SQLite migration version collisions before
// merge: local duplicates, numbers that already exist on the base branch under
// a different filename, and new numbers not strictly after the highest base
// migration.
//
//	vp run check:migrations
//	go run ./tools/migration-check [--base origin/main] [--require-base]
//
// It compares the working tree directly against `git ls-tree <base>` (no
// merge-base needed), so it catches renames (`git mv`), staged, unstaged, and
// untracked files alike, and works offline in shallow checkouts. If the base
// ref itself is unavailable locally, it warns and checks local duplicates only.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const defaultMigrationsDir = "internal/store/migrations"

var migrationFileRe = regexp.MustCompile(`^(\d{5})_[a-z0-9_]+\.sql$`)

type migrationFile struct {
	num  int
	name string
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
	fs := flag.NewFlagSet("migration-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	base := fs.String("base", "origin/main", "base git ref to compare migration numbers against")
	dir := fs.String("dir", defaultMigrationsDir, "migrations directory relative to repo root")
	requireBase := fs.Bool("require-base", false, "fail if the base ref is unavailable locally")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "migration-check: unexpected arguments %q\n", fs.Args())
		return 2
	}

	slashDir := filepath.ToSlash(filepath.Clean(*dir))
	issues, summary, warn := checkMigrations(repoDir, slashDir, *base, *requireBase)
	if warn != "" {
		fmt.Fprintln(stderr, "migration-check:", warn)
	}
	if len(issues) > 0 {
		for _, issue := range issues {
			fmt.Fprintln(stderr, "migration-check:", issue)
		}
		return 1
	}
	fmt.Fprintln(stdout, "migration-check:", summary)
	return 0
}

func checkMigrations(repoDir, dir, base string, requireBase bool) (issues []string, summary, warn string) {
	local, err := readLocalMigrations(filepath.Join(repoDir, filepath.FromSlash(dir)))
	if err != nil {
		return []string{fmt.Sprintf("read %s: %v", dir, err)}, "", ""
	}
	byNum := map[int][]string{}
	for _, m := range local {
		byNum[m.num] = append(byNum[m.num], m.name)
	}
	var dupNums []int
	for num, names := range byNum {
		if len(names) > 1 {
			dupNums = append(dupNums, num)
		}
	}
	slices.Sort(dupNums)
	for _, num := range dupNums {
		slices.Sort(byNum[num])
		issues = append(issues, fmt.Sprintf("duplicate local migration %05d: %s", num, strings.Join(byNum[num], ", ")))
	}

	// Verify base ref exists locally (offline-safe).
	if _, err := git(repoDir, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		msg := fmt.Sprintf("base ref %q not available locally; checked local duplicates only", base)
		if requireBase {
			issues = append(issues, msg)
			return issues, "", ""
		}
		return issues, fmt.Sprintf("ok (local only; %d files)", len(local)), msg
	}

	baseTreeOut, err := git(repoDir, "ls-tree", "--name-only", base, dir+"/")
	if err != nil {
		return append(issues, fmt.Sprintf("list %s on %s: %v", dir, base, err)), "", ""
	}
	baseFiles := parseMigrationPaths(baseTreeOut, dir)
	baseByNum := map[int]string{}
	baseByName := map[string]int{}
	maxBase := 0
	for _, m := range baseFiles {
		baseByNum[m.num] = m.name
		baseByName[m.name] = m.num
		if m.num > maxBase {
			maxBase = m.num
		}
	}

	// Every migration file on disk that is not present on base is treated as
	// locally added. This catches commits, staged/unstaged edits, untracked
	// files, and `git mv` renames uniformly without needing a merge-base.
	var localAdded []migrationFile
	for _, m := range local {
		if _, onBase := baseByName[m.name]; !onBase {
			localAdded = append(localAdded, m)
		}
	}
	slices.SortFunc(localAdded, func(a, b migrationFile) int {
		if a.num != b.num {
			return a.num - b.num
		}
		return strings.Compare(a.name, b.name)
	})

	for _, m := range localAdded {
		if baseName, ok := baseByNum[m.num]; ok && baseName != m.name {
			issues = append(issues, fmt.Sprintf("collision with %s: local %s shares version %05d with %s (renumber above %05d)", base, m.name, m.num, baseName, maxBase))
			continue
		}
		if maxBase > 0 && m.num <= maxBase {
			issues = append(issues, fmt.Sprintf("out-of-order migration: local %s (%05d) is not after latest %s migration %05d (renumber above %05d)", m.name, m.num, base, maxBase, maxBase))
		}
	}

	return issues, fmt.Sprintf("ok (no collisions against %s; %d local added, latest base %05d)", base, len(localAdded), maxBase), ""
}

func readLocalMigrations(dir string) ([]migrationFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []migrationFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if m, ok := parseMigrationName(e.Name()); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func parseMigrationPaths(raw, dir string) []migrationFile {
	var out []migrationFile
	prefix := strings.TrimSuffix(dir, "/") + "/"
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		name := strings.TrimPrefix(line, prefix)
		if strings.Contains(name, "/") {
			continue
		}
		if m, ok := parseMigrationName(name); ok {
			out = append(out, m)
		}
	}
	return out
}

func parseMigrationName(name string) (migrationFile, bool) {
	m := migrationFileRe.FindStringSubmatch(name)
	if m == nil {
		return migrationFile{}, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return migrationFile{}, false
	}
	return migrationFile{num: n, name: name}, true
}

func git(repoDir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repoDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
