package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

func TestCLIAccountsAndManagementEndToEnd(t *testing.T) {
	master := "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"
	dir := t.TempDir()
	ctx := context.Background()

	// Initialize key-mode store first (as the server would).
	st, boot, err := store.OpenKeyMode(ctx, store.KeyModeOptions{DataDir: dir, SecretKey: master})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	t.Setenv("ZE_AUTH", string(config.AuthKey))
	t.Setenv("ZE_PUBLIC_URL", "https://search.example")
	t.Setenv("ZE_DATA_DIR", dir)
	t.Setenv("ZE_SECRET_KEY", master)

	// 1. accounts list shows non-secret handle only.
	var out, errBuf bytes.Buffer
	if code := runCLI([]string{"accounts", "list"}, &out, &errBuf); code != 0 {
		t.Fatalf("accounts list failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), boot.OwnerProfileID) || strings.Contains(out.String(), boot.OwnerClaimToken) {
		t.Fatalf("unexpected accounts list output: %s", out.String())
	}

	// 2. accounts invite prints fragment link.
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"accounts", "invite"}, &out, &errBuf); code != 0 {
		t.Fatalf("accounts invite failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "https://search.example/invite#t=") {
		t.Fatalf("unexpected invite output: %s", out.String())
	}

	// 3. accounts recover revokes active session while server store is open!
	res, err := st.RedeemClaim(ctx, secrets.ClaimKindOwner, boot.OwnerClaimToken)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"accounts", "recover", boot.OwnerProfileID}, &out, &errBuf); code != 0 {
		t.Fatalf("accounts recover failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "https://search.example/recover#t=") {
		t.Fatalf("unexpected recover output: %s", out.String())
	}
	// Session is revoked immediately without restart!
	if _, err := st.ValidateProfileSession(ctx, res.SessionToken); err == nil {
		t.Fatal("session should be revoked immediately after CLI recover")
	}

	// 4. management take-key works once, then fails; rotate-key works.
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"management", "take-key"}, &out, &errBuf); code != 0 {
		t.Fatalf("management take-key failed (%d): %s", code, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	picked := strings.TrimSpace(lines[len(lines)-1])
	if !secrets.ValidBearerKey(picked) {
		t.Fatalf("picked key invalid: %q", picked)
	}
	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"management", "take-key"}, &out, &errBuf); code == 0 {
		t.Fatal("second management take-key should fail")
	}

	out.Reset()
	errBuf.Reset()
	if code := runCLI([]string{"management", "rotate-key"}, &out, &errBuf); code != 0 {
		t.Fatalf("management rotate-key failed (%d): %s", code, errBuf.String())
	}
	lines = strings.Split(strings.TrimSpace(out.String()), "\n")
	rotated := strings.TrimSpace(lines[len(lines)-1])
	if !secrets.ValidBearerKey(rotated) || rotated == picked {
		t.Fatalf("rotated key invalid: %q", rotated)
	}
	if err := st.AuthenticateManagementKey(ctx, rotated); err != nil {
		t.Fatalf("rotated management key should work immediately: %v", err)
	}
	if err := st.AuthenticateManagementKey(ctx, picked); err == nil {
		t.Fatal("old management key should be revoked immediately")
	}

	// 5. Bootstrap stdout output never includes management key or permanent keys.
	var bootOut bytes.Buffer
	cfg, _ := config.Load()
	printBootstrapHandoff(&bootOut, cfg, boot)
	if !strings.Contains(bootOut.String(), "https://search.example/claim#t="+boot.OwnerClaimToken) {
		t.Fatalf("bootstrap output missing claim link: %s", bootOut.String())
	}
	if strings.Contains(bootOut.String(), picked) || strings.Contains(bootOut.String(), master) {
		t.Fatalf("bootstrap output leaked management or master key: %s", bootOut.String())
	}
}
