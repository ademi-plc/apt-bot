package service

import (
	"apt-bot/internal/domain"
	"apt-bot/internal/payment"
	"context"
	"crypto/rand"
	"errors"
	"math"
	"time"
)

type DepositStorage interface {
	DepositTransaction(context.Context, func(domain.DepositTransaction) error) error
}

// Deposits is an internal application boundary, not an HTTP/Telegram endpoint.
// Future user-facing callers must authenticate the owner/guest before invoking it.
type Deposits struct {
	store    DepositStorage
	provider payment.DepositProvider
	window   time.Duration
	now      func() time.Time
}

func NewDeposits(store DepositStorage, provider payment.DepositProvider, window time.Duration, now func() time.Time) (*Deposits, error) {
	if window <= 0 || window%time.Second != 0 || provider == nil || provider.Name() == "" {
		return nil, domain.ErrDeposit
	}
	if now == nil {
		now = time.Now
	}
	return &Deposits{store, provider, window, now}, nil
}
func (s *Deposits) Get(ctx context.Context, bookingID int64) (domain.Deposit, error) {
	var d domain.Deposit
	err := s.store.DepositTransaction(ctx, func(tx domain.DepositTransaction) error { var err error; d, err = tx.Deposit(bookingID); return err })
	return d, err
}
func (s *Deposits) Request(ctx context.Context, bookingID, amount int64, currency string) (domain.Deposit, error) {
	if bookingID <= 0 || amount <= 0 || currency != "RUB" {
		return domain.Deposit{}, domain.ErrDeposit
	}
	var d domain.Deposit
	err := s.store.DepositTransaction(ctx, func(tx domain.DepositTransaction) error {
		var err error
		d, err = tx.Deposit(bookingID)
		if err == nil {
			if d.AmountCents != amount || d.Currency != currency || d.Provider != s.provider.Name() {
				return domain.ErrDeposit
			}
			return nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		b, err := tx.Booking(bookingID)
		if err != nil {
			return err
		}
		switch b.Status {
		case domain.PendingPayment, domain.Paid, domain.AccessAvailable, domain.AwaitingInspection:
		default:
			return domain.ErrDeposit
		}
		seconds := int64(s.window / time.Second)
		if b.CheckOut > math.MaxInt64-seconds {
			return domain.ErrDeposit
		}
		now := s.now().Unix()
		deadline := b.CheckOut + seconds
		if now >= deadline {
			return domain.ErrDeposit
		}
		d, err = tx.InsertDeposit(domain.Deposit{BookingID: bookingID, Provider: s.provider.Name(), AmountCents: amount, Currency: currency, OperationKey: rand.Text(), Status: domain.DepositRequested, RequestedAt: now, ReleaseDeadlineAt: deadline, CreatedAt: now, UpdatedAt: now})
		return err
	})
	return d, err
}
func (s *Deposits) Authorize(ctx context.Context, bookingID int64) (domain.Deposit, error) {
	return s.perform(ctx, bookingID, "authorize", 0, false)
}
func (s *Deposits) Release(ctx context.Context, bookingID int64) (domain.Deposit, error) {
	return s.perform(ctx, bookingID, "release", 0, false)
}
func (s *Deposits) Capture(ctx context.Context, bookingID, amount int64) (domain.Deposit, error) {
	if amount <= 0 {
		return domain.Deposit{}, domain.ErrDeposit
	}
	return s.perform(ctx, bookingID, "capture", amount, false)
}

// Capture-pending is the durable decision that prevents automatic release.
// No scheduler calls this method yet. Retry also resumes an existing release intent.
func (s *Deposits) AutoReleaseDueDeposit(ctx context.Context, bookingID int64) (domain.Deposit, error) {
	return s.perform(ctx, bookingID, "release", 0, true)
}
func operationKey(d domain.Deposit, operation string) string {
	return "deposit:" + d.OperationKey + ":" + operation
}
func (s *Deposits) perform(ctx context.Context, bookingID int64, operation string, amount int64, automatic bool) (domain.Deposit, error) {
	var d domain.Deposit
	done := false
	err := s.store.DepositTransaction(ctx, func(tx domain.DepositTransaction) error {
		var err error
		d, err = tx.Deposit(bookingID)
		if err != nil {
			return err
		}
		if d.Provider != s.provider.Name() {
			return payment.ErrInvalidState
		}
		now := s.now().Unix()
		old := d.Status
		if automatic && now < d.ReleaseDeadlineAt {
			return domain.ErrDepositDeadline
		}
		switch operation {
		case "authorize":
			if d.AuthorizedAt != nil {
				done = true
				return nil
			}
			if d.Status != domain.DepositRequested {
				return payment.ErrInvalidState
			}
		case "release":
			if d.Status == domain.DepositReleased {
				done = true
				return nil
			}
			if d.Status == domain.DepositAuthorized {
				d.Status = domain.DepositReleasePending
				d.ReleaseRequestedAt = &now
				d.LastError = ""
			} else if d.Status != domain.DepositReleasePending {
				return payment.ErrInvalidState
			}
		case "capture":
			if amount > d.AuthorizedAmountCents {
				return domain.ErrDeposit
			}
			if d.Status == domain.DepositCaptured || d.Status == domain.DepositPartiallyCaptured {
				if amount != d.CapturedAmountCents {
					return payment.ErrInvalidState
				}
				done = true
				return nil
			}
			if d.Status == domain.DepositAuthorized {
				d.Status = domain.DepositCapturePending
				d.CaptureRequestedCents = amount
				d.CaptureRequestedAt = &now
				d.LastError = ""
			} else if d.Status != domain.DepositCapturePending || d.CaptureRequestedCents != amount {
				return payment.ErrInvalidState
			}
		default:
			return payment.ErrInvalidState
		}
		if d.LastError == "permanent" {
			return payment.ErrPermanent
		}
		if d.Status != old && !domain.ValidDepositTransition(old, d.Status) {
			return payment.ErrInvalidState
		}
		d.UpdatedAt = now
		return tx.SaveDeposit(d)
	})
	if err != nil || done {
		return d, err
	}
	op := payment.Operation{Key: operationKey(d, operation), BookingID: d.BookingID, AmountCents: d.AmountCents, Currency: d.Currency}
	event := DepositConfirmation{BookingID: d.BookingID, Provider: d.Provider, Key: op.Key, Operation: operation, AmountCents: d.AmountCents, Currency: d.Currency}
	switch operation {
	case "authorize":
		r, e := s.provider.AuthorizeDeposit(ctx, payment.AuthorizeDepositRequest{Operation: op, DepositID: d.ID})
		err = e
		event.ExternalID = r.ExternalID
		event.PaymentURL = r.PaymentURL
		event.Status = r.Status
		event.AuthorizedAmountCents = r.AuthorizedAmountCents
	case "release":
		op.AmountCents = d.AuthorizedAmountCents
		r, e := s.provider.ReleaseDeposit(ctx, payment.ReleaseDepositRequest{Operation: op, ExternalDepositID: d.ExternalID})
		err = e
		event.ExternalID = r.ExternalID
		event.Status = r.Status
		event.ReleasedAmountCents = r.ReleasedAmountCents
	case "capture":
		op.AmountCents = d.CaptureRequestedCents
		r, e := s.provider.CaptureDeposit(ctx, payment.CaptureDepositRequest{Operation: op, ExternalDepositID: d.ExternalID, AuthorizedAmountCents: d.AuthorizedAmountCents})
		err = e
		event.ExternalID = r.ExternalID
		event.Status = r.Status
		event.CapturedAmountCents = r.CapturedAmountCents
		event.ReleasedAmountCents = r.ReleasedAmountCents
	}
	if err != nil {
		safe := payment.SafeError(err)
		saveErr := s.store.DepositTransaction(ctx, func(tx domain.DepositTransaction) error {
			current, e := tx.Deposit(bookingID)
			if e != nil {
				return e
			}
			// Do not let a late failed call overwrite a concurrently successful webhook.
			if current.Status != d.Status {
				return nil
			}
			current.LastError = "retryable"
			if errors.Is(safe, payment.ErrPermanent) || errors.Is(safe, payment.ErrInvalidState) || errors.Is(safe, payment.ErrNotFound) {
				current.LastError = "permanent"
				if current.Status == domain.DepositRequested {
					current.Status = domain.DepositFailed
				}
			}
			current.UpdatedAt = s.now().Unix()
			return tx.SaveDeposit(current)
		})
		if saveErr != nil && !errors.Is(saveErr, context.Canceled) && !errors.Is(saveErr, context.DeadlineExceeded) {
			return d, saveErr
		}
		return d, safe
	}
	return s.Confirm(ctx, event)
}

// Confirm accepts only authenticated, normalized adapter events; it exposes no HTTP endpoint.
// AmountCents/Currency identify the original deposit, not the partial capture amount.
type DepositConfirmation struct {
	BookingID, AmountCents                                          int64
	Provider, Key, Operation, Currency, ExternalID, PaymentURL      string
	Status                                                          payment.Status
	AuthorizedAmountCents, CapturedAmountCents, ReleasedAmountCents int64
}

func (s *Deposits) Confirm(ctx context.Context, e DepositConfirmation) (domain.Deposit, error) {
	var d domain.Deposit
	err := s.store.DepositTransaction(ctx, func(tx domain.DepositTransaction) error {
		var err error
		d, err = tx.Deposit(e.BookingID)
		if err != nil {
			return err
		}
		if e.Provider != d.Provider || e.Key != operationKey(d, e.Operation) || e.AmountCents != d.AmountCents || e.Currency != d.Currency {
			return domain.ErrDeposit
		}
		now := s.now().Unix()
		old := d.Status
		switch e.Operation {
		case "authorize":
			if d.AuthorizedAt != nil {
				if e.Status == payment.Succeeded && e.ExternalID == d.ExternalID && e.AuthorizedAmountCents == d.AuthorizedAmountCents {
					return nil
				}
				return payment.ErrInvalidState
			}
			if d.Status == domain.DepositFailed || d.Status == domain.DepositExpired {
				if (d.Status == domain.DepositFailed && e.Status == payment.Failed) || (d.Status == domain.DepositExpired && e.Status == payment.Expired) {
					return nil
				}
				return payment.ErrInvalidState
			}
			if d.Status != domain.DepositRequested {
				return payment.ErrInvalidState
			}
			if e.Status == payment.Failed || e.Status == payment.Expired {
				d.Status = domain.DepositFailed
				if e.Status == payment.Expired {
					d.Status = domain.DepositExpired
				}
				d.LastError = "permanent"
				break
			}
			if e.ExternalID == "" || (d.ExternalID != "" && d.ExternalID != e.ExternalID) {
				return domain.ErrDeposit
			}
			d.ExternalID = e.ExternalID
			d.PaymentURL = e.PaymentURL
			if e.Status == payment.Pending {
				if e.AuthorizedAmountCents != 0 {
					return domain.ErrDeposit
				}
				break
			}
			if e.Status != payment.Succeeded || e.AuthorizedAmountCents <= 0 || e.AuthorizedAmountCents > d.AmountCents {
				return domain.ErrDeposit
			}
			d.AuthorizedAmountCents = e.AuthorizedAmountCents
			d.AuthorizedAt = &now
			d.Status = domain.DepositAuthorized
			d.LastError = ""
		case "release", "capture":
			if d.Settled() {
				if e.Status == payment.Succeeded && e.ExternalID == d.DecisionExternalID && e.CapturedAmountCents == d.CapturedAmountCents && e.ReleasedAmountCents == d.ReleasedAmountCents && ((e.Operation == "release" && d.Status == domain.DepositReleased) || (e.Operation == "capture" && d.Status != domain.DepositReleased)) {
					return nil
				}
				return payment.ErrInvalidState
			}
			expected := domain.DepositReleasePending
			if e.Operation == "capture" {
				expected = domain.DepositCapturePending
			}
			if d.Status != expected {
				return payment.ErrInvalidState
			}
			if e.Status == payment.Failed {
				d.LastError = "permanent"
				break
			}
			if e.ExternalID == "" || (d.DecisionExternalID != "" && d.DecisionExternalID != e.ExternalID) {
				return domain.ErrDeposit
			}
			d.DecisionExternalID = e.ExternalID
			if e.Status == payment.Pending {
				// Adapters report cumulative confirmed amounts, even if release of the
				// remainder is still in progress. Never hide a known capture or roll amounts back.
				limit := int64(0)
				if e.Operation == "capture" {
					limit = d.CaptureRequestedCents
				}
				if e.CapturedAmountCents < d.CapturedAmountCents || e.CapturedAmountCents > limit || e.ReleasedAmountCents < d.ReleasedAmountCents || e.ReleasedAmountCents > d.AuthorizedAmountCents-limit {
					return domain.ErrDeposit
				}
				d.CapturedAmountCents = e.CapturedAmountCents
				d.ReleasedAmountCents = e.ReleasedAmountCents
				if d.CapturedAmountCents > 0 && d.CapturedAt == nil {
					d.CapturedAt = &now
				}
				break
			}
			if e.Status != payment.Succeeded {
				return domain.ErrDeposit
			}
			capture := int64(0)
			if e.Operation == "capture" {
				capture = d.CaptureRequestedCents
			}
			if e.CapturedAmountCents != capture || e.ReleasedAmountCents != d.AuthorizedAmountCents-capture {
				return domain.ErrDeposit
			}
			d.CapturedAmountCents = capture
			d.ReleasedAmountCents = e.ReleasedAmountCents
			d.LastError = ""
			if e.ReleasedAmountCents > 0 && d.ReleasedAt == nil {
				d.ReleasedAt = &now
			}
			if e.Operation == "release" {
				d.Status = domain.DepositReleased
			} else {
				if d.CapturedAt == nil {
					d.CapturedAt = &now
				}
				d.Status = domain.DepositCaptured
				if capture < d.AuthorizedAmountCents {
					d.Status = domain.DepositPartiallyCaptured
				}
			}
		default:
			return payment.ErrInvalidState
		}
		if d.Status != old && !domain.ValidDepositTransition(old, d.Status) {
			return payment.ErrInvalidState
		}
		d.UpdatedAt = now
		return tx.SaveDeposit(d)
	})
	return d, err
}
