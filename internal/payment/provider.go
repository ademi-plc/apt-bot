// Package payment defines the merchant-facing adapter contract. Funds belong to the
// apartment owner; apt-bot has no wallet and never receives payment credentials.
package payment

import (
	"context"
	"errors"
)

var (
	ErrRetryable    = errors.New("temporary provider failure")
	ErrPermanent    = errors.New("permanent provider failure")
	ErrInvalidState = errors.New("invalid operation state")
	ErrNotFound     = errors.New("provider operation not found")
)

// SafeError strips raw adapter payloads while preserving the retry classification.
func SafeError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{context.Canceled, context.DeadlineExceeded, ErrRetryable, ErrPermanent, ErrInvalidState, ErrNotFound} {
		if errors.Is(err, known) {
			return known
		}
	}
	return ErrRetryable
}

type Status string

const (
	Pending   Status = "pending"
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
	Expired   Status = "expired"
)

// Key identifies an immutable logical operation. Adapters MUST deduplicate concurrent
// and retried calls, including after a timeout; do not implement retries with a new key.
// BookingID is the metadata/internal reference passed to the merchant's provider.
type Operation struct {
	Key                    string
	BookingID, AmountCents int64
	Currency               string
}
type CreatePaymentRequest struct {
	Operation
	PaymentID int64
}
type PaymentResult struct {
	ExternalID, PaymentURL string
	Status                 Status
}
type RefundPaymentRequest struct {
	Operation
	ExternalPaymentID string
}
type RefundPaymentResult struct {
	ExternalID string
	Status     Status
}
type AuthorizeDepositRequest struct {
	Operation
	DepositID int64
}
type DepositAuthorizationResult struct {
	ExternalID, PaymentURL string
	Status                 Status
	AuthorizedAmountCents  int64
}
type ReleaseDepositRequest struct {
	Operation
	ExternalDepositID string
}
type DepositReleaseResult struct {
	ExternalID          string
	Status              Status
	ReleasedAmountCents int64
}
type CaptureDepositRequest struct {
	Operation
	ExternalDepositID     string
	AuthorizedAmountCents int64
}

// Success means both capture AND release of the uncaptured remainder are confirmed.
// The adapter decides how to release the remainder. Otherwise return Pending,
// including cumulative confirmed amounts so known captures are never hidden.
type DepositCaptureResult struct {
	ExternalID                               string
	Status                                   Status
	CapturedAmountCents, ReleasedAmountCents int64
}
type PaymentCreator interface {
	Name() string
	CreatePayment(context.Context, CreatePaymentRequest) (PaymentResult, error)
}
type PaymentRefunder interface {
	RefundPayment(context.Context, RefundPaymentRequest) (RefundPaymentResult, error)
}
type PaymentProvider interface {
	PaymentCreator
	PaymentRefunder
}
type DepositProvider interface {
	Name() string
	AuthorizeDeposit(context.Context, AuthorizeDepositRequest) (DepositAuthorizationResult, error)
	ReleaseDeposit(context.Context, ReleaseDepositRequest) (DepositReleaseResult, error)
	CaptureDeposit(context.Context, CaptureDepositRequest) (DepositCaptureResult, error)
}
