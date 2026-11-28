package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinkAndSessionLifecycle(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	if ok, err := Pending(dir); err != nil || ok {
		t.Fatalf("fresh dir pending = %v, %v", ok, err)
	}
	if _, _, err := OpenLink(dir, "x", now); !errors.Is(err, ErrNotPending) {
		t.Fatalf("open without file = %v, want ErrNotPending", err)
	}

	link, exp, err := IssueLink(dir, "http://localhost:8080", now)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Pending(dir); !ok {
		t.Fatal("not pending after IssueLink")
	}
	if !exp.Equal(now.Add(LinkTTL)) {
		t.Fatalf("link expiry = %v", exp)
	}
	if st, _ := Current(dir, now); !st.LinkValid || st.SessionValid || st.PublicURL != "http://localhost:8080" {
		t.Fatalf("status after issue = %+v", st)
	}

	// Wrong, malformed and expired links fail without consuming the real one.
	for name, c := range map[string]struct {
		token string
		at    time.Time
		want  error
	}{
		"wrong":     {strings.Repeat("A", 43), now, ErrInvalidToken},
		"malformed": {"short", now, ErrInvalidToken},
		"expired":   {link, exp, ErrExpiredToken},
	} {
		if _, _, err := OpenLink(dir, c.token, c.at); !errors.Is(err, c.want) {
			t.Errorf("%s: OpenLink = %v, want %v", name, err, c.want)
		}
	}

	session, sexp, err := OpenLink(dir, link, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !sexp.Equal(now.Add(time.Minute + SessionTTL)) {
		t.Fatalf("session expiry = %v", sexp)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, Filename))
	if strings.Contains(string(raw), session) || strings.Contains(string(raw), link) {
		t.Fatal("setup file stores a raw token")
	}
	// The link works once.
	if _, _, err := OpenLink(dir, link, now.Add(time.Minute)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("second OpenLink = %v, want ErrInvalidToken", err)
	}
	if err := VerifySession(dir, link, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("link accepted as session: %v", err)
	}
	if err := VerifySession(dir, session, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("session = %v", err)
	}
	if err := VerifySession(dir, session, sexp); !errors.Is(err, ErrExpiredToken) {
		t.Fatalf("expired session = %v", err)
	}

	// A new link (CLI `setup link`) ends the open session.
	if _, _, err := IssueLink(dir, "http://localhost:8080", now); err != nil {
		t.Fatal(err)
	}
	if err := VerifySession(dir, session, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session after reissue = %v", err)
	}

	if err := Finish(dir); err != nil {
		t.Fatal(err)
	}
	if err := VerifySession(dir, session, now); !errors.Is(err, ErrNotPending) {
		t.Fatalf("verify after Finish = %v", err)
	}
	if err := Finish(dir); err != nil {
		t.Fatalf("second Finish = %v", err)
	}
}
