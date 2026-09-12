package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"apt-bot/internal/config"
	"apt-bot/internal/telegram"
)

func main() {
	os.Exit(run())
}

func run() int {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		return 1
	}
	logger = slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := telegram.Run(ctx, cfg, logger); err != nil {
		logger.Error("bot stopped", "error", err)
		return 1
	}
	logger.Info("application stopped")
	return 0
}
