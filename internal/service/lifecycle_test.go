package service

import (
	"apt-bot/internal/domain"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/storage/sqlite"
	"testing"
	"time"
)

// Full application journey: only the clock and external notifier are substituted.
func TestFullLifecycle(t *testing.T) {
	o, db, _ := fixture(t)
	store := sqlite.NewOwnerStore(db)
	now := o.now()
	policy := AccessOptions{BeforeCheckin: 2 * time.Hour, CheckoutReminderBefore: time.Hour, ReviewRequestDelay: 2 * time.Hour, Now: func() time.Time { return now }}
	o = NewOwner(store, ownerID, policy)
	g := NewGuest(store, ownerID, policy)
	p := NewPayments(store, mock.Provider{}, ownerID, policy)
	n := &recordingNotifier{}
	j := NewJobs(store, n, ownerID, policy.Now)
	standard(t, o)
	created := act(t, o, "Создать")
	if created.Booking.Status != domain.PendingPayment {
		t.Fatal("initial state")
	}
	b, err := g.Bind(t.Context(), 99, 99, created.InviteToken)
	if err != nil {
		t.Fatal(err)
	}
	assertDenied(t, g, 99, b.ID)
	payment, err := p.Start(t.Context(), 99, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		result, err := p.ConfirmMock(t.Context(), ownerID, b.ID, payment.ID)
		if err != nil || result.Booking.Status != domain.Paid {
			t.Fatal("payment failed", err)
		}
	}
	assertDenied(t, g, 99, b.ID)
	b, err = store.Booking(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	now = time.Unix(*b.AccessAvailableAt, 0)
	if !process(t, j) {
		t.Fatal("access job missing")
	}
	b, err = g.Booking(t.Context(), 99, b.ID)
	if err != nil || b.Status != domain.AccessAvailable || !b.AccessOpen {
		t.Fatal("access transition failed", err)
	}
	if _, err := g.Details(t.Context(), 99, b.ID, domain.CheckinSection); err != nil {
		t.Fatal(err)
	}
	assertDenied(t, g, 100, b.ID)
	now = time.Unix(b.CheckOut-3600, 0)
	if !process(t, j) {
		t.Fatal("reminder missing")
	}
	now = time.Unix(b.CheckOut, 0)
	assertDenied(t, g, 99, b.ID)
	if !process(t, j) {
		t.Fatal("checkout missing")
	}
	b, err = store.Booking(t.Context(), b.ID)
	if err != nil || b.Status != domain.AwaitingInspection {
		t.Fatal("checkout state", err)
	}
	completed := inspect(t, o)
	if completed.Status != domain.Completed {
		t.Fatal("inspection state")
	}
	if process(t, j) {
		t.Fatal("review too early")
	}
	now = time.Unix(*completed.ReviewRequestAt, 0)
	if !process(t, j) {
		t.Fatal("review missing")
	}
	if process(t, j) {
		t.Fatal("review duplicated")
	}
	if err := RecoverJobs(t.Context(), store, policy); err != nil {
		t.Fatal(err)
	}
	restarted := NewJobs(store, n, ownerID, policy.Now)
	if process(t, restarted) {
		t.Fatal("job duplicated after restart")
	}
	expected := []domain.JobType{domain.AccessOpenJob, domain.CheckoutReminderJob, domain.CheckoutReachedJob, domain.ReviewRequestJob}
	if len(n.events) != len(expected) {
		t.Fatal("incorrect notifications")
	}
	for i, kind := range expected {
		if n.events[i].Type != kind {
			t.Fatal("notification order")
		}
	}
	var total, distinct int
	if err := db.QueryRow(`SELECT count(*),count(DISTINCT job_type) FROM scheduled_jobs WHERE booking_id=?`, b.ID).Scan(&total, &distinct); err != nil || total != 4 || distinct != 4 {
		t.Fatal("duplicate jobs", err)
	}
	assertDenied(t, g, 99, b.ID)
}
