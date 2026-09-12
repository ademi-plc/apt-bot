package service

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/storage/sqlite"
)

type recordingNotifier struct {
	events []domain.JobNotification
	fail   bool
}

func (n *recordingNotifier) Notify(_ context.Context, event domain.JobNotification) error {
	if n.fail {
		return errors.New("temporary send failure")
	}
	n.events = append(n.events, event)
	return nil
}
func jobFixture(t *testing.T) (*Jobs, *sql.DB, *time.Time, *recordingNotifier, domain.Booking, string) {
	t.Helper()
	p, db, path := paymentFixture(t)
	payment := startPayment(t, p)
	result, err := p.ConfirmMock(t.Context(), ownerID, 1, payment.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(*result.Booking.AccessAvailableAt, 0)
	n := &recordingNotifier{}
	j := NewJobs(sqlite.NewOwnerStore(db), n, ownerID, func() time.Time { return now })
	return j, db, &now, n, result.Booking, path
}
func process(t *testing.T, j *Jobs) bool {
	t.Helper()
	found, err := j.ProcessNext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return found
}
func TestPaymentSchedulesExactlyThreeJobs(t *testing.T) {
	p, db, _ := paymentFixture(t)
	payment := startPayment(t, p)
	for i := 0; i < 2; i++ {
		if _, err := p.ConfirmMock(t.Context(), ownerID, 1, payment.ID); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM scheduled_jobs").Scan(&n); err != nil || n != 3 {
		t.Fatal("job duplicates or missing jobs")
	}
	var checkin, checkout int64
	if err := db.QueryRow("SELECT check_in_at,check_out_at FROM bookings WHERE id=1").Scan(&checkin, &checkout); err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]int64{"access_open": checkin - 7200, "checkout_reminder": checkout - 3600, "checkout_reached": checkout} {
		var at int64
		if err := db.QueryRow("SELECT scheduled_at FROM scheduled_jobs WHERE job_type=?", kind).Scan(&at); err != nil || at != want {
			t.Fatalf("wrong schedule for %s", kind)
		}
	}
}
func TestJobLifecycle(t *testing.T) {
	j, db, now, n, b, _ := jobFixture(t)
	*now = now.Add(-time.Second)
	if process(t, j) {
		t.Fatal("early access job")
	}
	*now = now.Add(time.Second)
	if !process(t, j) || len(n.events) != 1 || n.events[0].Type != domain.AccessOpenJob || n.events[0].ChatID != 99 {
		t.Fatal("missing access notification")
	}
	var status string
	if err := db.QueryRow("SELECT status FROM bookings WHERE id=1").Scan(&status); err != nil || status != "access_available" {
		t.Fatal("no access transition")
	}
	if process(t, j) || len(n.events) != 1 {
		t.Fatal("job repeated")
	}
	*now = time.Unix(b.CheckOut-3601, 0)
	if process(t, j) {
		t.Fatal("early reminder")
	}
	*now = now.Add(time.Second)
	if !process(t, j) || len(n.events) != 2 || n.events[1].Type != domain.CheckoutReminderJob {
		t.Fatal("missing reminder")
	}
	if process(t, j) {
		t.Fatal("repeated reminder")
	}
	*now = time.Unix(b.CheckOut, 0)
	// Security must hold even while checkout_reached is still pending.
	guest := NewGuest(sqlite.NewOwnerStore(db), ownerID, AccessOptions{BeforeCheckin: 2 * time.Hour, Now: func() time.Time { return *now }})
	if _, err := guest.Details(t.Context(), 99, 1, domain.WiFiSection); !errors.Is(err, domain.ErrGuestAccess) {
		t.Fatal("secret after checkout")
	}
	if !process(t, j) || len(n.events) != 3 || n.events[2].ChatID != ownerID {
		t.Fatal("owner not notified")
	}
	ended, err := guest.Booking(t.Context(), 99, 0)
	if err != nil || !ended.StayEnded || ended.Status != domain.AwaitingInspection {
		t.Fatal("ended guest booking unavailable")
	}
	if process(t, j) {
		t.Fatal("checkout repeated")
	}
}
func TestSkippedJobs(t *testing.T) {
	for _, status := range []string{"cancelled", "expired", "completed", "pending_payment", "access_available"} {
		t.Run(status, func(t *testing.T) {
			j, db, _, n, _, _ := jobFixture(t)
			if _, err := db.Exec("UPDATE bookings SET status=?", status); err != nil {
				t.Fatal(err)
			}
			if !process(t, j) || len(n.events) != 0 {
				t.Fatal("incompatible/lazily opened booking notified")
			}
		})
	}
}
func TestJobRetryAndLimit(t *testing.T) {
	for _, exhaust := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "limit"}[exhaust], func(t *testing.T) {
			j, db, now, n, _, _ := jobFixture(t)
			n.fail = true
			process(t, j)
			var attempts int
			var next int64
			var status, last string
			if err := db.QueryRow("SELECT attempts,next_attempt_at,status,last_error FROM scheduled_jobs WHERE job_type='access_open'").Scan(&attempts, &next, &status, &last); err != nil || attempts != 1 || next != now.Unix()+30 || status != "pending" || last == "" {
				t.Fatal("retry not persisted")
			}
			if process(t, j) {
				t.Fatal("retried too early")
			}
			if !exhaust {
				*now = time.Unix(next, 0)
				n.fail = false
				process(t, j)
				if len(n.events) != 1 {
					t.Fatal("retry failed to deliver after transition")
				}
				if err := db.QueryRow("SELECT status FROM scheduled_jobs WHERE job_type='access_open'").Scan(&status); err != nil || status != "sent" {
					t.Fatal("retry not completed")
				}
				return
			}
			for attempt := 2; attempt <= 5; attempt++ {
				*now = time.Unix(next, 0)
				process(t, j)
				if attempt < 5 {
					if err := db.QueryRow("SELECT next_attempt_at FROM scheduled_jobs WHERE job_type='access_open'").Scan(&next); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := db.QueryRow("SELECT status,attempts FROM scheduled_jobs WHERE job_type='access_open'").Scan(&status, &attempts); err != nil || status != "failed" || attempts != 5 {
				t.Fatal("attempt limit not enforced")
			}
		})
	}
}
func TestRestartOverdueJobs(t *testing.T) {
	_, _, now, n, b, path := jobFixture(t)
	db, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	*now = time.Unix(b.CheckOut+600, 0)
	j := NewJobs(sqlite.NewOwnerStore(db), n, ownerID, func() time.Time { return *now })
	for i := 0; i < 3; i++ {
		if !process(t, j) {
			t.Fatal("overdue job lost")
		}
	}
	if len(n.events) != 1 || n.events[0].Type != domain.CheckoutReachedJob {
		t.Fatal("stale access/reminder sent")
	}
}
func TestLeaseRecoveryAndFencing(t *testing.T) {
	j, db, now, n, _, _ := jobFixture(t)
	store := sqlite.NewOwnerStore(db)
	first, err := store.ClaimJob(t.Context(), now.Unix(), "first", 120, 5)
	if err != nil || first == nil {
		t.Fatal("claim failed")
	}
	if process(t, j) {
		t.Fatal("active lease stolen")
	}
	*now = now.Add(121 * time.Second)
	second, err := store.ClaimJob(t.Context(), now.Unix(), "second", 120, 5)
	if err != nil || second == nil {
		t.Fatal("expired lease not recovered")
	}
	if err := store.FinishJob(t.Context(), *first, "sent", nil, "", now.Unix()); !errors.Is(err, domain.ErrState) {
		t.Fatal("stale owner finished job")
	}
	*now = now.Add(121 * time.Second)
	if !process(t, j) || len(n.events) != 1 {
		t.Fatal("recovered job not delivered")
	}
}

