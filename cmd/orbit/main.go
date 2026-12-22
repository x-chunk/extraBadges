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

	"go.mauve.xchunk.org/orbit/internal/badge"
	"go.mauve.xchunk.org/orbit/internal/client"
	"go.mauve.xchunk.org/orbit/internal/config"
	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/storage/cached"
	"go.mauve.xchunk.org/orbit/internal/storage/sqlite"
	"go.mauve.xchunk.org/orbit/internal/telegram"
)

const usage = `usage: orbit <command>

commands:
  serve   run the server
`

func main() {
	if len(os.Args) != 2 || os.Args[1] != "serve" {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	db, err := sqlite.Open(context.Background(), cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	var repo badge.Repository = db
	var clients client.Repository = db.Clients()
	if cfg.CacheTTL > 0 {
		repo = cached.New(db, cfg.CacheTTL)
		clients = cached.NewClients(clients, cfg.CacheTTL)
	}
	svc := badge.NewService(repo)

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: httpapi.NewRouter(httpapi.Deps{
			Badges:     svc,
			Clients:    clients,
			Log:        log,
			AdminToken: cfg.AdminToken,
			VerifyInitData: func(raw string) (int64, error) {
				return telegram.ValidateInitData(raw, cfg.BotToken, cfg.InitDataMaxAge)
			},
			ClientTTL:      cfg.ClientTTL,
			Mark:           httpapi.ClientMark{EmojiID: cfg.MarkEmojiID, Text: cfg.MarkText},
			ClientLimit:    httpapi.DefaultClientLimit,
			LookupLimit:    httpapi.DefaultLookupLimit,
			TrustedProxies: cfg.TrustedProxies,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Info("server starting", "addr", cfg.Addr, "db", cfg.DBPath, "cache_ttl", cfg.CacheTTL)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
