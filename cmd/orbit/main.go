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

	"go.mauve.xchunk.org/orbit/internal/admincli"
	"go.mauve.xchunk.org/orbit/internal/config"
	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/modules/backup"
	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
	"go.mauve.xchunk.org/orbit/internal/telegram"
)

const usage = `usage: orbit <command>

commands:
  serve   run the server
  admin   manage a running server, see "orbit admin --help"
`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "admin" {
		os.Exit(admincli.Run(os.Args[2:], admincli.IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Getenv: os.Getenv}))
	}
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	d, err := db.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer d.Close()
	handler, err := httpapi.New(ctx, httpapi.Deps{
		DB: d,
		Modules: []module.Module{
			badges.New(d),
			clients.New(d, clients.Options{
				TTL:  cfg.ClientTTL,
				Mark: clients.Mark{EmojiID: cfg.MarkEmojiID, Text: cfg.MarkText},
			}),
			backup.New(d, backup.Options{
				MaxDataBytes: cfg.BackupMaxBytes,
				WriteLimit:   backup.WriteLimit,
				Log:          log,
			}),
		},
		Disabled:   cfg.DisabledModules,
		Log:        log,
		AdminToken: cfg.AdminToken,
		VerifyInitData: func(raw string) (int64, error) {
			return telegram.ValidateInitData(raw, cfg.BotToken, cfg.InitDataMaxAge)
		},
		TokenTTL:       cfg.TokenTTL,
		Limits:         ratelimit.Default(),
		TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("server starting", "addr", cfg.Addr, "db", cfg.DBPath)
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
