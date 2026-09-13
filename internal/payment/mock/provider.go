package mock

import (
	"apt-bot/internal/payment"
	"context"
	"fmt"
)

// Provider has no bank side effects. Identical requests return deterministic results.
// Failure allows tests to model an adapter outage without HTTP or sensitive payloads.
type Provider struct{ Failure error }

func (Provider) Name() string { return "mock" }
func (p Provider) validate(ctx context.Context, o payment.Operation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.Failure != nil {
		return payment.SafeError(p.Failure)
	}
	if o.Key == "" || o.BookingID <= 0 || o.AmountCents <= 0 || o.Currency != "RUB" {
		return payment.ErrPermanent
	}
	return nil
}
func (p Provider) CreatePayment(ctx context.Context, r payment.CreatePaymentRequest) (payment.PaymentResult, error) {
	if err := p.validate(ctx, r.Operation); err != nil {
		return payment.PaymentResult{}, err
	}
	if r.PaymentID <= 0 {
		return payment.PaymentResult{}, payment.ErrPermanent
	}
	return payment.PaymentResult{ExternalID: fmt.Sprintf("mock-%d", r.PaymentID), Status: payment.Pending}, nil
}
func (p Provider) RefundPayment(ctx context.Context, r payment.RefundPaymentRequest) (payment.RefundPaymentResult, error) {
	if err := p.validate(ctx, r.Operation); err != nil {
		return payment.RefundPaymentResult{}, err
	}
	if r.ExternalPaymentID == "" {
		return payment.RefundPaymentResult{}, payment.ErrNotFound
	}
	return payment.RefundPaymentResult{ExternalID: "mock-refund-" + r.Key, Status: payment.Succeeded}, nil
}
func (p Provider) AuthorizeDeposit(ctx context.Context, r payment.AuthorizeDepositRequest) (payment.DepositAuthorizationResult, error) {
	if err := p.validate(ctx, r.Operation); err != nil {
		return payment.DepositAuthorizationResult{}, err
	}
	return payment.DepositAuthorizationResult{ExternalID: "mock-hold-" + r.Key, Status: payment.Succeeded, AuthorizedAmountCents: r.AmountCents}, nil
}
func (p Provider) ReleaseDeposit(ctx context.Context, r payment.ReleaseDepositRequest) (payment.DepositReleaseResult, error) {
	if err := p.validate(ctx, r.Operation); err != nil {
		return payment.DepositReleaseResult{}, err
	}
	if r.ExternalDepositID == "" {
		return payment.DepositReleaseResult{}, payment.ErrNotFound
	}
	return payment.DepositReleaseResult{ExternalID: "mock-release-" + r.Key, Status: payment.Succeeded, ReleasedAmountCents: r.AmountCents}, nil
}
func (p Provider) CaptureDeposit(ctx context.Context, r payment.CaptureDepositRequest) (payment.DepositCaptureResult, error) {
	if err := p.validate(ctx, r.Operation); err != nil {
		return payment.DepositCaptureResult{}, err
	}
	if r.ExternalDepositID == "" {
		return payment.DepositCaptureResult{}, payment.ErrNotFound
	}
	if r.AmountCents > r.AuthorizedAmountCents {
		return payment.DepositCaptureResult{}, payment.ErrInvalidState
	}
	return payment.DepositCaptureResult{ExternalID: "mock-capture-" + r.Key, Status: payment.Succeeded, CapturedAmountCents: r.AmountCents, ReleasedAmountCents: r.AuthorizedAmountCents - r.AmountCents}, nil
}

var _ payment.PaymentProvider = Provider{}
var _ payment.DepositProvider = Provider{}
