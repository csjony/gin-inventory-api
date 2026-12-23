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

	"github.com/getsentry/sentry-go"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/csjony/gin-inventory-api/internal/api"
	"github.com/csjony/gin-inventory-api/internal/demo"
	"github.com/csjony/gin-inventory-api/internal/fieldcrypt"
	"github.com/csjony/gin-inventory-api/internal/inventory"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	gin.SetMode(gin.ReleaseMode)

	sentryEnabled := os.Getenv("SENTRY_DSN") != ""
	if sentryEnabled {
		if err := sentry.Init(sentry.ClientOptions{
			Dsn:              os.Getenv("SENTRY_DSN"),
			Environment:      env("APP_ENV", "development"),
			TracesSampleRate: 0.1,
			SendDefaultPII:   false,
		}); err != nil {
			return err
		}
		defer sentry.Flush(2 * time.Second)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client, err := mongo.Connect(options.Client().ApplyURI(env("MONGO_URI", "mongodb://localhost:27017/?replicaSet=rs0")))
	if err != nil {
		return err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()

	cipher, err := fieldcrypt.New(os.Getenv("FIELD_ENCRYPTION_KEY"))
	if err != nil {
		return err
	}
	store := inventory.NewStore(client, env("MONGO_DB", "inventory"), cipher)
	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := store.EnsureIndexes(startCtx); err != nil {
		return err
	}
	isDemo := os.Getenv("INVENTORY_DEMO") == "true"
	if isDemo {
		// Loading 90 days of history takes longer than the start-up checks, above all on a
		// free hosted database, so it gets its own deadline.
		seedCtx, cancelSeed := context.WithTimeout(ctx, 3*time.Minute)
		defer cancelSeed()
		began := time.Now()
		if err := demo.Seed(seedCtx, store); err != nil {
			return err
		}
		logger.Info("demo shop loaded", "took", time.Since(began).String())
	}

	srv := &http.Server{
		Addr:              ":" + env("PORT", "8080"),
		Handler:           api.NewRouter(store, logger, sentryEnabled, api.WithDemo(isDemo)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr, "sentry", sentryEnabled)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	return srv.Shutdown(shutdownCtx)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
