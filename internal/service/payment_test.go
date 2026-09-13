package service

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/payment"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/storage/sqlite"
)

func paymentFixture(t *testing.T) (*Payments, *sql.DB, string) {
	t.Helper()
	owner, db, path := fixture(t)
	standard(t, owner)
	v := act(t, owner, "Создать")
	guest := NewGuest(sqlite.NewOwnerStore(db), ownerID)
	guest.now = owner.now
	if _, err := guest.Bind(t.Context(), 99, 99, v.InviteToken); err != nil {
		t.Fatal("bind failed")
	}
	svc := NewPayments(sqlite.NewOwnerStore(db), mock.Provider{}, ownerID)
	svc.now = owner.now
	return svc, db, path
}
func startPayment(t *testing.T, s *Payments) domain.Payment {
	t.Helper()
	p, err := s.Start(t.Context(), 99, 1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMockPaymentLifecycle(t *testing.T) {
	s, db, _ := paymentFixture(t)
	p := startPayment(t, s)
	if p.ID <= 0 || p.Provider != "mock" || p.ExternalID == "" || p.AmountCents != 650000 || p.Currency != "RUB" || p.Status != "pending" {
		t.Fatal("invalid payment")
	}
	again := startPayment(t, s)
	if again.ID != p.ID || again.ExternalID != p.ExternalID {
		t.Fatal("duplicate payment")
	}
	result, err := s.ConfirmMock(t.Context(), ownerID, 1, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.Booking.Status != domain.Paid || result.Booking.PaidAt == nil || *result.Booking.PaidAt != s.now().Unix() || result.Payment.Status != "succeeded" {
		t.Fatal("payment not applied")
	}
	before := *result.Booking.PaidAt
	s.now = func() time.Time { return time.Unix(before+7200, 0) }
	replay, err := s.Confirm(t.Context(), PaymentConfirmation{Provider: p.Provider, ExternalID: p.ExternalID, BookingID: 1, AmountCents: 650000, Currency: "RUB"})
	if err != nil || replay.Changed || replay.Booking.PaidAt == nil || *replay.Booking.PaidAt != before {
		t.Fatal("replay changed payment", err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM payments WHERE status='succeeded' AND confirmed_at=?", before).Scan(&count); err != nil || count != 1 {
		t.Fatal("unexpected payments", err)
	}
	g := NewGuest(sqlite.NewOwnerStore(db), ownerID)
	g.now = s.now
	b, err := g.Booking(t.Context(), 99, 1)
	if err != nil || b.Status != domain.Paid {
		t.Fatal("paid booking hidden after deadline", err)
	}
	if _, err := s.Start(t.Context(), 99, 1); !errors.Is(err, domain.ErrPayment) {
		t.Fatal("paid booking accepted new payment")
	}
	var access sql.NullInt64
	if err := db.QueryRow("SELECT access_available_at FROM bookings WHERE id=1").Scan(&access); err != nil || !access.Valid || access.Int64 != result.Booking.CheckIn-7200 {
		t.Fatal("payment did not schedule access correctly")
	}
	if err := db.QueryRow("SELECT count(*) FROM scheduled_jobs").Scan(&count); err != nil || count != 3 {
		t.Fatal("payment must schedule three jobs")
	}
}

func TestPaymentAuthorization(t *testing.T) {
	s, _, _ := paymentFixture(t)
	if _, err := s.Start(t.Context(), 100, 1); !errors.Is(err, domain.ErrGuestAccess) {
		t.Fatal("foreign guest paid booking")
	}
	if _, err := s.Start(t.Context(), 99, 999); !errors.Is(err, domain.ErrGuestAccess) {
		t.Fatal("missing booking paid")
	}
	p := startPayment(t, s)
	if _, err := s.ConfirmMock(t.Context(), 99, 1, p.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("guest confirmed payment")
	}
	for _, ids := range [][2]int64{{999, p.ID}, {1, 999}, {2, p.ID}} {
		if _, err := s.ConfirmMock(t.Context(), ownerID, ids[0], ids[1]); !errors.Is(err, domain.ErrPayment) {
			t.Fatal("mismatched confirmation accepted")
		}
	}
}
func TestCannotPayInvalidStatus(t *testing.T) {
	for _, status := range []string{"cancelled", "expired", "paid", "access_available", "awaiting_inspection", "completed"} {
		t.Run(status, func(t *testing.T) {
			s, db, _ := paymentFixture(t)
			if _, err := db.Exec("UPDATE bookings SET status=?", status); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Start(t.Context(), 99, 1); !errors.Is(err, domain.ErrPayment) {
				t.Fatal("invalid state accepted")
			}
			var n int
			if err := db.QueryRow("SELECT count(*) FROM payments").Scan(&n); err != nil || n != 0 {
				t.Fatal("invalid payment inserted")
			}
		})
	}
}
func TestPaymentDeadline(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(map[bool]string{false: "start", true: "confirm"}[confirm], func(t *testing.T) {
			s, db, _ := paymentFixture(t)
			var p domain.Payment
			if confirm {
				p = startPayment(t, s)
			}
			if _, err := db.Exec("UPDATE bookings SET payment_expires_at=?", s.now().Unix()); err != nil {
				t.Fatal(err)
			}
			var err error
			if confirm {
				_, err = s.ConfirmMock(t.Context(), ownerID, 1, p.ID)
			} else {
				_, err = s.Start(t.Context(), 99, 1)
			}
			if !errors.Is(err, domain.ErrPaymentExpired) {
				t.Fatal("deadline accepted", err)
			}
			var status string
			if err := db.QueryRow("SELECT status FROM bookings WHERE id=1").Scan(&status); err != nil || status != "expired" {
				t.Fatal("expiry rolled back", err)
			}
			var n int
			if err := db.QueryRow("SELECT count(*) FROM payments WHERE status='pending'").Scan(&n); err != nil || n != 0 {
				t.Fatal("active expired payment", err)
			}
			if !confirm {
				if err := db.QueryRow("SELECT count(*) FROM payments").Scan(&n); err != nil || n != 0 {
					t.Fatal("expired payment inserted")
				}
			}
		})
	}
}
func TestConfirmationMismatch(t *testing.T) {
	for _, mode := range []string{"event amount", "event currency", "stored amount", "stored currency", "failed", "cancelled booking"} {
		t.Run(mode, func(t *testing.T) {
			s, db, _ := paymentFixture(t)
			p := startPayment(t, s)
			event := PaymentConfirmation{Provider: "mock", ExternalID: p.ExternalID, BookingID: 1, AmountCents: p.AmountCents, Currency: p.Currency}
			var q string
			switch mode {
			case "event amount":
				event.AmountCents++
			case "event currency":
				event.Currency = "USD"
			case "stored amount":
				q = "UPDATE payments SET amount_cents=1"
			case "stored currency":
				q = "UPDATE payments SET currency='USD'"
			case "failed":
				q = "UPDATE payments SET status='failed'"
			case "cancelled booking":
				q = "UPDATE bookings SET status='cancelled'"
			}
			if q != "" {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Confirm(t.Context(), event); !errors.Is(err, domain.ErrPayment) {
				t.Fatal("mismatch confirmed", err)
			}
			var paid sql.NullInt64
			if err := db.QueryRow("SELECT paid_at FROM bookings WHERE id=1").Scan(&paid); err != nil || paid.Valid {
				t.Fatal("bad confirmation set paid_at")
			}
		})
	}
}
func TestConcurrentPaymentStartAndConfirm(t *testing.T) {
	s, db, path := paymentFixture(t)
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	s2 := NewPayments(sqlite.NewOwnerStore(db2), mock.Provider{}, ownerID)
	s2.now = s.now
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	gate := make(chan struct{})
	for _, svc := range []*Payments{s, s2} {
		wg.Go(func() { <-gate; _, err := svc.Start(t.Context(), 99, 1); errs <- err })
	}
	close(gate)
	wg.Wait()
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM payments").Scan(&n); err != nil || n != 1 {
		t.Fatal("concurrent duplicate", err)
	}
	p := startPayment(t, s)
	results := make(chan PaymentResult, 2)
	for _, svc := range []*Payments{s, s2} {
		wg.Go(func() { r, err := svc.ConfirmMock(t.Context(), ownerID, 1, p.ID); results <- r; errs <- err })
	}
	wg.Wait()
	changes := 0
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if (<-results).Changed {
			changes++
		}
	}
	if changes != 1 {
		t.Fatal("confirmation applied multiple times")
	}
}

type flakyProvider struct{ fail bool }

func (*flakyProvider) Name() string { return "mock" }
func (p *flakyProvider) CreatePayment(ctx context.Context, request payment.CreatePaymentRequest) (payment.PaymentResult, error) {
	if p.fail {
		p.fail = false
		return payment.PaymentResult{}, payment.ErrRetryable
	}
	return (mock.Provider{}).CreatePayment(ctx, request)
}
func TestProviderRetryAfterRestart(t *testing.T) {
	s, db, _ := paymentFixture(t)
	s.provider = &flakyProvider{fail: true}
	if _, err := s.Start(t.Context(), 99, 1); err == nil {
		t.Fatal("expected provider failure")
	}
	restarted := NewPayments(sqlite.NewOwnerStore(db), mock.Provider{}, ownerID)
	restarted.now = s.now
	p := startPayment(t, restarted)
	if p.ID != 1 {
		t.Fatal("retry lost idempotency key")
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM payments").Scan(&n); err != nil || n != 1 {
		t.Fatal("retry duplicated payment")
	}
}

func TestConfirmationRollsBackBothRecords(t *testing.T) {
	s, db, _ := paymentFixture(t)
	p := startPayment(t, s)
	if _, err := db.Exec(`CREATE TRIGGER reject_paid BEFORE UPDATE OF status ON bookings
 WHEN NEW.status='paid' BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmMock(t.Context(), ownerID, 1, p.ID); err == nil {
		t.Fatal("expected transaction failure")
	}
	var status string
	var confirmed sql.NullInt64
	if err := db.QueryRow("SELECT status,confirmed_at FROM payments WHERE id=?", p.ID).Scan(&status, &confirmed); err != nil || status != "pending" || confirmed.Valid {
		t.Fatal("partial payment commit", err)
	}
	if err := db.QueryRow("SELECT status,paid_at FROM bookings WHERE id=1").Scan(&status, &confirmed); err != nil || status != "pending_payment" || confirmed.Valid {
		t.Fatal("partial booking commit", err)
	}
}

type redirectProvider struct {
	mock.Provider
	calls int
}

func (p *redirectProvider) CreatePayment(ctx context.Context, r payment.CreatePaymentRequest) (payment.PaymentResult, error) {
	p.calls++
	out, err := p.Provider.CreatePayment(ctx, r)
	out.PaymentURL = "https://payments.invalid/checkout?sensitive=example"
	return out, err
}
func TestPaymentRedirectSurvivesRetry(t *testing.T) {
	s, db, _ := paymentFixture(t)
	p := &redirectProvider{}
	s.provider = p
	first := startPayment(t, s)
	restarted := NewPayments(sqlite.NewOwnerStore(db), p, ownerID)
	restarted.now = s.now
	again := startPayment(t, restarted)
	if first.PaymentURL == "" || first.PaymentURL != again.PaymentURL || first.ExternalID != again.ExternalID || p.calls != 1 {
		t.Fatal("checkout result not persisted")
	}
}
