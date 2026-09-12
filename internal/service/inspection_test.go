package service

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/storage/sqlite"
)

func inspectionFixture(t *testing.T) (*Owner, *Jobs, *sql.DB, *time.Time, *recordingNotifier, string) {
	t.Helper()
	j, db, now, n, b, path := jobFixture(t)
	*now = time.Unix(b.CheckOut+86400, 0)
	for process(t, j) {
	}
	n.events = nil
	owner := NewOwner(sqlite.NewOwnerStore(db), ownerID, AccessOptions{ReviewRequestDelay: 30 * time.Second, Now: func() time.Time { return *now }})
	return owner, j, db, now, n, path
}
func inspect(t *testing.T, o *Owner) domain.Booking {
	t.Helper()
	act(t, o, "/inspect 1")
	return act(t, o, "/confirm_inspection 1").Booking
}
func TestInspectionTransaction(t *testing.T) {
	o, _, db, now, _, _ := inspectionFixture(t)
	if _, err := o.Handle(t.Context(), ownerID, "/confirm_inspection 1"); !errors.Is(err, domain.ErrState) {
		t.Fatal("confirmation without prompt accepted")
	}
	prompt := act(t, o, "/inspect 1")
	if prompt.Kind != "inspection_confirm" || prompt.Booking.Status != domain.AwaitingInspection {
		t.Fatal("inspection completed before confirmation")
	}
	act(t, o, "/cancel")
	if _, err := o.Handle(t.Context(), ownerID, "/confirm_inspection 1"); !errors.Is(err, domain.ErrState) {
		t.Fatal("cancelled confirmation accepted")
	}
	b := inspect(t, o)
	if b.Status != domain.Completed || b.InspectedAt == nil || *b.InspectedAt != now.Unix() || b.ReviewRequestAt == nil || *b.ReviewRequestAt != now.Unix()+30 {
		t.Fatal("incorrect completion or review schedule")
	}
	original := *b.InspectedAt
	*now = now.Add(time.Hour)
	b = act(t, o, "/confirm_inspection 1").Booking
	if *b.InspectedAt != original || *b.ReviewRequestAt != original+30 {
		t.Fatal("duplicate confirmation changed time")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM scheduled_jobs WHERE job_type='review_request'").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate review job")
	}
	if len(act(t, o, "Ожидают проверки").Bookings) != 0 {
		t.Fatal("completed still awaiting inspection")
	}
	if list := act(t, o, "Бронирования").Bookings; len(list) != 1 || list[0].Status != domain.Completed {
		t.Fatal("completed not shown in general list")
	}
	for _, input := range []string{"/inspect 1", "/confirm_inspection 1"} {
		if _, err := o.Handle(t.Context(), 99, input); !errors.Is(err, domain.ErrForbidden) {
			t.Fatal("guest inspection accepted")
		}
	}
}
func TestInspectionRejectsStates(t *testing.T) {
	for _, status := range []string{"pending_payment", "paid", "access_available", "cancelled", "expired"} {
		t.Run(status, func(t *testing.T) {
			o, _, db, _, _, _ := inspectionFixture(t)
			act(t, o, "/inspect 1")
			if _, err := db.Exec("UPDATE bookings SET status=?", status); err != nil {
				t.Fatal(err)
			}
			if _, err := o.Handle(t.Context(), ownerID, "/confirm_inspection 1"); !errors.Is(err, domain.ErrState) {
				t.Fatal("incompatible status completed")
			}
			if _, err := o.Handle(t.Context(), ownerID, "/inspect 1"); !errors.Is(err, domain.ErrState) {
				t.Fatal("incompatible prompt accepted")
			}
		})
	}
}
func TestReviewDeliveryAndRestart(t *testing.T) {
	o, j, db, now, n, path := inspectionFixture(t)
	b := inspect(t, o)
	if process(t, j) {
		t.Fatal("review too early")
	}
	*now = time.Unix(*b.ReviewRequestAt, 0)
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	restarted := NewJobs(sqlite.NewOwnerStore(db2), n, ownerID, func() time.Time { return *now })
	if !process(t, restarted) || len(n.events) != 1 || n.events[0].Type != domain.ReviewRequestJob || n.events[0].ChatID != 99 {
		t.Fatal("review not delivered")
	}
	var status string
	if err := db.QueryRow("SELECT status FROM scheduled_jobs WHERE job_type='review_request'").Scan(&status); err != nil || status != "sent" {
		t.Fatal("review not marked sent")
	}
	again := NewJobs(sqlite.NewOwnerStore(db), n, ownerID, func() time.Time { return *now })
	if process(t, again) || len(n.events) != 1 {
		t.Fatal("review repeated after restart")
	}
	guest := NewGuest(sqlite.NewOwnerStore(db), ownerID, AccessOptions{Now: func() time.Time { return *now }})
	ended, err := guest.Booking(t.Context(), 99, 0)
	if err != nil || !ended.StayEnded || ended.Status != domain.Completed {
		t.Fatal("completed guest lookup failed")
	}
	assertDenied(t, guest, 99, 1)
}
func TestReviewRetry(t *testing.T) {
	o, j, db, now, n, _ := inspectionFixture(t)
	b := inspect(t, o)
	*now = time.Unix(*b.ReviewRequestAt, 0)
	n.fail = true
	process(t, j)
	var attempts int
	var next int64
	if err := db.QueryRow("SELECT attempts,next_attempt_at FROM scheduled_jobs WHERE job_type='review_request'").Scan(&attempts, &next); err != nil || attempts != 1 || next != now.Unix()+30 {
		t.Fatal("review did not use retry")
	}
	if process(t, j) {
		t.Fatal("review retry too early")
	}
	*now = time.Unix(next, 0)
	n.fail = false
	process(t, j)
	if len(n.events) != 1 {
		t.Fatal("review retry failed")
	}
}
func TestReviewMissingGuest(t *testing.T) {
	o, j, db, now, n, _ := inspectionFixture(t)
	b := inspect(t, o)
	if _, err := db.Exec("UPDATE bookings SET guest_telegram_id=NULL,guest_chat_id=NULL"); err != nil {
		t.Fatal(err)
	}
	*now = time.Unix(*b.ReviewRequestAt, 0)
	if !process(t, j) || len(n.events) != 0 {
		t.Fatal("missing guest notified")
	}
	var status string
	if err := db.QueryRow("SELECT status FROM scheduled_jobs WHERE job_type='review_request'").Scan(&status); err != nil || status != "sent" {
		t.Fatal("missing guest job not safely finished")
	}
}
func TestInspectionRollback(t *testing.T) {
	o, _, db, _, _, _ := inspectionFixture(t)
	act(t, o, "/inspect 1")
	if _, err := db.Exec(`CREATE TRIGGER fail_review BEFORE INSERT ON scheduled_jobs WHEN NEW.job_type='review_request' BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Handle(t.Context(), ownerID, "/confirm_inspection 1"); err == nil {
		t.Fatal("expected review insertion failure")
	}
	var status string
	var inspected sql.NullInt64
	if err := db.QueryRow("SELECT status,inspected_at FROM bookings").Scan(&status, &inspected); err != nil || status != "awaiting_inspection" || inspected.Valid {
		t.Fatal("partial completion committed")
	}
}
