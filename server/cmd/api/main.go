// Command api runs the NeighborDoor HTTP API, realtime hub and website.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/neighbor-app/server/internal/app"
	"github.com/neighbor-app/server/internal/config"
	"github.com/neighbor-app/server/internal/db"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	conn, err := db.Open(ctx, cfg.DatabaseURL, cfg.MaxDBConns)
	if err != nil {
		slog.Error("database", "err", err)
		os.Exit(1)
	}
	defer conn.Close()
	if err := db.Migrate(ctx, conn); err != nil {
		slog.Error("migrate", "err", err)
		os.Exit(1)
	}

	if addr := os.Getenv("PPROF_ADDR"); addr != "" { // profiling, bind to localhost only
		go func() { _ = http.ListenAndServe(addr, nil) }()
	}
	a := app.New(conn, cfg)
	a.Start(ctx)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           a.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // WebSockets stay open; handlers set their own write deadlines
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		slog.Info("listening", "addr", cfg.Addr, "dev", cfg.DevMode)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
}
