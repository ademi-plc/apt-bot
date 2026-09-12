package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"apt-bot/internal/config"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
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
	initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	db, err := sqlite.Open(initCtx, cfg.SQLitePath)
	if err == nil {
		err = sqlite.Migrate(initCtx, db)
	}
	cancel()
	if db != nil {
		defer func() {
			if err := db.Close(); err != nil {
				logger.Error("database close failed", "error", err)
			}
		}()
	}
	if err != nil {
		logger.Error("database initialization failed", "error", err)
		return 1
	}
	logger.Info("database ready")
	policy := service.AccessOptions{BeforeCheckin: cfg.AccessBeforeCheckin, CheckoutReminderBefore: cfg.CheckoutReminderBefore, ReviewRequestDelay: cfg.ReviewRequestDelay}
	store := sqlite.NewOwnerStore(db)
	if err := service.RecoverJobs(ctx, store, policy); err != nil {
		logger.Error("job recovery failed", "error_type", fmt.Sprintf("%T", err))
		return 1
	}
	if err := telegram.Run(ctx, cfg, logger, service.NewOwner(sqlite.NewOwnerStore(db), cfg.OwnerTelegramID, policy), service.NewGuest(sqlite.NewOwnerStore(db), cfg.OwnerTelegramID, policy), service.NewPayments(sqlite.NewOwnerStore(db), mock.Provider{}, cfg.OwnerTelegramID, policy), store); err != nil {
		logger.Error("bot stopped", "error", err)
		return 1
	}
	logger.Info("application stopped")
	return 0
}
