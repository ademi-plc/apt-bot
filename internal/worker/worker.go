package worker

import (
	"context"
	"log/slog"
	"time"
)

type Processor interface {
	ProcessNext(context.Context) (bool, error)
}

// Run immediately drains a bounded batch, then polls persisted jobs until cancellation.
func Run(ctx context.Context, interval time.Duration, p Processor, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for i := 0; i < 100 && ctx.Err() == nil; i++ {
			found, err := p.ProcessNext(ctx)
			if err != nil {
				if ctx.Err() == nil {
					logger.Error("worker cycle failed")
				}
				break
			}
			if !found {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
