// Command ze-search runs the search aggregator: API, SPA, and providers in
// a single binary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/alerts"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/japanese"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	_ "github.com/IdioticRemi/ze-search/internal/providers/brave"
	_ "github.com/IdioticRemi/ze-search/internal/providers/marginalia"
	_ "github.com/IdioticRemi/ze-search/internal/providers/mojeek"
	_ "github.com/IdioticRemi/ze-search/internal/providers/nominatim"
	"github.com/IdioticRemi/ze-search/internal/providers/searxng"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/server"
	"github.com/IdioticRemi/ze-search/internal/store"
	"github.com/IdioticRemi/ze-search/internal/translate"
	"github.com/IdioticRemi/ze-search/internal/webui"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(healthcheck())
		case "version", "--version", "-v":
			fmt.Println(version)
			return
		case "accounts", "management", "setup":
			os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
		default:
			printCLIUsage(os.Stderr)
			os.Exit(2)
		}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	slog.Info("starting ze-search", "version", version)
	for {
		err := run()
		if errors.Is(err, errRestart) {
			slog.Info("restarting with the auth mode chosen in setup")
			continue
		}
		if err != nil {
			slog.Error("fatal", "err", err)
			os.Exit(1)
		}
		return
	}
}

// errRestart asks main to run the server again (after the setup wizard
// recorded the auth mode, so the store and config are reloaded).
var errRestart = errors.New("restart")

func run() error {
	base, err := config.Load()
	if err != nil {
		return err
	}
	if base.FetchStub != nil {
		if err := fetch.RouteToStub(base.FetchStub); err != nil {
			return err
		}
		slog.Warn("ZE_FETCH_STUB set: favicons, images, map tiles, pages, rates, weather and hosted provider APIs come from the test stub, not the internet")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	plan, err := planStart(ctx, base, time.Now())
	if err != nil {
		return err
	}
	if plan.chooseAuth {
		return runChooseAuth(ctx, plan)
	}
	cfg := plan.cfg

	var (
		st   *store.Store
		boot *store.BootstrapResult
		box  *secrets.Box
	)
	if cfg.Auth == config.AuthKey {
		st, boot, err = store.OpenKeyMode(ctx, store.KeyModeOptions{
			DataDir:         cfg.DataDir,
			SecretKey:       cfg.SecretKey,
			LegacySecretKey: cfg.LegacySecretKey,
			// The wizard issues the owner key on fresh installs instead of a claim link.
			SuppressBootstrapClaim: cfg.SuppressBootstrapClaim || plan.setup,
		})
		if err != nil {
			return err
		}
		box = st.Keyring().InstallBox()
	} else {
		st, err = store.Open(ctx, cfg.DataDir)
		if err != nil {
			return err
		}
		box, err = secrets.New(cfg.SecretKey)
		if err != nil {
			st.Close()
			return err
		}
		if box == nil {
			slog.Warn("ZE_SECRET_KEY not set: provider and AI API keys can't be stored and alerts are off (keyless endpoints still work)")
		}
		// Alerts store watched queries sealed with this box, never in plaintext.
		st.SetSecretBox(box)
	}
	defer st.Close()

	if plan.setup {
		// The wizard prefills ZE_SEARXNG_URL instead of seeding it.
		if !st.KeyMode() {
			if err := st.RecordAuthModeNone(ctx); err != nil {
				return err
			}
		}
	} else if !plan.setupCompleted {
		// After setup the database is the only source of providers, so a
		// skipped provider stays skipped.
		if err := seedProviders(ctx, cfg, st); err != nil {
			return err
		}
	}
	instances, err := server.LoadInstances(ctx, st, box)
	if err != nil {
		return err
	}
	if len(instances) == 0 && !plan.setup {
		slog.Warn("no search providers configured; set ZE_SEARXNG_URL on first start")
	}

	aiSvc, err := ai.NewService(ctx, st, box)
	if err != nil {
		return err
	}

	images, err := imgproxy.NewService(ctx, st)
	if err != nil {
		return err
	}

	searchSvc := search.NewService(instances)
	searchSvc.AttachUsageStore(st)
	flusherDone := searchSvc.StartUsageFlusher(ctx)
	defer func() {
		stop()
		<-flusherDone
	}()

	srv, err := server.New(cfg, st, box, searchSvc, favicon.NewService(st), aiSvc, images, rates.NewService(st), pages.NewDefault(), paywall.NewDefault(), webui.FS())
	if err != nil {
		return err
	}
	// The alerts worker only polls explicit watches; it does no outbound work
	// for profiles without them. Dev and e2e stacks (stubbed upstreams) allow
	// "Check now" without the cooldown so journeys can observe a second poll.
	alertsWorker := alerts.New(st, searchSvc)
	checkCooldown := alerts.ManualCheckCooldown
	if cfg.FetchStub != nil {
		checkCooldown = 0
	}
	srv.SetAlerts(alertsWorker, checkCooldown)
	alertsDone := alertsWorker.Start(ctx)
	defer func() {
		stop()
		<-alertsDone
	}()
	// The Japanese dictionary is an optional download. While it is off, this
	// reads one setting and does nothing else.
	jaOptions := japanese.Options{Dir: cfg.DataDir, Store: st}
	if cfg.FetchStub != nil {
		jaOptions.MinWords = 1 // the stub serves small samples
		jaOptions.ReadingsSHA256 = japanese.SampleReadingsSHA256
	}
	ja, err := japanese.New(ctx, jaOptions)
	if err != nil {
		return err
	}
	srv.SetJapanese(ja)
	ja.Start()
	defer ja.Close()
	tr, err := translate.NewService(ctx, st)
	if err != nil {
		return err
	}
	srv.SetTranslate(tr)
	if plan.setup {
		srv.EnableSetup(server.SetupOptions{DataDir: cfg.DataDir, AuthFromEnv: plan.authFromEnv})
	}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}

	// Emit the one-time owner claim notice only after initialization succeeded
	// and the listener is bound. Ordinary restarts emit no credential or claim.
	printSetupNotice(os.Stdout, plan)
	if !plan.setup {
		printBootstrapHandoff(os.Stdout, cfg, boot)
	}
	if cfg.Auth == config.AuthKey && !plan.setup && (boot == nil || !boot.Initialized) {
		if unclaimed, err := st.HasUnclaimedOwner(ctx); err == nil && unclaimed {
			slog.Warn("initial owner profile is still unclaimed; if you missed the initial claim link, run `ze-search accounts list` and `ze-search accounts recover <profile-id>`")
		}
	}

	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Listen, "public_url", cfg.PublicURL.String(), "auth", cfg.Auth)
		errc <- httpSrv.Serve(ln)
	}()
	select {
	case err := <-errc:
		stop()
		<-alertsDone // its last poll's usage must be in the final flush
		<-flusherDone
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if ferr := searchSvc.FlushUsage(flushCtx); ferr != nil {
			slog.Warn("could not flush provider usage stats", "err", ferr)
		}
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		shutErr := httpSrv.Shutdown(shutCtx)
		<-alertsDone
		<-flusherDone
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer flushCancel()
		if ferr := searchSvc.FlushUsage(flushCtx); ferr != nil {
			slog.Warn("could not flush provider usage stats", "err", ferr)
		}
		return shutErr
	}
	return nil
}

