package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/setup"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// runCLI executes shell-free container operator commands (accounts / management)
// against an already-initialized ZE_AUTH=key store. It prints requested handoff
// output only to stdout and never triggers a migration or server start.
func runCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		printCLIUsage(stderr)
		return 2
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if args[0] == "setup" {
		return runSetupCLI(ctx, cfg, args[1:], stdout, stderr)
	}
	if cfg.Auth == "" {
		// Installs set up in the browser store their auth mode.
		state, err := store.ReadDirState(ctx, cfg.DataDir)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if state.AuthMode == string(config.AuthKey) {
			if cfg, err = config.ForAuth(config.AuthKey); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
		}
	}
	if cfg.Auth != config.AuthKey {
		fmt.Fprintf(stderr, "error: CLI account and management commands require ZE_AUTH=key\n")
		return 1
	}
	st, _, err := store.OpenKeyMode(ctx, store.KeyModeOptions{
		DataDir:      cfg.DataDir,
		SecretKey:    cfg.SecretKey,
		ExistingOnly: true,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer st.Close()

	base := strings.TrimRight(cfg.PublicURL.String(), "/")
	switch args[0] {
	case "accounts":
		return runAccountsCLI(ctx, st, base, args[1:], stdout, stderr)
	case "management":
		return runManagementCLI(ctx, st, args[1:], stdout, stderr)
	default:
		printCLIUsage(stderr)
		return 2
	}
}

func runAccountsCLI(ctx context.Context, st *store.Store, base string, args []string, stdout, stderr io.Writer) int {
	switch args[0] {
	case "list":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: ze-search accounts list")
			return 2
		}
		list, err := st.ListProfiles(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "(no profiles)")
			return 0
		}
		for _, p := range list {
			fmt.Fprintln(stdout, p.ProfileID)
		}
		return 0

	case "invite":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: ze-search accounts invite")
			return 2
		}
		token, exp, err := st.CreateInvite(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "One-use member invitation (expires %s):\n%s/invite#t=%s\n", exp.Format(time.RFC3339), base, token)
		return 0

	case "recover":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			fmt.Fprintln(stderr, "usage: ze-search accounts recover <profile-id>")
			return 2
		}
		pid := strings.TrimSpace(args[1])
		token, exp, err := st.RecoverProfile(ctx, pid)
		if errors.Is(err, store.ErrNotFound) {
			fmt.Fprintf(stderr, "error: profile %q not found\n", pid)
			return 1
		}
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Previous key and sessions for %s have been revoked.\n", pid)
		fmt.Fprintf(stdout, "One-use recovery link (expires %s):\n%s/recover#t=%s\n", exp.Format(time.RFC3339), base, token)
		return 0

	default:
		printCLIUsage(stderr)
		return 2
	}
}

func runManagementCLI(ctx context.Context, st *store.Store, args []string, stdout, stderr io.Writer) int {
	switch args[0] {
	case "take-key":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: ze-search management take-key")
			return 2
		}
		key, err := st.TakeManagementKey(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "Installation management key (shown once; store it separately from daily search keys):")
		fmt.Fprintln(stdout, key)
		return 0

	case "rotate-key":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: ze-search management rotate-key")
			return 2
		}
		key, err := st.RotateManagementKey(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "Previous management key and sessions have been revoked.")
		fmt.Fprintln(stdout, "New installation management key (shown once):")
		fmt.Fprintln(stdout, key)
		return 0

	default:
		printCLIUsage(stderr)
		return 2
	}
}

// runSetupCLI handles `setup link`: a new one-time setup link while first-run
// setup is in progress. It never starts setup on an existing install.
func runSetupCLI(ctx context.Context, cfg *config.Config, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "link" {
		fmt.Fprintln(stderr, "usage: ze-search setup link")
		return 2
	}
	pending, err := setup.Pending(cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	state, err := store.ReadDirState(ctx, cfg.DataDir)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if !pending || state.SetupCompleted {
		if store.DataDirFresh(cfg.DataDir) && !pending {
			fmt.Fprintln(stderr, "error: setup hasn't started; start the server first")
		} else {
			fmt.Fprintln(stderr, "error: setup is already complete; change settings in Settings or /manage")
		}
		return 1
	}
	pub := cfg.PublicURL
	if cfg.Auth == "" && state.AuthMode != "" {
		if c, err := config.ForAuth(config.AuthMode(state.AuthMode)); err == nil {
			pub = c.PublicURL
		}
	}
	token, exp, err := setup.IssueLink(cfg.DataDir, pub.String(), time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "One-time setup link (expires %s; any earlier setup link or session stops working):\n", exp.Local().Format(time.RFC3339))
	fmt.Fprintf(stdout, "%s/setup#t=%s\n", strings.TrimRight(pub.String(), "/"), token)
	return 0
}

func printCLIUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: ze-search [healthcheck|version|accounts <list|invite|recover <profile-id>>|management <take-key|rotate-key>|setup link]")
	fmt.Fprintln(w, "(configuration is read from ZE_* environment variables)")
}

// printBootstrapHandoff writes the explicitly requested one-time owner claim
// notice to stdout (never slog/stderr) after first key-mode initialization.
// It never prints the management key or any permanent credential.
func printBootstrapHandoff(w io.Writer, cfg *config.Config, boot *store.BootstrapResult) {
	if boot == nil || !boot.Initialized {
		return
	}
	base := strings.TrimRight(cfg.PublicURL.String(), "/")
	fmt.Fprintln(w, "")
	if boot.MigratedFromLegacy {
		fmt.Fprintln(w, "ze-search upgraded this data directory to ZE_AUTH=key mode.")
	} else {
		fmt.Fprintln(w, "ze-search initialized a new ZE_AUTH=key data directory.")
	}
	fmt.Fprintf(w, "Owner profile ID (non-secret handle for CLI recovery): %s\n", boot.OwnerProfileID)
	if boot.OwnerClaimToken != "" {
		fmt.Fprintf(w, "One-use owner profile claim link (expires %s; grants personal profile access only):\n", boot.OwnerClaimExpiresAt.Format(time.RFC3339))
		fmt.Fprintf(w, "  %s/claim#t=%s\n", base, boot.OwnerClaimToken)
		fmt.Fprintln(w, "Note: anyone who can read container logs before redemption or expiry can claim this personal profile.")
		fmt.Fprintln(w, "If this link expires, run: ze-search accounts recover "+boot.OwnerProfileID)
	} else {
		fmt.Fprintln(w, "Bootstrap log claim suppressed (ZE_SUPPRESS_BOOTSTRAP_CLAIM=1).")
		fmt.Fprintln(w, "Issue a personal claim link in your terminal with: ze-search accounts recover "+boot.OwnerProfileID)
	}
	fmt.Fprintln(w, "Installation management key is stored separately (never printed in startup logs).")
	fmt.Fprintln(w, "Pick it up once in your terminal with: ze-search management take-key")
	fmt.Fprintln(w, "")
}
