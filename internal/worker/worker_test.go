package worker

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

type cancelProcessor struct {
	cancel context.CancelFunc
	calls  int
}

func (p *cancelProcessor) ProcessNext(context.Context) (bool, error) {
	p.calls++
	p.cancel()
	return false, nil
}
func TestRunCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &cancelProcessor{cancel: cancel}
	done := make(chan struct{})
	go func() { Run(ctx, time.Hour, p, slog.New(slog.NewTextHandler(io.Discard, nil))); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
	if p.calls != 1 {
		t.Fatal("worker did not run immediately")
	}
}

type panicProcessor struct{ cancel context.CancelFunc }

func (p panicProcessor) ProcessNext(context.Context) (bool, error) {
	p.cancel()
	panic("secret worker payload")
}
func TestWorkerRecoversAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	Run(ctx, time.Hour, panicProcessor{cancel}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}
