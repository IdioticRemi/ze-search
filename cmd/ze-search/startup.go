package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/setup"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// startPlan is how this process starts, decided before any store is opened.
type startPlan struct {
	cfg *config.Config
	// setup is set while first-run setup is pending.
	setup bool
	// chooseAuth: setup is pending and the auth mode is still undecided, so
	// only the setup-only server runs (no database yet).
	chooseAuth bool
	// authFromEnv: ZE_AUTH chose the mode.
	authFromEnv bool
	// setupCompleted: this database finished first-run setup, so it is the
	// only source of providers (ZE_SEARXNG_URL no longer seeds one).
	setupCompleted bool
	// link is a newly issued setup link token to print (empty otherwise).
	link    string
	linkExp time.Time
}

// planStart resolves the auth mode and whether first-run setup runs.
//
//   - A fresh data directory starts setup (unless ZE_SKIP_SETUP=1) by writing
//     the setup file before any database exists.
//   - Setup stays pending while that file exists and the database has no
//     completion marker; a stray file next to a completed database is removed.
//   - ZE_AUTH wins when set; otherwise the stored mode is used; otherwise a
//     pending setup asks for it; otherwise today's "ZE_AUTH must be set" error.
func planStart(ctx context.Context, base *config.Config, now time.Time) (startPlan, error) {
	plan := startPlan{cfg: base, authFromEnv: base.Auth != ""}
	dir := base.DataDir
	if err := store.PrepareDataDir(dir); err != nil {
		return plan, err
	}
	fresh := store.DataDirFresh(dir)
	pending, err := setup.Pending(dir)
	if err != nil {
		return plan, err
	}
	if fresh && !pending && !base.SkipSetup {
		if plan.link, plan.linkExp, err = setup.IssueLink(dir, base.PublicURL.String(), now); err != nil {
			return plan, fmt.Errorf("start first-run setup: %w", err)
		}
		pending = true
	}
	state, err := store.ReadDirState(ctx, dir)
	if err != nil {
		return plan, err
	}
	if pending && state.SetupCompleted {
		if err := setup.Finish(dir); err != nil {
			slog.Warn("remove leftover setup file", "err", err)
		}
		pending = false
	}
	plan.setup = pending
	plan.setupCompleted = state.SetupCompleted

	if base.Auth == "" {
		switch {
		case state.AuthMode != "":
			cfg, err := config.ForAuth(config.AuthMode(state.AuthMode))
			if err != nil {
				return plan, fmt.Errorf("auth mode %q stored in the data directory: %w", state.AuthMode, err)
			}
			plan.cfg = cfg
		case pending:
			plan.chooseAuth = true
		default:
			return plan, config.ErrAuthUnset
		}
	} else if pending && state.AuthMode != "" && state.AuthMode != string(base.Auth) {
		return plan, fmt.Errorf("first-run setup started with ZE_AUTH=%s; set ZE_AUTH=%s (or unset it) to finish setup, or start over with an empty data directory", state.AuthMode, state.AuthMode)
	}

	// The open tab can't follow a moved origin, so print a link at the new one.
	if pending && plan.link == "" {
		st, err := setup.Current(dir, now)
		if err != nil {
			return plan, err
		}
		pub := plan.cfg.PublicURL.String()
		if (!st.LinkValid && !st.SessionValid) || !sameOrigin(st.PublicURL, pub) {
			if plan.link, plan.linkExp, err = setup.IssueLink(dir, pub, now); err != nil {
				return plan, err
			}
		}
	}
	return plan, nil
}

// printSetupNotice writes the setup link (or a reminder) to stdout, never to
// slog, like the owner claim link.
func printSetupNotice(w io.Writer, plan startPlan) {
	if !plan.setup {
		return
	}
	fmt.Fprintln(w, "")
	if plan.link == "" {
		fmt.Fprintln(w, "ze-search setup is still in progress. Continue in the browser tab you opened the setup link in.")
		fmt.Fprintln(w, "Lost it? Run `ze-search setup link` for a new one-time link (this ends the old session).")
		fmt.Fprintln(w, "")
		return
	}
	fmt.Fprintln(w, "ze-search needs to be set up. Open this one-time link in your browser")
	fmt.Fprintf(w, "(expires %s; the host must match how you reach this server):\n", plan.linkExp.Local().Format(time.RFC3339))
	fmt.Fprintf(w, "  %s/setup#t=%s\n", strings.TrimRight(plan.cfg.PublicURL.String(), "/"), plan.link)
	fmt.Fprintln(w, "Anyone with this link can configure this server until it's opened or setup finishes.")
	fmt.Fprintln(w, "Lost it? Run `ze-search setup link` for a new one.")
	fmt.Fprintln(w, "")
}

// sameOrigin compares public URLs the way browsers compare origins, so a
// restart that only normalises ZE_PUBLIC_URL (case, default port) keeps the
// setup session.
func sameOrigin(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return a == b
	}
	norm := func(u *url.URL) string {
		scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
		if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
			port = ""
		}
		return scheme + "://" + host + ":" + port + strings.TrimRight(u.Path, "/")
	}
	return norm(ua) == norm(ub)
}
