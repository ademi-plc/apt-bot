package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"apt-bot/internal/config"
	"apt-bot/internal/health"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"apt-bot/internal/telegram"
)

func main() { os.Exit(run()) }
func run() int {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command := "run"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if command == "healthcheck" {
		return healthcheck()
	}
	if command == "backup" {
		flags := flag.NewFlagSet("backup", flag.ContinueOnError)
		flags.SetOutput(io.Discard) // Flag errors can echo arbitrary user input.
		output := flags.String("output", "", "new snapshot path (must not exist)")
		sourceDefault := os.Getenv("SQLITE_PATH")
		if sourceDefault == "" {
			sourceDefault = "data/apt-bot.sqlite"
		}
		source := flags.String("source", sourceDefault, "existing SQLite database")
		if flags.Parse(os.Args[2:]) != nil || flags.NArg() != 0 {
			return 1
		}
		backupCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := sqlite.Backup(backupCtx, *source, *output); err != nil {
			logger.Error("backup failed", "error", err)
			return 1
		}
		logger.Info("backup complete")
		return 0
	}
	if (command != "run" && command != "check") || len(os.Args) > 2 {
		logger.Error("usage: apt-bot [run|check|backup --output PATH|healthcheck]")
		return 1
	}
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		return 1
	}
	logger = slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	logger.Info("application starting", "environment", cfg.AppEnv)
	initCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	db, err := sqlite.Open(initCtx, cfg.SQLitePath)
	if db != nil {
		defer func() {
			if err := db.Close(); err != nil {
				logger.Error("database close failed", "error_type", fmt.Sprintf("%T", err))
			}
		}()
	}
	if err == nil {
		err = sqlite.Migrate(initCtx, db)
	}
	if err != nil {
		cancel()
		logger.Error("database initialization failed", "error_type", fmt.Sprintf("%T", err))
		return 1
	}
	store := sqlite.NewOwnerStore(db)
	if err = service.ValidateApartments(initCtx, store, cfg.AppEnv == "production"); err != nil {
		// Validation errors contain only fixed field names and numeric IDs; SQL errors may contain data.
		cancel()
		var invalid *service.ApartmentValidationError
		if errors.As(err, &invalid) {
			logger.Error("apartment validation failed", "apartment_id", invalid.ID, "field", invalid.Field)
		} else {
			logger.Error("apartment validation failed; ensure an active apartment exists", "error_type", fmt.Sprintf("%T", err))
		}
		return 1
	}
	policy := service.AccessOptions{BeforeCheckin: cfg.AccessBeforeCheckin, CheckoutReminderBefore: cfg.CheckoutReminderBefore, ReviewRequestDelay: cfg.ReviewRequestDelay}
	if command == "check" {
		cancel()
		logger.Info("configuration, database, migrations and apartments checked")
		return 0
	}
	err = service.RecoverJobs(initCtx, store, policy)
	cancel()
	if err != nil {
		logger.Error("job recovery failed", "error_type", fmt.Sprintf("%T", err))
		return 1
	}
	logger.Info("database ready")
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		logger.Error("HTTP listen failed", "error_type", fmt.Sprintf("%T", err))
		return 1
	}
	appCtx, cancelApp := context.WithCancel(ctx)
	defer cancelApp()
	h := health.New(db)
	httpDone := make(chan error, 1)
	botDone := make(chan error, 1)
	go func() { httpDone <- h.Serve(appCtx, listener) }()
	logger.Info("HTTP server started")
	go func() {
		botDone <- telegram.Run(appCtx, cfg, logger, service.NewOwner(store, cfg.OwnerTelegramID, policy), service.NewGuest(store, cfg.OwnerTelegramID, policy), service.NewPayments(store, mock.Provider{}, cfg.OwnerTelegramID, policy), store, service.NewApartmentAdmin(store, cfg.OwnerTelegramID, cfg.AppEnv == "production"), func() {
			if appCtx.Err() == nil {
				h.SetReady(true)
			}
		})
	}()
	var botErr, httpErr error
	select {
	case botErr = <-botDone:
		h.SetReady(false)
		cancelApp()
		httpErr = <-httpDone
	case httpErr = <-httpDone:
		h.SetReady(false)
		cancelApp()
		botErr = <-botDone
	case <-ctx.Done():
		h.SetReady(false)
		cancelApp()
		botErr = <-botDone
		httpErr = <-httpDone
	}
	if botErr != nil || httpErr != nil {
		logger.Error("application component stopped with error", "telegram_error_type", fmt.Sprintf("%T", botErr), "http_error_type", fmt.Sprintf("%T", httpErr))
		return 1
	}
	logger.Info("application stopped")
	return 0
}
func healthcheck() int {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
