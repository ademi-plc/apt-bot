package health

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fakeDB struct{ err error }

func (d fakeDB) PingContext(context.Context) error { return d.err }
func TestEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		ready      bool
		dbErr      error
		want       int
	}{
		{"live", "/healthz", false, nil, 200}, {"initializing", "/readyz", false, nil, 503}, {"ready", "/readyz", true, nil, 200}, {"db failed", "/readyz", true, errors.New("secret database error"), 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(fakeDB{tc.dbErr})
			h.SetReady(tc.ready)
			r := httptest.NewRecorder()
			h.Handler().ServeHTTP(r, httptest.NewRequest("GET", tc.path, nil))
			if r.Code != tc.want {
				t.Fatal(r.Code)
			}
			if r.Body.String() != "OK\n" && r.Body.String() != "not ready\n" {
				t.Fatal("unexpected payload")
			}
		})
	}
}
func TestGracefulShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := New(fakeDB{})
	h.SetReady(true)
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx, listener) }()
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get("http://" + listener.Addr().String() + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("shutdown hung")
	}
	if h.ready.Load() {
		t.Fatal("still ready")
	}
	if resp, err := client.Get("http://" + listener.Addr().String() + "/healthz"); err == nil {
		resp.Body.Close()
		t.Fatal("still accepting requests")
	}
}
