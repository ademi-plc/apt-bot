package mock

import (
	"context"
	"fmt"

	"apt-bot/internal/domain"
)

type Provider struct{}

func (Provider) Name() string { return "mock" }

// The persisted local payment ID is an idempotency key, stable across retries/restarts.
func (Provider) Create(ctx context.Context, p domain.Payment) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("mock-%d", p.ID), nil
}
