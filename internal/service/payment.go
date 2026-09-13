package service

import (
	"apt-bot/internal/payment"
	"context"
	"errors"
	"fmt"
	"time"

	"apt-bot/internal/domain"
)

type PaymentStorage interface {
	PaymentTransaction(context.Context, func(domain.PaymentTransaction) error) error
}
type Payments struct {
	store          PaymentStorage
	provider       payment.PaymentCreator
	ownerID        int64
	accessBefore   time.Duration
	reminderBefore time.Duration
	now            func() time.Time
}

func NewPayments(store PaymentStorage, provider payment.PaymentCreator, ownerID int64, options ...AccessOptions) *Payments {
	policy := accessOptions(options)
	return &Payments{store: store, provider: provider, ownerID: ownerID, now: policy.Now, accessBefore: policy.BeforeCheckin, reminderBefore: policy.CheckoutReminderBefore}
}

type PaymentResult struct {
	Payment domain.Payment
	Booking domain.Booking
	Changed bool
}
type PaymentConfirmation struct {
	Provider, ExternalID   string
	BookingID, AmountCents int64
	Currency               string
}

func payable(b domain.Booking, now int64) error {
	if b.Status != domain.PendingPayment || b.GuestTelegramID == nil {
		return domain.ErrPayment
	}
	if b.PaymentExpiresAt != nil && *b.PaymentExpiresAt <= now {
		return domain.ErrPaymentExpired
	}
	if b.CheckOut <= now {
		return domain.ErrPayment
	}
	if b.AmountCents <= 0 || b.Currency != "RUB" {
		return domain.ErrPayment
	}
	return nil
}
func (s *Payments) Start(ctx context.Context, user, id int64) (domain.Payment, error) {
	if user <= 0 || user == s.ownerID || id <= 0 {
		return domain.Payment{}, domain.ErrGuestAccess
	}
	var p domain.Payment
	var rejected error
	err := s.store.PaymentTransaction(ctx, func(tx domain.PaymentTransaction) error {
		now := s.now().Unix()
		b, err := tx.Booking(id)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrGuestAccess
		}
		if err != nil {
			return err
		}
		if b.GuestTelegramID == nil || *b.GuestTelegramID != user {
			return domain.ErrGuestAccess
		}
		if err := payable(b, now); err != nil {
			if errors.Is(err, domain.ErrPaymentExpired) {
				rejected = err
				return tx.Expire(id, now)
			}
			return err
		}
		p, err = tx.PendingPayment(id, s.provider.Name())
		if errors.Is(err, domain.ErrNotFound) {
			p, err = tx.InsertPayment(domain.Payment{BookingID: id, Provider: s.provider.Name(), AmountCents: b.AmountCents, Currency: b.Currency, Status: "pending"})
		}
		if err != nil {
			return err
		}
		if p.AmountCents != b.AmountCents || p.Currency != b.Currency {
			return domain.ErrPayment
		}
		return nil
	})
	if err != nil {
		return domain.Payment{}, err
	}
	if rejected != nil {
		return domain.Payment{}, rejected
	}
	if p.ExternalID != "" {
		return p, nil
	}
	// No network calls inside the SQL transaction. A crash here is retried with the same local ID.
	result, err := s.provider.CreatePayment(ctx, payment.CreatePaymentRequest{PaymentID: p.ID, Operation: payment.Operation{Key: fmt.Sprintf("stay:%d:create", p.ID), BookingID: p.BookingID, AmountCents: p.AmountCents, Currency: p.Currency}})
	if err != nil {
		return domain.Payment{}, payment.SafeError(err)
	}
	external := result.ExternalID
	if external == "" || (result.Status != payment.Pending && result.Status != payment.Succeeded) {
		return domain.Payment{}, domain.ErrPayment
	}
	err = s.store.PaymentTransaction(ctx, func(tx domain.PaymentTransaction) error {
		now := s.now().Unix()
		b, err := tx.Booking(id)
		if err != nil {
			return err
		}
		if b.GuestTelegramID == nil || *b.GuestTelegramID != user {
			return domain.ErrGuestAccess
		}
		if err := payable(b, now); err != nil {
			if errors.Is(err, domain.ErrPaymentExpired) {
				rejected = err
				return tx.Expire(id, now)
			}
			return err
		}
		p, err = tx.Payment(p.ID)
		if err != nil {
			return err
		}
		if p.Status != "pending" || p.AmountCents != b.AmountCents || p.Currency != b.Currency {
			return domain.ErrPayment
		}
		if p.ExternalID != "" && p.ExternalID != external {
			return domain.ErrPayment
		}
		p.ExternalID = external
		p.PaymentURL = result.PaymentURL
		return tx.SavePayment(p)
	})
	if err != nil {
		return domain.Payment{}, err
	}
	if rejected != nil {
		return domain.Payment{}, rejected
	}
	return p, nil
}

