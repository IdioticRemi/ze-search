// Command ze-search runs the search aggregator: API, SPA, and providers in
// a single binary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zefoks/ze-search/internal/config"
	"github.com/zefoks/ze-search/internal/favicon"
	"github.com/zefoks/ze-search/internal/providers/searxng"
	"github.com/zefoks/ze-search/internal/search"
	"github.com/zefoks/ze-search/internal/server"
	"github.com/zefoks/ze-search/internal/store"
	"github.com/zefoks/ze-search/internal/webui"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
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

	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := seedProviders(ctx, cfg, st); err != nil {
		return err
	}
	instances, err := server.LoadInstances(ctx, st)
	if err != nil {
		return err
	}
	if len(instances) == 0 {
		slog.Warn("no search providers configured; set ZE_SEARXNG_URL on first start")
	}

	srv, err := server.New(cfg, st, search.NewService(instances), favicon.NewService(st), webui.FS())
	if err != nil {
		return err
	}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Listen, "public_url", cfg.PublicURL.String(), "auth", cfg.Auth)
		errc <- httpSrv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutCtx)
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
		slog.Info("seeded SearXNG provider", "url", cfg.SearXNGURL)
	}
	return err
}
