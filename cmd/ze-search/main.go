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
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	_ "github.com/IdioticRemi/ze-search/internal/providers/brave"
	_ "github.com/IdioticRemi/ze-search/internal/providers/marginalia"
	_ "github.com/IdioticRemi/ze-search/internal/providers/mojeek"
	"github.com/IdioticRemi/ze-search/internal/providers/searxng"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/server"
	"github.com/IdioticRemi/ze-search/internal/store"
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
		case "accounts", "management":
			os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
		default:
			printCLIUsage(os.Stderr)
			os.Exit(2)
		}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	slog.Info("starting ze-search", "version", version)
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		st   *store.Store
		boot *store.BootstrapResult
		box  *secrets.Box
	)
	if cfg.Auth == config.AuthKey {
		st, boot, err = store.OpenKeyMode(ctx, store.KeyModeOptions{
			DataDir:                cfg.DataDir,
			SecretKey:              cfg.SecretKey,
			LegacySecretKey:        cfg.LegacySecretKey,
			SuppressBootstrapClaim: cfg.SuppressBootstrapClaim,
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
			slog.Warn("ZE_SECRET_KEY not set: provider and AI API keys can't be stored (keyless endpoints still work)")
		}
	}
	defer st.Close()

	if err := seedProviders(ctx, cfg, st); err != nil {
		return err
	}
	instances, err := server.LoadInstances(ctx, st, box)
	if err != nil {
		return err
	}
	if len(instances) == 0 {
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
	printBootstrapHandoff(os.Stdout, cfg, boot)
	if cfg.Auth == config.AuthKey && (boot == nil || !boot.Initialized) {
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
