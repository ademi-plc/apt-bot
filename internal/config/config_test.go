package config

import (
	"log/slog"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	for _, tc := range []struct {
		name, key, value string
		wantError        bool
	}{
		{"valid", "LOG_LEVEL", "debug", false},
		{"default level", "LOG_LEVEL", "", false},
		{"missing token", "TELEGRAM_BOT_TOKEN", "", true},
		{"bad token", "TELEGRAM_BOT_TOKEN", "secret-invalid", true},
		{"missing owner", "OWNER_TELEGRAM_ID", "", true},
		{"zero owner", "OWNER_TELEGRAM_ID", "0", true},
		{"negative owner", "OWNER_TELEGRAM_ID", "-1", true},
		{"overflow owner", "OWNER_TELEGRAM_ID", "9223372036854775808", true},
		{"bad level", "LOG_LEVEL", "trace", true},
		{"SQLite path", "SQLITE_PATH", "/tmp/test.sqlite", false},
		{"SQLite null byte", "SQLITE_PATH", "bad\x00path", true},
		{"SQLite memory rejected", "SQLITE_PATH", ":memory:", true},
		{"SQLite URI rejected", "SQLITE_PATH", "file:test.sqlite", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]string{"TELEGRAM_BOT_TOKEN": "123:test-secret", "OWNER_TELEGRAM_ID": "5000000000"}
			values[tc.key] = tc.value
			cfg, err := load(func(key string) string { return values[key] })
			if (err != nil) != tc.wantError {
				t.Fatalf("unexpected error: %v", err)
			}
			if err != nil {
				if strings.Contains(err.Error(), "secret") {
					t.Fatal("error exposes token")
				}
				return
			}
			if cfg.OwnerTelegramID != 5000000000 {
				t.Fatal("owner ID was not preserved")
			}
			wantPath := "data/apt-bot.sqlite"
			if tc.key == "SQLITE_PATH" {
				wantPath = tc.value
			}
			if cfg.SQLitePath != wantPath {
				t.Fatalf("SQLitePath = %q, want %q", cfg.SQLitePath, wantPath)
			}
			want := slog.LevelInfo
			if tc.value == "debug" {
				want = slog.LevelDebug
			}
			if cfg.LogLevel != want {
				t.Fatalf("log level = %v", cfg.LogLevel)
			}
		})
	}
}
