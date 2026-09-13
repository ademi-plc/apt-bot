package service

import (
	"apt-bot/internal/domain"
	"apt-bot/internal/payment"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/storage/sqlite"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type depositFake struct {
	mock.Provider
	mu                                    sync.Mutex
	authCalls, releaseCalls, captureCalls int
	keys                                  []string
	pending                               bool
}

func (p *depositFake) AuthorizeDeposit(ctx context.Context, r payment.AuthorizeDepositRequest) (payment.DepositAuthorizationResult, error) {
	p.mu.Lock()
	p.authCalls++
	p.keys = append(p.keys, r.Key)
	p.mu.Unlock()
	out, err := p.Provider.AuthorizeDeposit(ctx, r)
	if p.pending && err == nil {
		out.Status = payment.Pending
		out.AuthorizedAmountCents = 0
	}
	return out, err
}
func (p *depositFake) ReleaseDeposit(ctx context.Context, r payment.ReleaseDepositRequest) (payment.DepositReleaseResult, error) {
	p.mu.Lock()
	p.releaseCalls++
	p.keys = append(p.keys, r.Key)
	p.mu.Unlock()
	out, err := p.Provider.ReleaseDeposit(ctx, r)
	if p.pending && err == nil {
		out.Status = payment.Pending
		out.ReleasedAmountCents = 0
	}
	return out, err
}
func (p *depositFake) CaptureDeposit(ctx context.Context, r payment.CaptureDepositRequest) (payment.DepositCaptureResult, error) {
	p.mu.Lock()
	p.captureCalls++
	p.keys = append(p.keys, r.Key)
	p.mu.Unlock()
	out, err := p.Provider.CaptureDeposit(ctx, r)
	if p.pending && err == nil {
		out.Status = payment.Pending
		out.ReleasedAmountCents = 0
		out.CapturedAmountCents = 0
	}
	return out, err
}
func depositFixture(t *testing.T) (*Deposits, *sql.DB, *depositFake, *time.Time, domain.Booking) {
	t.Helper()
	o, db, _ := fixture(t)
	standard(t, o)
	b := act(t, o, "Создать").Booking
	now := o.now()
	p := &depositFake{}
	s, err := NewDeposits(sqlite.NewOwnerStore(db), p, 6*time.Hour, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return s, db, p, &now, b
}
func requestDeposit(t *testing.T, s *Deposits) domain.Deposit {
	t.Helper()
	d, err := s.Request(t.Context(), 1, 500000, "RUB")
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func authorizeDeposit(t *testing.T, s *Deposits) domain.Deposit {
	t.Helper()
	requestDeposit(t, s)
	d, err := s.Authorize(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func confirmation(d domain.Deposit, operation string) DepositConfirmation {
	return DepositConfirmation{BookingID: d.BookingID, AmountCents: d.AmountCents, Currency: d.Currency, Provider: d.Provider, Key: operationKey(d, operation), Operation: operation, Status: payment.Succeeded}
}
func TestDepositRequestAndDeadline(t *testing.T) {
	s, db, _, now, b := depositFixture(t)
	for _, input := range []struct {
		amount   int64
		currency string
	}{{0, "RUB"}, {-1, "RUB"}, {100, "USD"}, {100, "rub"}} {
		if _, err := s.Request(t.Context(), 1, input.amount, input.currency); !errors.Is(err, domain.ErrDeposit) {
			t.Fatal("bad amount/currency accepted")
		}
	}
	if _, err := s.Request(t.Context(), 999, 100, "RUB"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("missing booking accepted")
	}
	d := requestDeposit(t, s)
	if d.Status != domain.DepositRequested || d.AmountCents != 500000 || d.ReleaseDeadlineAt != b.CheckOut+21600 || d.RequestedAt != now.Unix() {
		t.Fatal("wrong request data")
	}
	restarted, err := NewDeposits(sqlite.NewOwnerStore(db), s.provider, 12*time.Hour, s.now)
	if err != nil {
		t.Fatal(err)
	}
	again := requestDeposit(t, restarted)
	if again.ID != d.ID || again.ReleaseDeadlineAt != d.ReleaseDeadlineAt || again.OperationKey != d.OperationKey {
		t.Fatal("request/deadline not stable")
	}
	if _, err := s.Request(t.Context(), 1, 600000, "RUB"); !errors.Is(err, domain.ErrDeposit) {
		t.Fatal("request amount mutated")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM deposits").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate request")
	}
}
func TestDepositAuthorizationAndEvents(t *testing.T) {
	s, _, p, now, _ := depositFixture(t)
	d := requestDeposit(t, s)
	p.pending = true
	pending, err := s.Authorize(t.Context(), 1)
	if err != nil || pending.Status != domain.DepositRequested || pending.ExternalID == "" {
		t.Fatal("pending authorization", err)
	}
	event := confirmation(d, "authorize")
	event.ExternalID = pending.ExternalID
	event.AuthorizedAmountCents = 500000
	bad := event
	bad.Currency = "USD"
	if _, err := s.Confirm(t.Context(), bad); err == nil {
		t.Fatal("bad currency event")
	}
	bad = event
	bad.AuthorizedAmountCents = 500001
	if _, err := s.Confirm(t.Context(), bad); err == nil {
		t.Fatal("excess authorization")
	}
	got, err := s.Confirm(t.Context(), event)
	if err != nil || got.Status != domain.DepositAuthorized || got.AuthorizedAt == nil || *got.AuthorizedAt != now.Unix() {
		t.Fatal("authorization", err)
	}
	first := *got.AuthorizedAt
	*now = now.Add(time.Hour)
	got, err = s.Confirm(t.Context(), event)
	if err != nil || *got.AuthorizedAt != first {
		t.Fatal("duplicate event changed time")
	}
	if _, err := s.Authorize(t.Context(), 1); err != nil || p.authCalls != 1 {
		t.Fatal("authorization called twice")
	}
}
func TestDepositCaptureLifecycle(t *testing.T) {
	for _, amount := range []int64{500000, 150000} {
		t.Run(fmt.Sprint(amount), func(t *testing.T) {
			s, _, p, now, _ := depositFixture(t)
			d := authorizeDeposit(t, s)
			p.pending = true
			pending, err := s.Capture(t.Context(), 1, amount)
			if err != nil || pending.Status != domain.DepositCapturePending || pending.CaptureRequestedAt == nil {
				t.Fatal("missing capture intent", err)
			}
			if _, err := s.Capture(t.Context(), 1, amount-1); err == nil {
				t.Fatal("capture intent changed")
			}
			*now = time.Unix(d.ReleaseDeadlineAt, 0)
			if _, err := s.AutoReleaseDueDeposit(t.Context(), 1); !errors.Is(err, payment.ErrInvalidState) {
				t.Fatal("auto release ignored capture intent")
			}
			e := confirmation(d, "capture")
			e.ExternalID = pending.DecisionExternalID
			e.CapturedAmountCents = amount
			e.ReleasedAmountCents = d.AuthorizedAmountCents - amount
			if amount < 500000 {
				bad := e
				bad.ReleasedAmountCents = 0
				if _, err := s.Confirm(t.Context(), bad); err == nil {
					t.Fatal("unreleased remainder marked settled")
				}
			}
			got, err := s.Confirm(t.Context(), e)
			if err != nil || got.CapturedAmountCents != amount || got.CapturedAt == nil || !got.Settled() {
				t.Fatal("capture completion", err)
			}
			want := domain.DepositCaptured
			if amount < 500000 {
				want = domain.DepositPartiallyCaptured
				if got.ReleasedAt == nil {
					t.Fatal("remainder release missing")
				}
			}
			if got.Status != want {
				t.Fatal("capture status")
			}
			first := *got.CapturedAt
			*now = now.Add(time.Hour)
			got, err = s.Capture(t.Context(), 1, amount)
			if err != nil || *got.CapturedAt != first || p.captureCalls != 1 {
				t.Fatal("duplicate capture")
			}
			if _, err := s.Confirm(t.Context(), e); err != nil {
				t.Fatal("duplicate capture event", err)
			}
			if _, err := s.Release(t.Context(), 1); err == nil {
				t.Fatal("captured released again")
			}
		})
	}
}
func TestDepositReleaseLifecycle(t *testing.T) {
	s, _, p, now, _ := depositFixture(t)
	d := authorizeDeposit(t, s)
	*now = time.Unix(d.ReleaseDeadlineAt-1, 0)
	if _, err := s.AutoReleaseDueDeposit(t.Context(), 1); !errors.Is(err, domain.ErrDepositDeadline) || p.releaseCalls != 0 {
		t.Fatal("early automatic release")
	}
	*now = now.Add(time.Second)
	p.pending = true
	pending, err := s.AutoReleaseDueDeposit(t.Context(), 1)
	if err != nil || pending.Status != domain.DepositReleasePending || pending.ReleaseRequestedAt == nil {
		t.Fatal("release intent", err)
	}
	e := confirmation(d, "release")
	e.ExternalID = pending.DecisionExternalID
	e.ReleasedAmountCents = 500000
	got, err := s.Confirm(t.Context(), e)
	if err != nil || got.Status != domain.DepositReleased || got.ReleasedAt == nil {
		t.Fatal("release confirmation", err)
	}
	first := *got.ReleasedAt
	*now = now.Add(time.Hour)
	got, err = s.AutoReleaseDueDeposit(t.Context(), 1)
	if err != nil || *got.ReleasedAt != first || p.releaseCalls != 1 {
		t.Fatal("auto release duplicated")
	}
	if _, err := s.Confirm(t.Context(), e); err != nil {
		t.Fatal("duplicate release event")
	}
	if _, err := s.Capture(t.Context(), 1, 100); err == nil {
		t.Fatal("captured after release")
	}
}
func TestDepositInvalidTransitions(t *testing.T) {
	s, _, p, _, _ := depositFixture(t)
	requestDeposit(t, s)
	if _, err := s.Capture(t.Context(), 1, 100); err == nil {
		t.Fatal("requested captured")
	}
	if _, err := s.Release(t.Context(), 1); err == nil {
		t.Fatal("requested released")
	}
	authorizeDeposit(t, s)
	for _, amount := range []int64{-1, 0, 500001} {
		if _, err := s.Capture(t.Context(), 1, amount); err == nil {
			t.Fatal("invalid capture accepted")
		}
	}
	if p.captureCalls != 0 || p.releaseCalls != 0 {
		t.Fatal("invalid operation reached provider")
	}
}
func TestDepositRetriesKeepKeysAndHideErrors(t *testing.T) {
	s, db, p, _, _ := depositFixture(t)
	requestDeposit(t, s)
	p.Failure = fmt.Errorf("sensitive payload password URL: %w", payment.ErrRetryable)
	if _, err := s.Authorize(t.Context(), 1); !errors.Is(err, payment.ErrRetryable) || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("unsafe error")
	}
	var last string
	if err := db.QueryRow("SELECT last_error FROM deposits").Scan(&last); err != nil || last != "retryable" {
		t.Fatal("raw error persisted")
	}
	p.Failure = nil
	restarted, err := NewDeposits(sqlite.NewOwnerStore(db), p, 6*time.Hour, s.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Authorize(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if len(p.keys) != 2 || p.keys[0] != p.keys[1] {
		t.Fatal("retry changed idempotency key")
	}
	p.Failure = payment.ErrRetryable
	if _, err := s.Release(t.Context(), 1); !errors.Is(err, payment.ErrRetryable) {
		t.Fatal(err)
	}
	p.Failure = nil
	if _, err := restarted.Release(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if p.keys[2] != p.keys[3] {
		t.Fatal("release retry changed key")
	}
}
func TestDepositPermanentAndExpired(t *testing.T) {
	for _, status := range []payment.Status{payment.Failed, payment.Expired} {
		t.Run(string(status), func(t *testing.T) {
			s, _, p, _, _ := depositFixture(t)
			d := requestDeposit(t, s)
			e := confirmation(d, "authorize")
			e.Status = status
			got, err := s.Confirm(t.Context(), e)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != domain.DepositFailed && got.Status != domain.DepositExpired {
				t.Fatal("terminal status")
			}
			if _, err := s.Authorize(t.Context(), 1); err == nil || p.authCalls != 0 {
				t.Fatal("terminal deposit retried")
			}
		})
	}
	s, _, p, _, _ := depositFixture(t)
	requestDeposit(t, s)
	p.Failure = payment.ErrPermanent
	if _, err := s.Authorize(t.Context(), 1); !errors.Is(err, payment.ErrPermanent) {
		t.Fatal(err)
	}
	d, err := s.Get(t.Context(), 1)
	if err != nil || d.Status != domain.DepositFailed {
		t.Fatal("permanent authorization not terminal")
	}
}
func TestConcurrentDepositDecision(t *testing.T) {
	s, db, p, _, _ := depositFixture(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Go(func() { _, err := s.Request(t.Context(), 1, 500000, "RUB"); errs <- err })
	}
	wg.Wait()
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM deposits").Scan(&count); err != nil || count != 1 {
		t.Fatal("concurrent duplicate")
	}
	authorizeDeposit(t, s)
	wg.Go(func() { _, err := s.Release(t.Context(), 1); errs <- err })
	wg.Go(func() { _, err := s.Capture(t.Context(), 1, 10000); errs <- err })
	wg.Wait()
	successes := 0
	for i := 0; i < 2; i++ {
		if err := <-errs; err == nil {
			successes++
		}
	}
	if successes != 1 || p.releaseCalls+p.captureCalls != 1 {
		t.Fatal("conflicting decisions both executed")
	}
}

func TestCaptureRetryKeepsIntentAfterRestart(t *testing.T) {
	s, db, p, _, _ := depositFixture(t)
	d := authorizeDeposit(t, s)
	p.Failure = payment.ErrRetryable
	if _, err := s.Capture(t.Context(), 1, 150000); !errors.Is(err, payment.ErrRetryable) {
		t.Fatal(err)
	}
	pending, err := s.Get(t.Context(), 1)
	if err != nil || pending.Status != domain.DepositCapturePending || pending.CaptureRequestedCents != 150000 {
		t.Fatal("capture intent lost")
	}
	p.Failure = nil
	restarted, err := NewDeposits(sqlite.NewOwnerStore(db), p, 12*time.Hour, s.now)
	if err != nil {
		t.Fatal(err)
	}
	final, err := restarted.Capture(t.Context(), 1, 150000)
	if err != nil || final.Status != domain.DepositPartiallyCaptured {
		t.Fatal(err)
	}
	if p.keys[1] != p.keys[2] {
		t.Fatal("capture key changed")
	}
	event := confirmation(d, "authorize")
	event.ExternalID = d.ExternalID
	event.AuthorizedAmountCents = d.AuthorizedAmountCents
	after, err := s.Confirm(t.Context(), event)
	if err != nil || after.Status != domain.DepositPartiallyCaptured {
		t.Fatal("old authorization changed settled state")
	}
}

func TestCaptureTracksMoneyBeforeRemainderReleased(t *testing.T) {
	s, _, p, now, _ := depositFixture(t)
	d := authorizeDeposit(t, s)
	p.pending = true
	pending, err := s.Capture(t.Context(), 1, 150000)
	if err != nil {
		t.Fatal(err)
	}
	event := confirmation(d, "capture")
	event.ExternalID = pending.DecisionExternalID
	event.Status = payment.Pending
	event.CapturedAmountCents = 150000
	got, err := s.Confirm(t.Context(), event)
	if err != nil || got.CapturedAmountCents != 150000 || got.ReleasedAmountCents != 0 || got.Settled() || got.CapturedAt == nil || got.ReleasedAt != nil {
		t.Fatal("intermediate funds state lost", err)
	}
	capturedAt := *got.CapturedAt
	*now = now.Add(time.Minute)
	event.Status = payment.Succeeded
	event.ReleasedAmountCents = 350000
	got, err = s.Confirm(t.Context(), event)
	if err != nil || !got.Settled() || *got.CapturedAt != capturedAt || got.ReleasedAt == nil {
		t.Fatal("remainder settlement failed", err)
	}
}