type blockedNotifier struct {
	entered chan struct{}
	release chan struct{}
}

func (n blockedNotifier) Notify(ctx context.Context, _ domain.JobNotification) error {
	close(n.entered)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-n.release:
		return nil
	}
}
func TestTwoProcessorsDoNotSendSameJob(t *testing.T) {
	first, _, now, _, _, path := jobFixture(t)
	n := blockedNotifier{make(chan struct{}), make(chan struct{})}
	first.notifier = n
	db, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other := &recordingNotifier{}
	second := NewJobs(sqlite.NewOwnerStore(db), other, ownerID, func() time.Time { return *now })
	done := make(chan error, 1)
	go func() { _, err := first.ProcessNext(t.Context()); done <- err }()
	<-n.entered
	found, err := second.ProcessNext(t.Context())
	close(n.release)
	if err != nil || found || len(other.events) != 0 {
		t.Fatal("concurrent processor duplicated notification")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestRecoveryCreatesMissingHistoricalJobs(t *testing.T) {
	_, db, _, _, _, _ := jobFixture(t)
	if _, err := db.Exec("DELETE FROM scheduled_jobs"); err != nil {
		t.Fatal(err)
	}
	store := sqlite.NewOwnerStore(db)
	for i := 0; i < 2; i++ {
		if err := RecoverJobs(t.Context(), store, AccessOptions{BeforeCheckin: 2 * time.Hour, CheckoutReminderBefore: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM scheduled_jobs").Scan(&n); err != nil || n != 3 {
		t.Fatal("recovery did not create exactly three jobs")
	}
}
