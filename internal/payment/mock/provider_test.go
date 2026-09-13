package mock

import (
	"apt-bot/internal/payment"
	"errors"
	"reflect"
	"testing"
)

func TestProviderOperations(t *testing.T) {
	p := Provider{}
	ctx := t.Context()
	op := payment.Operation{Key: "stable", BookingID: 1, AmountCents: 500000, Currency: "RUB"}
	r := payment.CreatePaymentRequest{Operation: op, PaymentID: 1}
	a, err := p.CreatePayment(ctx, r)
	if err != nil || a.ExternalID == "" || a.Status != payment.Pending {
		t.Fatal("create", err)
	}
	b, err := p.CreatePayment(ctx, r)
	if err != nil || a != b {
		t.Fatal("create retry")
	}
	refund := payment.RefundPaymentRequest{Operation: op, ExternalPaymentID: a.ExternalID}
	rf, err := p.RefundPayment(ctx, refund)
	if err != nil || rf.Status != payment.Succeeded {
		t.Fatal("refund", err)
	}
	rf2, _ := p.RefundPayment(ctx, refund)
	if rf != rf2 {
		t.Fatal("refund retry")
	}
	ar := payment.AuthorizeDepositRequest{Operation: op, DepositID: 1}
	hold, err := p.AuthorizeDeposit(ctx, ar)
	if err != nil || hold.AuthorizedAmountCents != 500000 {
		t.Fatal("authorize", err)
	}
	again, _ := p.AuthorizeDeposit(ctx, ar)
	if hold != again {
		t.Fatal("authorize retry")
	}
	rr := payment.ReleaseDepositRequest{Operation: op, ExternalDepositID: hold.ExternalID}
	released, err := p.ReleaseDeposit(ctx, rr)
	if err != nil || released.ReleasedAmountCents != 500000 {
		t.Fatal("release", err)
	}
	released2, _ := p.ReleaseDeposit(ctx, rr)
	if released != released2 {
		t.Fatal("release retry")
	}
	for _, amount := range []int64{500000, 150000} {
		captureOp := op
		captureOp.AmountCents = amount
		r := payment.CaptureDepositRequest{Operation: captureOp, ExternalDepositID: hold.ExternalID, AuthorizedAmountCents: 500000}
		got, err := p.CaptureDeposit(ctx, r)
		if err != nil || got.CapturedAmountCents != amount || got.ReleasedAmountCents != 500000-amount {
			t.Fatal("capture", err)
		}
		again, _ := p.CaptureDeposit(ctx, r)
		if !reflect.DeepEqual(got, again) {
			t.Fatal("capture retry")
		}
	}
}
func TestFailures(t *testing.T) {
	for _, failure := range []error{payment.ErrRetryable, payment.ErrPermanent} {
		p := Provider{Failure: failure}
		op := payment.Operation{Key: "stable", BookingID: 1, AmountCents: 100, Currency: "RUB"}
		_, a := p.CreatePayment(t.Context(), payment.CreatePaymentRequest{Operation: op, PaymentID: 1})
		_, b := p.RefundPayment(t.Context(), payment.RefundPaymentRequest{Operation: op})
		_, c := p.AuthorizeDeposit(t.Context(), payment.AuthorizeDepositRequest{Operation: op})
		_, d := p.ReleaseDeposit(t.Context(), payment.ReleaseDepositRequest{Operation: op})
		_, e := p.CaptureDeposit(t.Context(), payment.CaptureDepositRequest{Operation: op})
		for _, err := range []error{a, b, c, d, e} {
			if !errors.Is(err, failure) {
				t.Fatal("classification lost")
			}
		}
	}
}
