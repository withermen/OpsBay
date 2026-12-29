// Command opsbay runs the OpsBay control panel server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/opsbay/opsbay/internal/api"
	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/config"
	"github.com/opsbay/opsbay/internal/domain"
	"github.com/opsbay/opsbay/internal/repository"
	"github.com/opsbay/opsbay/internal/service"
	"github.com/opsbay/opsbay/internal/sysagent"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	if err := run(log); err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := openStore(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	tokens := auth.NewTokenIssuer(cfg.JWTSecret, cfg.TokenTTL)
	svc := service.New(store, tokens)

	if err := svc.EnsureAdmin(ctx, cfg.AdminUsername, cfg.AdminPassword); err != nil {
		return err
	}

	agent := sysagent.New()
	server := api.NewServer(cfg, svc, agent, log)
	go sampleMetrics(ctx, log, svc, agent, server.PublishMetrics, cfg.MetricsInterval)
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("opsbay listening",
			"addr", cfg.Addr,
			"version", cfg.Version,
			"storage", store.Kind(),
			"web_dir", cfg.WebDir,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return err
	}
	log.Info("opsbay stopped cleanly")
	return nil
}

// openStore connects to PostgreSQL when DATABASE_URL is configured, otherwise
// falls back to the in-memory store so the panel always runs.
func openStore(ctx context.Context, cfg config.Config, log *slog.Logger) (repository.Store, error) {
	if cfg.DatabaseURL == "" {
		log.Info("no DATABASE_URL set; using in-memory store")
		return repository.NewMemoryStore(), nil
	}
	pg, err := repository.NewPostgresStore(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Warn("postgres unavailable; falling back to in-memory store", "error", err)
		return repository.NewMemoryStore(), nil
	}
	log.Info("connected to postgres")
	return pg, nil
}

// sampleMetrics records host telemetry on a fixed interval and fans each
// sample out to live WebSocket subscribers.
func sampleMetrics(ctx context.Context, log *slog.Logger, svc *service.Service, agent *sysagent.Agent, publish func(domain.Metrics), interval time.Duration) {
	record := func() {
		m := agent.Sample()
		if err := svc.Store().Metrics().Create(ctx, &m); err != nil && ctx.Err() == nil {
			log.Debug("metrics sample failed", "error", err)
		}
		if publish != nil {
			publish(m)
		}
	}
	record()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			record()
		}
	}
}
