package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DepositInspectionWindow                    time.Duration
	AppEnv, HTTPAddr                           string
	ReviewRequestDelay                         time.Duration
	CheckoutReminderBefore, WorkerPollInterval time.Duration
	TelegramBotToken                           string
	OwnerTelegramID                            int64
	LogLevel                                   slog.Level
	SQLitePath                                 string
	AccessBeforeCheckin                        time.Duration
}

// Load reads configuration from the process environment; it does not read .env files.
func Load() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	var cfg Config
	cfg.AppEnv = strings.TrimSpace(getenv("APP_ENV"))
	if cfg.AppEnv == "" {
		cfg.AppEnv = "development"
	}
	if cfg.AppEnv != "development" && cfg.AppEnv != "production" {
		return Config{}, fmt.Errorf("APP_ENV must be development or production")
	}
	cfg.HTTPAddr = strings.TrimSpace(getenv("HTTP_ADDR"))
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = ":8080"
	}
	_, port, addrErr := net.SplitHostPort(cfg.HTTPAddr)
	n, portErr := strconv.Atoi(port)
	if addrErr != nil || portErr != nil || n < 1 || n > 65535 {
		return Config{}, fmt.Errorf("HTTP_ADDR must be host:port with port 1..65535")
	}

	cfg.TelegramBotToken = strings.TrimSpace(getenv("TELEGRAM_BOT_TOKEN"))
	if !regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`).MatchString(cfg.TelegramBotToken) {
		return Config{}, fmt.Errorf("TELEGRAM_BOT_TOKEN must be a non-empty Telegram bot token")
	}
	ownerID, err := strconv.ParseInt(strings.TrimSpace(getenv("OWNER_TELEGRAM_ID")), 10, 64)
	if err != nil || ownerID <= 0 {
		return Config{}, fmt.Errorf("OWNER_TELEGRAM_ID must be a positive int64")
	}
	cfg.OwnerTelegramID = ownerID
	cfg.SQLitePath = strings.TrimSpace(getenv("SQLITE_PATH"))
	if cfg.SQLitePath == "" {
		cfg.SQLitePath = "data/apt-bot.sqlite"
	}
	if strings.ContainsRune(cfg.SQLitePath, 0) || cfg.SQLitePath == ":memory:" || strings.HasPrefix(cfg.SQLitePath, "file:") {
		return Config{}, fmt.Errorf("SQLITE_PATH must be a filesystem path")
	}
	value := strings.TrimSpace(getenv("ACCESS_BEFORE_CHECKIN"))
	if value == "" {
		value = "2h"
	}
	cfg.AccessBeforeCheckin, err = time.ParseDuration(value)
	if err != nil || cfg.AccessBeforeCheckin < 0 || cfg.AccessBeforeCheckin%time.Second != 0 {
		return Config{}, fmt.Errorf("ACCESS_BEFORE_CHECKIN must be a non-negative duration in whole seconds")
	}
	for _, item := range []struct {
		key, defaultValue string
		target            *time.Duration
		positive          bool
	}{
		{"DEPOSIT_INSPECTION_WINDOW", "6h", &cfg.DepositInspectionWindow, true},
		{"REVIEW_REQUEST_DELAY", "2h", &cfg.ReviewRequestDelay, false},
		{"CHECKOUT_REMINDER_BEFORE", "1h", &cfg.CheckoutReminderBefore, false}, {"WORKER_POLL_INTERVAL", "10s", &cfg.WorkerPollInterval, true},
	} {
		value := strings.TrimSpace(getenv(item.key))
		if value == "" {
			value = item.defaultValue
		}
		duration, err := time.ParseDuration(value)
		if err != nil || duration < 0 || duration%time.Second != 0 || (item.positive && duration == 0) {
			return Config{}, fmt.Errorf("%s must be a valid duration in whole seconds", item.key)
		}
		*item.target = duration
	}
	switch strings.ToUpper(strings.TrimSpace(getenv("LOG_LEVEL"))) {
	case "", "INFO":
		cfg.LogLevel = slog.LevelInfo
	case "DEBUG":
		cfg.LogLevel = slog.LevelDebug
	case "WARN":
		cfg.LogLevel = slog.LevelWarn
	case "ERROR":
		cfg.LogLevel = slog.LevelError
	default:
		return Config{}, fmt.Errorf("LOG_LEVEL must be DEBUG, INFO, WARN or ERROR")
	}
	return cfg, nil
}
