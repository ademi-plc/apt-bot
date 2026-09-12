package config

import (
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	TelegramBotToken    string
	OwnerTelegramID     int64
	LogLevel            slog.Level
	SQLitePath          string
	AccessBeforeCheckin time.Duration
}

// Load reads configuration from the process environment; it does not read .env files.
func Load() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	var cfg Config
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