// runChooseAuth serves only the setup page until the operator picks an auth
// mode, then returns errRestart so main starts again with it. The setup file
// keeps the browser session valid across the restart.
func runChooseAuth(ctx context.Context, plan startPlan) error {
	cfg := plan.cfg
	restart := make(chan struct{}, 1)
	srv := server.NewSetupOnly(cfg, webui.FS(), server.SetupOptions{
		DataDir: cfg.DataDir,
		ChooseAuth: func(ctx context.Context, mode config.AuthMode) error {
			return recordAuthMode(ctx, cfg.DataDir, mode)
		},
		Restart: func() {
			select {
			case restart <- struct{}{}:
			default:
			}
		},
	})
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	printSetupNotice(os.Stdout, plan)
	errc := make(chan error, 1)
	go func() {
		slog.Info("listening for first-run setup", "addr", cfg.Listen)
		errc <- httpSrv.Serve(ln)
	}()
	shutdown := func() error {
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutCtx)
	}
	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
		return shutdown()
	case <-restart:
		if err := shutdown(); err != nil {
			return err
		}
		return errRestart
	}
}

// recordAuthMode creates the database for the mode chosen in setup. Key mode
// needs ZE_SECRET_KEY and ZE_PUBLIC_URL from the environment (checked by the
// caller); the secret is never generated or stored here.
func recordAuthMode(ctx context.Context, dataDir string, mode config.AuthMode) error {
	switch mode {
	case config.AuthNone:
		st, err := store.Open(ctx, dataDir)
		if err != nil {
			return err
		}
		defer st.Close()
		return st.RecordAuthModeNone(ctx)
	case config.AuthKey:
		cfg, err := config.ForAuth(config.AuthKey)
		if err != nil {
			return err
		}
		st, _, err := store.OpenKeyMode(ctx, store.KeyModeOptions{
			DataDir: dataDir, SecretKey: cfg.SecretKey, SuppressBootstrapClaim: true,
		})
		if err != nil {
			return err
		}
		return st.Close()
	default:
		return fmt.Errorf("unsupported auth mode %q", mode)
	}
}

// seedProviders creates the first SearXNG instance on an empty database.
// Afterwards the database is the source of truth.
func seedProviders(ctx context.Context, cfg *config.Config, st *store.Store) error {
	existing, err := st.ProviderInstances(ctx)
	if err != nil || len(existing) > 0 || cfg.SearXNGURL == "" {
		return err
	}
	conf, _ := json.Marshal(searxng.Config{URL: cfg.SearXNGURL})
	if _, err := searxng.New(searxng.Config{URL: cfg.SearXNGURL}); err != nil {
		return fmt.Errorf("ZE_SEARXNG_URL: %w", err)
	}
	_, err = st.CreateProviderInstance(ctx, store.ProviderInstance{
		Type: searxng.Type, Name: "SearXNG", Config: conf, Enabled: true,
	})
	if err == nil {
		if cfg.Auth == config.AuthKey {
			slog.Info("seeded SearXNG provider")
		} else {
			slog.Info("seeded SearXNG provider", "url", cfg.SearXNGURL)
		}
	}
	return err
}