func (s *Payments) ConfirmMock(ctx context.Context, user, bookingID, paymentID int64) (PaymentResult, error) {
	if user != s.ownerID {
		return PaymentResult{}, domain.ErrForbidden
	}
	if s.provider.Name() != "mock" {
		return PaymentResult{}, domain.ErrPayment
	}
	return s.confirm(ctx, func(tx domain.PaymentTransaction) (domain.Payment, PaymentConfirmation, error) {
		p, err := tx.Payment(paymentID)
		return p, PaymentConfirmation{Provider: "mock", ExternalID: p.ExternalID, BookingID: bookingID, AmountCents: p.AmountCents, Currency: p.Currency}, err
	})
}

// Confirm accepts a verified successful provider event. A future webhook adapter MUST
// authenticate it before calling this operation; this is not a public HTTP endpoint.
func (s *Payments) Confirm(ctx context.Context, event PaymentConfirmation) (PaymentResult, error) {
	return s.confirm(ctx, func(tx domain.PaymentTransaction) (domain.Payment, PaymentConfirmation, error) {
		p, err := tx.ExternalPayment(event.Provider, event.ExternalID)
		return p, event, err
	})
}
func (s *Payments) confirm(ctx context.Context, load func(domain.PaymentTransaction) (domain.Payment, PaymentConfirmation, error)) (PaymentResult, error) {
	var result PaymentResult
	var rejected error
	err := s.store.PaymentTransaction(ctx, func(tx domain.PaymentTransaction) error {
		now := s.now().Unix()
		p, event, err := load(tx)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrPayment
		}
		if err != nil {
			return err
		}
		if p.Provider != event.Provider || p.ExternalID == "" || p.ExternalID != event.ExternalID || p.BookingID != event.BookingID || p.AmountCents != event.AmountCents || p.Currency != event.Currency {
			return domain.ErrPayment
		}
		b, err := tx.Booking(p.BookingID)
		if err != nil {
			return err
		}
		if p.AmountCents != b.AmountCents || p.Currency != b.Currency || p.Currency != "RUB" || p.AmountCents <= 0 {
			return domain.ErrPayment
		}
		if p.Status == "succeeded" {
			if b.PaidAt == nil || p.ConfirmedAt == nil || (b.Status != domain.Paid && b.Status != domain.AccessAvailable && b.Status != domain.AwaitingInspection && b.Status != domain.Completed) {
				return domain.ErrPayment
			}
			result = PaymentResult{Payment: p, Booking: b}
			return tx.EnsureJobs(b.ID, int64(s.accessBefore/time.Second), int64(s.reminderBefore/time.Second))
		}
		if p.Status != "pending" {
			return domain.ErrPayment
		}
		if err := payable(b, now); err != nil {
			if errors.Is(err, domain.ErrPaymentExpired) {
				rejected = err
				return tx.Expire(b.ID, now)
			}
			return err
		}
		p.Status = "succeeded"
		p.ConfirmedAt = &now
		if err := tx.SavePayment(p); err != nil {
			return err
		}
		if err := tx.MarkPaid(b.ID, now, b.CheckIn-int64(s.accessBefore/time.Second)); err != nil {
			return err
		}
		if err := tx.EnsureJobs(b.ID, int64(s.accessBefore/time.Second), int64(s.reminderBefore/time.Second)); err != nil {
			return err
		}
		b, err = tx.Booking(b.ID)
		result = PaymentResult{Payment: p, Booking: b, Changed: true}
		return err
	})
	if err != nil {
		return PaymentResult{}, err
	}
	if rejected != nil {
		return PaymentResult{}, rejected
	}
	return result, nil
}
