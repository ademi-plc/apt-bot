package telegram

import (
	"apt-bot/internal/config"
	"apt-bot/internal/health"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/service"
	"apt-bot/internal/storage/sqlite"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// No external network: real polling and worker share cancellation with real HTTP and SQLite.
func TestCombinedShutdown(t *testing.T) {
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "shutdown.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	polling := make(chan struct{})
	original := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"id":123,"is_bot":true,"first_name":"Local","username":"local_bot"}}`)), Request: r}, nil
		}
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			close(polling)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return original.RoundTrip(r)
	})
	defer func() { http.DefaultTransport = original }()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := health.New(db)
	httpDone := make(chan error, 1)
	botDone := make(chan error, 1)
	go func() { httpDone <- h.Serve(ctx, listener) }()
	store := sqlite.NewOwnerStore(db)
	go func() {
		botDone <- Run(ctx, config.Config{TelegramBotToken: "123:fake", OwnerTelegramID: 42, WorkerPollInterval: time.Hour}, slog.New(slog.NewTextHandler(io.Discard, nil)), service.NewOwner(store, 42), service.NewGuest(store, 42), service.NewPayments(store, mock.Provider{}, 42), store, service.NewApartmentAdmin(store, 42, false), func() { h.SetReady(true) })
	}()
	select {
	case <-polling:
	case <-time.After(3 * time.Second):
		t.Fatal("polling did not start")
	}
	response := httptest.NewRecorder()
	h.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/readyz", nil))
	if response.Code != 200 {
		t.Fatal("not ready")
	}
	cancel()
	for _, done := range []chan error{botDone, httpDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(7 * time.Second):
			t.Fatal("component did not stop")
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal("database close failed")
	}
	response = httptest.NewRecorder()
	h.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/readyz", nil))
	if response.Code != 503 {
		t.Fatal("ready after shutdown")
	}
	// Check the actual database error independently of initialization readiness.
	h.SetReady(true)
	response = httptest.NewRecorder()
	h.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/readyz", nil))
	if response.Code != 503 {
		t.Fatal("closed database is ready")
	}
}
