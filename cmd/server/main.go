package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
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
	if len(os.Args) > 1 && os.Args[1] == "newkey" {
		newKey(os.Args[2:])
		return
	}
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

	var old []string
	if v := os.Getenv("FIELD_ENCRYPTION_KEY_PREVIOUS"); v != "" {
		old = strings.Split(v, ",")
	}
	cipher, err := fieldcrypt.New(os.Getenv("FIELD_ENCRYPTION_KEY"), old...)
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
	keys, err := api.ParseKeys(os.Getenv("API_KEYS"))
	if err != nil {
		return err
	}
	if !isDemo && keys.Len() == 0 {
		return errors.New("API_KEYS is empty, so nobody could call the API; make a key with: server newkey <name> <sales|warehouse|manager>")
	}
	if len(old) > 0 {
		n, err := store.ResealEmails(ctx)
		if err != nil {
			return fmt.Errorf("re-encrypt customers' emails: %w", err)
		}
		logger.Info("customers' emails use the new key; FIELD_ENCRYPTION_KEY_PREVIOUS can be removed", "changed", n)
	}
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
		Handler:           api.NewRouter(store, logger, sentryEnabled, api.WithDemo(isDemo), api.WithKeys(keys)),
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

// newKey prints a new API key, once, and the API_KEYS entry that lets it in.
func newKey(args []string) {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: server newkey <name> <sales|warehouse|manager>")
		os.Exit(2)
	}
	key, entry, err := api.NewKey(args[0], api.Role(args[1]))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Printf("Key for %s (shown once):\n  %s\n\nAdd to API_KEYS, separated by commas:\n  %s\n", args[0], key, entry)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
