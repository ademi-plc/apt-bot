package service

import (
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/storage/sqlite"
)

const ownerID int64 = 42

func fixture(t *testing.T) (*Owner, *sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.sqlite")
	db, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	s := newTestOwner(db, ownerID)
	return s, db, path
}
func newTestOwner(db *sql.DB, id int64) *Owner {
	s := NewOwner(sqlite.NewOwnerStore(db), id)
	s.now = func() time.Time { return time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC) }
	return s
}
func act(t *testing.T, s *Owner, input string) View {
	t.Helper()
	v, err := s.Handle(t.Context(), s.ownerID, input)
	if err != nil {
		t.Fatalf("%q: %v", input, err)
	}
	return v
}
func draft(t *testing.T, s *Owner, apartment, in, out, amount, limit string) {
	t.Helper()
	for _, input := range []string{"Создать бронь", apartment, in, out, amount, limit} {
		act(t, s, input)
	}
}
func standard(t *testing.T, s *Owner) {
	draft(t, s, "Квартира 1 [1]", "18.09.2026 14:00", "20.09.2026 12:00", "6500", "1 час")
}

func TestCreateBooking(t *testing.T) {
	s, db, _ := fixture(t)
	standard(t, s)
	before := s.now().Unix()
	v := act(t, s, "Создать")
	b := v.Booking
	if v.Kind != "created" || b.ID == 0 || b.Status != domain.PendingPayment || b.AmountCents != 650000 || b.Currency != "RUB" || b.PaymentExpiresAt == nil || *b.PaymentExpiresAt != before+3600 {
		t.Fatalf("unexpected booking: %+v", b)
	}
	want := time.Date(2026, 9, 18, 11, 0, 0, 0, time.UTC).Unix()
	if b.CheckIn != want {
		t.Fatalf("timezone conversion: %d != %d", b.CheckIn, want)
	}
	session, err := s.store.Session(t.Context(), ownerID)
	if err != nil || session != nil {
		t.Fatalf("session not consumed: %v %v", session, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM bookings WHERE invite_token_hash IS NOT NULL AND invite_expires_at IS NULL AND access_available_at IS NULL").Scan(&count); err != nil || count != 1 {
		t.Fatalf("unexpected access fields: %d %v", count, err)
	}
	act(t, s, "Создать")
	if err := db.QueryRow("SELECT count(*) FROM bookings").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate confirmation created booking", err)
	}
}
func TestPaymentLimits(t *testing.T) {
	for _, tc := range []struct {
		label   string
		minutes int64
	}{{"30 минут", 30}, {"1 час", 60}, {"3 часа", 180}, {"Без ограничения", 0}} {
		t.Run(tc.label, func(t *testing.T) {
			s, _, _ := fixture(t)
			draft(t, s, "Квартира 1 [1]", "18.09.2026 14:00", "20.09.2026 12:00", "6500", tc.label)
			s.now = func() time.Time { return time.Date(2026, 9, 12, 11, 0, 0, 0, time.UTC) }
			b := act(t, s, "Создать").Booking
			if tc.minutes == 0 {
				if b.PaymentExpiresAt != nil {
					t.Fatal("unlimited deadline must be NULL")
				}
			} else if b.PaymentExpiresAt == nil || *b.PaymentExpiresAt != s.now().Unix()+tc.minutes*60 {
				t.Fatal("deadline must start at confirmation")
			}
		})
	}
}

func TestValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		inputs []string
		bad    string
		want   error
	}{
		{"invalid checkin", nil, "31.02.2026 14:00", domain.ErrDate},
		{"wrong format", nil, "2026-09-18 14:00", domain.ErrDate},
		{"past", nil, "11.09.2026 14:00", domain.ErrPast},
		{"invalid checkout", []string{"18.09.2026 14:00"}, "31.09.2026 14:00", domain.ErrDate},
		{"earlier", []string{"18.09.2026 14:00"}, "17.09.2026 14:00", domain.ErrOrder},
		{"equal", []string{"18.09.2026 14:00"}, "18.09.2026 14:00", domain.ErrOrder},
		{"zero", []string{"18.09.2026 14:00", "20.09.2026 12:00"}, "0", domain.ErrAmount},
		{"negative", []string{"18.09.2026 14:00", "20.09.2026 12:00"}, "-5", domain.ErrAmount},
		{"overflow", []string{"18.09.2026 14:00", "20.09.2026 12:00"}, "92233720368547759", domain.ErrAmount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := fixture(t)
			act(t, s, "Создать бронь")
			act(t, s, "Квартира 1 [1]")
			for _, input := range tc.inputs {
				act(t, s, input)
			}
			before, _ := s.store.Session(t.Context(), ownerID)
			_, err := s.Handle(t.Context(), ownerID, tc.bad)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			after, _ := s.store.Session(t.Context(), ownerID)
			if *before != *after {
				t.Fatal("invalid input changed session")
			}
		})
	}
}
func TestOverlap(t *testing.T) {
	for _, tc := range []struct {
		name, status, apartment, in, out string
		conflict                         bool
	}{
		{"pending", "pending_payment", "Квартира 1 [1]", "19.09.2026 14:00", "21.09.2026 12:00", true},
		{"paid", "paid", "Квартира 1 [1]", "18.09.2026 14:00", "20.09.2026 12:00", true},
		{"access", "access_available", "Квартира 1 [1]", "18.09.2026 14:00", "20.09.2026 12:00", true},
		{"inspection", "awaiting_inspection", "Квартира 1 [1]", "17.09.2026 14:00", "21.09.2026 12:00", true},
		{"other apartment", "pending_payment", "Квартира 2 [2]", "18.09.2026 14:00", "20.09.2026 12:00", false},
		{"touch after", "pending_payment", "Квартира 1 [1]", "20.09.2026 12:00", "21.09.2026 12:00", false},
		{"touch before", "pending_payment", "Квартира 1 [1]", "17.09.2026 12:00", "18.09.2026 14:00", false},
		{"cancelled", "cancelled", "Квартира 1 [1]", "18.09.2026 14:00", "20.09.2026 12:00", false},
		{"expired", "expired", "Квартира 1 [1]", "18.09.2026 14:00", "20.09.2026 12:00", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, _ := fixture(t)
			standard(t, s)
			b := act(t, s, "Создать").Booking
			if _, err := db.Exec("UPDATE bookings SET status=? WHERE id=?", tc.status, b.ID); err != nil {
				t.Fatal(err)
			}
			draft(t, s, tc.apartment, tc.in, tc.out, "6500", "Без ограничения")
			_, err := s.Handle(t.Context(), ownerID, "Создать")
			if tc.conflict {
				if !errors.Is(err, domain.ErrConflict) {
					t.Fatalf("expected conflict, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestSessionRestartAndCancel(t *testing.T) {
	s, db, path := fixture(t)
	act(t, s, "Создать бронь")
	act(t, s, "Квартира 1 [1]")
	act(t, s, "18.09.2026 14:00")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	s2 := newTestOwner(db2, ownerID)
	v := act(t, s2, "/start")
	if v.Session == nil || v.Session.Step != "checkout" || v.Session.Draft.CheckIn == 0 {
		t.Fatalf("lost session: %+v", v)
	}
	act(t, s2, "/cancel")
	if d, err := s2.store.Session(t.Context(), ownerID); err != nil || d != nil {
		t.Fatal("cancel did not delete session", err)
	}
}
func TestCancelBooking(t *testing.T) {
	for _, status := range []domain.Status{domain.PendingPayment, domain.Paid, domain.AccessAvailable, domain.AwaitingInspection, domain.Completed} {
		t.Run(string(status), func(t *testing.T) {
			s, db, _ := fixture(t)
			standard(t, s)
			act(t, s, "Создать")
			if _, err := db.Exec("UPDATE bookings SET status=?", status); err != nil {
				t.Fatal(err)
			}
			_, err := s.Handle(t.Context(), ownerID, "/cancel_booking 1")
			if status != domain.PendingPayment {
				if !errors.Is(err, domain.ErrState) {
					t.Fatal("cancellation allowed", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, _ := s.store.Booking(t.Context(), 1)
			if b.Status != domain.PendingPayment {
				t.Fatal("cancelled without confirmation")
			}
			act(t, s, "Да, отменить бронь")
			b, _ = s.store.Booking(t.Context(), 1)
			if b.Status != domain.Cancelled {
				t.Fatal("not cancelled")
			}
		})
	}
}
func TestCancellationRechecksStatus(t *testing.T) {
	s, db, _ := fixture(t)
	standard(t, s)
	act(t, s, "Создать")
	act(t, s, "/cancel_booking 1")
	if _, err := db.Exec("UPDATE bookings SET status='paid'"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Handle(t.Context(), ownerID, "Да, отменить бронь")
	if !errors.Is(err, domain.ErrState) {
		t.Fatal(err)
	}
}
func TestForbidden(t *testing.T) {
	s, _, _ := fixture(t)
	for _, input := range []string{"/start", "Создать бронь", "Бронирования", "/booking 1", "/cancel_booking 1", "Да, отменить бронь", "Создать", "/cancel"} {
		if _, err := s.Handle(t.Context(), 99, input); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s allowed: %v", input, err)
		}
	}
}
func TestConfirmationRevalidates(t *testing.T) {
	s, db, _ := fixture(t)
	standard(t, s)
	if _, err := db.Exec("UPDATE apartments SET is_active=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Handle(t.Context(), ownerID, "Создать"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
}
func TestConcurrentOverlap(t *testing.T) {
	s, db, path := fixture(t)
	standard(t, s)
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	s2 := newTestOwner(db2, 43)
	standard(t, s2)
	results := make(chan error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, svc := range []*Owner{s, s2} {
		wg.Go(func() { <-start; _, err := svc.Handle(t.Context(), svc.ownerID, "Создать"); results <- err })
	}
	close(start)
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, domain.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM bookings").Scan(&n); err != nil || n != 1 {
		t.Fatalf("count=%d err=%v", n, err)
	}
}

func TestCheckInBecomesPastBeforeConfirmation(t *testing.T) {
	s, _, _ := fixture(t)
	draft(t, s, "Квартира 1 [1]", "12.09.2026 14:00", "13.09.2026 12:00", "6500", "1 час")
	s.now = func() time.Time { return time.Date(2026, 9, 12, 11, 1, 0, 0, time.UTC) }
	if _, err := s.Handle(t.Context(), ownerID, "Создать"); !errors.Is(err, domain.ErrPast) {
		t.Fatalf("expected past checkin rejection, got %v", err)
	}
}

func TestActiveApartmentsComeFromStorage(t *testing.T) {
	s, db, _ := fixture(t)
	if _, err := db.Exec("UPDATE apartments SET name='Новое название' WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE apartments SET is_active=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	v := act(t, s, "Создать бронь")
	if len(v.Apartments) != 4 || v.Apartments[0].Name != "Новое название" {
		t.Fatalf("unexpected apartments: %+v", v.Apartments)
	}
	if _, err := s.Handle(t.Context(), ownerID, "Квартира 1 [1]"); !errors.Is(err, domain.ErrChoice) {
		t.Fatal("inactive apartment accepted", err)
	}
	act(t, s, "Новое название [2]")
}
