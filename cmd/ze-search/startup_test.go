package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/setup"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const testMaster = "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"

func loadBase(t *testing.T, dir string, env map[string]string) *config.Config {
	t.Helper()
	t.Setenv("ZE_DATA_DIR", dir)
	for _, k := range []string{"ZE_AUTH", "ZE_PUBLIC_URL", "ZE_SECRET_KEY", "ZE_SKIP_SETUP", "ZE_LISTEN", "ZE_ALLOW_INSECURE_HTTP", "ZE_SEARXNG_URL"} {
		t.Setenv(k, env[k])
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestPlanStart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	keyEnv := map[string]string{"ZE_PUBLIC_URL": "https://search.example", "ZE_SECRET_KEY": testMaster}
	with := func(m map[string]string, kv ...string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			out[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}
	oldNoneDB := func(t *testing.T, dir string) {
		st, err := store.Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
	setupNoneDB := func(t *testing.T, dir string) {
		if _, _, err := setup.IssueLink(dir, "http://localhost:8080", now); err != nil {
			t.Fatal(err)
		}
		if err := recordAuthMode(ctx, dir, config.AuthNone); err != nil {
			t.Fatal(err)
		}
	}
	keyDB := func(t *testing.T, dir string) {
		st, _, err := store.OpenKeyMode(ctx, store.KeyModeOptions{DataDir: dir, SecretKey: testMaster})
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
	}

	cases := []struct {
		name    string
		prepare func(t *testing.T, dir string)
		env     map[string]string
		wantErr string
		check   func(t *testing.T, dir string, p startPlan)
	}{
		{
			name: "fresh without ZE_AUTH asks for the mode",
			check: func(t *testing.T, dir string, p startPlan) {
				if !p.setup || !p.chooseAuth || p.link == "" || p.authFromEnv {
					t.Fatalf("plan = %+v", p)
				}
			},
		},
		{
			name: "fresh with ZE_AUTH skips the auth step",
			env:  map[string]string{"ZE_AUTH": "none"},
			check: func(t *testing.T, dir string, p startPlan) {
				if !p.setup || p.chooseAuth || p.link == "" || !p.authFromEnv || p.cfg.Auth != config.AuthNone {
					t.Fatalf("plan = %+v", p)
				}
			},
		},
		{
			name: "ZE_SKIP_SETUP keeps the old first start",
			env:  map[string]string{"ZE_AUTH": "none", "ZE_SKIP_SETUP": "1"},
			check: func(t *testing.T, dir string, p startPlan) {
				if p.setup || p.link != "" {
					t.Fatalf("plan = %+v", p)
				}
				if ok, _ := setup.Pending(dir); ok {
					t.Fatal("setup file written")
				}
			},
		},
		{name: "ZE_SKIP_SETUP still needs ZE_AUTH", env: map[string]string{"ZE_SKIP_SETUP": "1"}, wantErr: "ZE_AUTH must be set"},
		{name: "existing install without ZE_AUTH keeps today's error", prepare: oldNoneDB, wantErr: "ZE_AUTH must be set"},
		{
			name:    "existing install never enters setup",
			prepare: oldNoneDB,
			env:     map[string]string{"ZE_AUTH": "none"},
			check: func(t *testing.T, dir string, p startPlan) {
				if p.setup || p.link != "" {
					t.Fatalf("plan = %+v", p)
				}
				if ok, _ := setup.Pending(dir); ok {
					t.Fatal("setup file written on an existing install")
				}
			},
		},
		{
			name:    "stored none is used when ZE_AUTH is unset",
			prepare: setupNoneDB,
			check: func(t *testing.T, dir string, p startPlan) {
				if !p.setup || p.chooseAuth || p.cfg.Auth != config.AuthNone || p.authFromEnv {
					t.Fatalf("plan = %+v", p)
				}
				if p.link != "" {
					t.Fatal("restart reissued a still-valid link")
				}
			},
		},
		{
			name:    "stored key is used when ZE_AUTH is unset",
			prepare: keyDB,
			env:     keyEnv,
			check: func(t *testing.T, dir string, p startPlan) {
				if p.setup || p.cfg.Auth != config.AuthKey {
					t.Fatalf("plan = %+v", p)
				}
			},
		},
		{name: "stored key without its env fails clearly", prepare: keyDB, wantErr: `auth mode "key" stored in the data directory: ZE_PUBLIC_URL`},
		{name: "env mismatch during setup refuses", prepare: setupNoneDB, env: with(keyEnv, "ZE_AUTH", "key"), wantErr: "first-run setup started with ZE_AUTH=none"},
		{
			name:    "stray setup file next to a completed database is removed",
			prepare: func(t *testing.T, dir string) { setupNoneDB(t, dir); markCompleted(t, dir) },
			check: func(t *testing.T, dir string, p startPlan) {
				// setupCompleted also stops ZE_SEARXNG_URL from re-seeding a skipped provider.
				if p.setup || !p.setupCompleted {
					t.Fatalf("plan = %+v", p)
				}
				if ok, _ := setup.Pending(dir); ok {
					t.Fatal("stray setup file kept")
				}
			},
		},
		{
			name: "moved public URL prints a new link",
			prepare: func(t *testing.T, dir string) {
				setupNoneDB(t, dir)
				tok, _, _ := setup.IssueLink(dir, "http://localhost:8080", now)
				if _, _, err := setup.OpenLink(dir, tok, now); err != nil {
					t.Fatal(err)
				}
			},
			env: map[string]string{"ZE_PUBLIC_URL": "http://192.168.1.5:8080"},
			check: func(t *testing.T, dir string, p startPlan) {
				if p.link == "" {
					t.Fatal("no new link for a new origin")
				}
			},
		},
		{
			name:    "a differently written but equal public URL keeps the link",
			prepare: setupNoneDB,
			env:     map[string]string{"ZE_PUBLIC_URL": "http://LOCALHOST:8080/"},
			check: func(t *testing.T, dir string, p startPlan) {
				if p.link != "" {
					t.Fatal("normalising ZE_PUBLIC_URL reissued the link")
				}
			},
		},
		{
			name: "expired link without a session is replaced",
			prepare: func(t *testing.T, dir string) {
				setupNoneDB(t, dir)
				if _, _, err := setup.IssueLink(dir, "http://localhost:8080", now.Add(-2*setup.LinkTTL)); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, dir string, p startPlan) {
				if p.link == "" {
					t.Fatal("expired link not replaced")
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.prepare != nil {
				c.prepare(t, dir)
			}
			p, err := planStart(ctx, loadBase(t, dir, c.env), now)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, dir, p)
		})
	}
}

func markCompleted(t *testing.T, dir string) {
	t.Helper()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.MarkSetupCompleted(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// Stored key mode must never be opened as none (no silent downgrade).
func TestPlanStartNeverDowngradesKey(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, _, err := store.OpenKeyMode(ctx, store.KeyModeOptions{DataDir: dir, SecretKey: testMaster})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	p, err := planStart(ctx, loadBase(t, dir, map[string]string{"ZE_AUTH": "none"}), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(ctx, p.cfg.DataDir); !errors.Is(err, store.ErrConvertedStore) {
		t.Fatalf("none open of key store = %v, want ErrConvertedStore", err)
	}
}

func TestPrintSetupNotice(t *testing.T) {
	cfg := loadBase(t, t.TempDir(), map[string]string{"ZE_PUBLIC_URL": "https://search.example"})
	var out bytes.Buffer
	printSetupNotice(&out, startPlan{cfg: cfg, setup: true, link: "TOKEN", linkExp: time.Now()})
	if !strings.Contains(out.String(), "https://search.example/setup#t=TOKEN") {
		t.Fatalf("notice = %q", out.String())
	}
	out.Reset()
	printSetupNotice(&out, startPlan{cfg: cfg, setup: true})
	if strings.Contains(out.String(), "#t=") || !strings.Contains(out.String(), "setup link") {
		t.Fatalf("reminder = %q", out.String())
	}
	out.Reset()
	printSetupNotice(&out, startPlan{cfg: cfg})
	if out.Len() != 0 {
		t.Fatalf("printed outside setup: %q", out.String())
	}
}

func TestCLISetupLink(t *testing.T) {
	dir := t.TempDir()
	loadBase(t, dir, nil)
	var out, errBuf bytes.Buffer

	// Never starts setup on a directory that hasn't started it.
	if code := runCLI([]string{"setup", "link"}, &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "hasn't started") {
		t.Fatalf("fresh: code=%d err=%q", code, errBuf.String())
	}
	if ok, _ := setup.Pending(dir); ok {
		t.Fatal("CLI started setup")
	}

	// Pending: a new link replaces the old session.
	old, _, err := setup.IssueLink(dir, "http://localhost:8080", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := setup.OpenLink(dir, old, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"setup", "link"}, &out, &errBuf); code != 0 {
		t.Fatalf("pending: code=%d err=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "http://localhost:8080/setup#t=") {
		t.Fatalf("link output = %q", out.String())
	}
	if err := setup.VerifySession(dir, session, time.Now()); !errors.Is(err, setup.ErrInvalidToken) {
		t.Fatalf("old session after CLI link = %v", err)
	}

	// Completed installs refuse, even with a stray setup file.
	if err := recordAuthMode(context.Background(), dir, config.AuthNone); err != nil {
		t.Fatal(err)
	}
	markCompleted(t, dir)
	errBuf.Reset()
	if code := runCLI([]string{"setup", "link"}, &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "already complete") {
		t.Fatalf("completed: code=%d err=%q", code, errBuf.String())
	}

	// An existing install without a setup file refuses too.
	if err := os.Remove(filepath.Join(dir, setup.Filename)); err != nil {
		t.Fatal(err)
	}
	errBuf.Reset()
	if code := runCLI([]string{"setup", "link"}, &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "already complete") {
		t.Fatalf("existing: code=%d err=%q", code, errBuf.String())
	}
}

// Installs set up in the browser store key mode; the CLI must find it
// without ZE_AUTH.
func TestCLIUsesStoredKeyMode(t *testing.T) {
	dir := t.TempDir()
	st, _, err := store.OpenKeyMode(context.Background(), store.KeyModeOptions{DataDir: dir, SecretKey: testMaster, SuppressBootstrapClaim: true})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	loadBase(t, dir, map[string]string{"ZE_PUBLIC_URL": "https://search.example", "ZE_SECRET_KEY": testMaster})
	var out, errBuf bytes.Buffer
	if code := runCLI([]string{"accounts", "list"}, &out, &errBuf); code != 0 {
		t.Fatalf("accounts list without ZE_AUTH: code=%d err=%q", code, errBuf.String())
	}
}
