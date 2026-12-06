// Command api runs the Dubvault HTTP server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/emilianooferreyra/dubvault/internal/catalog"
	"github.com/emilianooferreyra/dubvault/internal/db"
	"github.com/emilianooferreyra/dubvault/internal/platform/auth"
	"github.com/emilianooferreyra/dubvault/internal/platform/config"
	"github.com/emilianooferreyra/dubvault/internal/platform/database"
	"github.com/emilianooferreyra/dubvault/internal/platform/health"
	"github.com/emilianooferreyra/dubvault/internal/platform/httpx"
	"github.com/emilianooferreyra/dubvault/internal/playback"
	"github.com/emilianooferreyra/dubvault/internal/plays"
)

func main() {
	if err := run(); err != nil {
		slog.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Fail before touching the network if media URLs cannot be signed.
	signer, err := playback.NewSigner([]byte(cfg.MediaSecret), cfg.MediaURLTTL)
	if err != nil {
		return fmt.Errorf("config: MEDIA_SECRET: %w (generate one with: openssl rand -base64 48)", err)
	}
	// Same secret, longer TTL: /media verifies download URLs with signer.
	downloadSigner, err := playback.NewSigner([]byte(cfg.MediaSecret), cfg.DownloadURLTTL)
	if err != nil {
		return fmt.Errorf("config: DOWNLOAD_URL_TTL: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	// ctx is cancelled on Ctrl+C or SIGTERM (docker stop, k8s), which starts the shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	pool, err := database.Open(startCtx, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return err
	}
	defer pool.Close()

	mux := http.NewServeMux()
	mux.Handle("GET /healthz", health.Handler(pool, logger))

	queries := db.New(pool)
	catalog.NewHandler(catalog.NewService(queries, cfg.PublicBaseURL), logger).Register(mux, auth.Middleware)
	playback.NewHandler(
		playback.NewService(queries, signer, cfg.PublicBaseURL),
		playback.NewDownloads(queries, downloadSigner, cfg.PublicBaseURL, cfg.MediaDir),
		signer, cfg.MediaDir, logger,
	).
		Register(mux, auth.Middleware)
	playback.NewArtwork(queries, cfg.MediaDir, logger).Register(mux)
	plays.NewHandler(plays.NewDBRecorder(pool), plays.NewProgressService(queries), logger).
		Register(mux, auth.Middleware)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpx.LogRequests(logger, httpx.CORS(cfg.CORSAllowedOrigins, httpx.RouterErrors(mux))),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// No WriteTimeout: /media streams files and must not be cut mid-response.
		IdleTimeout: 60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down", "timeout", cfg.ShutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}
