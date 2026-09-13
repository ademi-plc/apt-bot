package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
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

func TestAccessBeforeCheckin(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
		bad   bool
	}{
		{"", 2 * time.Hour, false}, {"2h", 2 * time.Hour, false}, {"30m", 30 * time.Minute, false}, {"0s", 0, false}, {"1h30m", 90 * time.Minute, false},
		{"-1h", 0, true}, {"invalid", 0, true}, {"2", 0, true}, {"1500ms", 0, true}, {"999999999999h", 0, true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			cfg, err := load(func(key string) string {
				switch key {
				case "TELEGRAM_BOT_TOKEN":
					return "123:test"
				case "OWNER_TELEGRAM_ID":
					return "42"
				case "ACCESS_BEFORE_CHECKIN":
					return tc.value
				}
				return ""
			})
			if (err != nil) != tc.bad {
				t.Fatalf("unexpected validation: %v", err)
			}
			if !tc.bad && cfg.AccessBeforeCheckin != tc.want {
				t.Fatal("incorrect duration")
			}
		})
	}
}

func TestWorkerDurations(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		bad        bool
	}{
		{"REVIEW_REQUEST_DELAY", "2h", false}, {"REVIEW_REQUEST_DELAY", "30s", false}, {"REVIEW_REQUEST_DELAY", "0s", false}, {"REVIEW_REQUEST_DELAY", "-1s", true}, {"REVIEW_REQUEST_DELAY", "bad", true}, {"REVIEW_REQUEST_DELAY", "10", true}, {"REVIEW_REQUEST_DELAY", "500ms", true},
		{"CHECKOUT_REMINDER_BEFORE", "1h", false}, {"CHECKOUT_REMINDER_BEFORE", "0s", false}, {"CHECKOUT_REMINDER_BEFORE", "-1h", true}, {"CHECKOUT_REMINDER_BEFORE", "nonsense", true},
		{"WORKER_POLL_INTERVAL", "10s", false}, {"WORKER_POLL_INTERVAL", "0s", true}, {"WORKER_POLL_INTERVAL", "-1s", true}, {"WORKER_POLL_INTERVAL", "10", true}, {"WORKER_POLL_INTERVAL", "500ms", true},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			_, err := load(func(key string) string {
				if key == tc.key {
					return tc.value
				}
				if key == "TELEGRAM_BOT_TOKEN" {
					return "123:test"
				}
				if key == "OWNER_TELEGRAM_ID" {
					return "42"
				}
				return ""
			})
			if (err != nil) != tc.bad {
				t.Fatal("incorrect duration validation", err)
			}
		})
	}
}

func TestEnvironmentAndHTTPValidation(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		bad        bool
	}{
		{"APP_ENV", "development", false}, {"APP_ENV", "production", false}, {"APP_ENV", "staging", true}, {"HTTP_ADDR", ":8080", false}, {"HTTP_ADDR", "127.0.0.1:8081", false}, {"HTTP_ADDR", "[::1]:8080", false}, {"HTTP_ADDR", "localhost", true}, {"HTTP_ADDR", ":0", true}, {"HTTP_ADDR", ":65536", true},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			values := map[string]string{"TELEGRAM_BOT_TOKEN": "123:example", "OWNER_TELEGRAM_ID": "42"}
			values[tc.key] = tc.value
			_, err := load(func(k string) string { return values[k] })
			if (err != nil) != tc.bad {
				t.Fatal("validation mismatch", err)
			}
		})
	}
}

func TestDepositInspectionWindow(t *testing.T) {
	for _, environment := range []string{"development", "production"} {
		for _, value := range []string{"", "6h", "30s", "0s", "-1h", "bad", "1.5s"} {
			values := map[string]string{"APP_ENV": environment, "TELEGRAM_BOT_TOKEN": "123:example", "OWNER_TELEGRAM_ID": "42", "DEPOSIT_INSPECTION_WINDOW": value}
			cfg, err := load(func(k string) string { return values[k] })
			valid := value == "" || value == "6h" || value == "30s"
			if (err == nil) != valid {
				t.Fatalf("%s/%s: validation mismatch", environment, value)
			}
			if valid {
				want := 6 * time.Hour
				if value == "30s" {
					want = 30 * time.Second
				}
				if cfg.DepositInspectionWindow != want {
					t.Fatal("wrong duration")
				}
			}
		}
	}
}
