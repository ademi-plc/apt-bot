package service

import (
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"apt-bot/internal/domain"
	"apt-bot/internal/payment/mock"
	"apt-bot/internal/storage/sqlite"
)

var sections = []domain.AccessSection{domain.AddressSection, domain.CheckinSection, domain.WiFiSection, domain.RulesSection, domain.FAQSection}

func paidAccess(t *testing.T) (*Guest, *sql.DB, *time.Time, domain.Booking, string) {
	t.Helper()
	p, db, path := paymentFixture(t)
	payment := startPayment(t, p)
	r, err := p.ConfirmMock(t.Context(), ownerID, 1, payment.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(*r.Booking.AccessAvailableAt-1, 0)
	g := NewGuest(sqlite.NewOwnerStore(db), ownerID, AccessOptions{BeforeCheckin: 2 * time.Hour, Now: func() time.Time { return now }})
	for _, q := range []string{
		"UPDATE apartments SET address='A1',check_in_instructions='I1',lockbox_code='K1',wifi_ssid='S1',wifi_password='P1',house_rules='R1' WHERE id=1",
		"UPDATE apartments SET address='A2',lockbox_code='K2',wifi_password='P2' WHERE id=2",
		"INSERT INTO apartment_faq(apartment_id,question,answer,sort_order) VALUES(1,'Q1','F1',1),(1,'Q0','F0',0),(2,'Q2','F2',0)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return g, db, &now, r.Booking, path
}
func assertDenied(t *testing.T, g *Guest, user, id int64) {
	t.Helper()
	for _, section := range sections {
		details, err := g.Details(t.Context(), user, id, section)
		if !errors.Is(err, domain.ErrGuestAccess) {
			t.Fatalf("access unexpectedly allowed for section %s", section)
		}
		if details.Address != "" || details.LockboxCode != "" || details.Password != "" || details.Instructions != "" || details.Rules != "" || len(details.FAQ) != 0 {
			t.Fatal("denial returned secret data")
		}
	}
}
func TestAccessBoundaryAndOwnApartment(t *testing.T) {
	g, db, now, b, _ := paidAccess(t)
	before, err := g.Booking(t.Context(), 99, 1)
	if err != nil || before.Status != domain.Paid || before.AccessOpen {
		t.Fatal("premature access")
	}
	assertDenied(t, g, 99, 1)
	*now = time.Unix(*b.AccessAvailableAt, 0)
	// A forged callback cannot even advance another user's booking.
	assertDenied(t, g, 100, 1)
	var status string
	if err := db.QueryRow("SELECT status FROM bookings WHERE id=1").Scan(&status); err != nil || status != "paid" {
		t.Fatal("foreign request changed state")
	}
	open, err := g.Booking(t.Context(), 99, 1)
	if err != nil || open.Status != domain.AccessAvailable || !open.AccessOpen {
		t.Fatal("boundary did not open access", err)
	}
	var updated int64
	if err := db.QueryRow("SELECT updated_at FROM bookings WHERE id=1").Scan(&updated); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	again, err := g.Booking(t.Context(), 99, 1)
	if err != nil || !again.AccessOpen {
		t.Fatal("repeat access failed")
	}
	var after int64
	if err := db.QueryRow("SELECT updated_at FROM bookings WHERE id=1").Scan(&after); err != nil || after != updated {
		t.Fatal("non-idempotent transition")
	}
	for _, section := range sections {
		d, err := g.Details(t.Context(), 99, 1, section)
		if err != nil {
			t.Fatal(err)
		}
		switch section {
		case domain.AddressSection:
			if d.Address != "A1" {
				t.Fatal("wrong apartment address")
			}
		case domain.CheckinSection:
			if d.LockboxCode != "K1" || d.Instructions != "I1" {
				t.Fatal("wrong checkin data")
			}
		case domain.WiFiSection:
			if d.SSID != "S1" || d.Password != "P1" {
				t.Fatal("wrong Wi-Fi")
			}
		case domain.RulesSection:
			if d.Rules != "R1" {
				t.Fatal("wrong rules")
			}
		case domain.FAQSection:
			if len(d.FAQ) != 2 || d.FAQ[0].Answer != "F0" || d.FAQ[1].Answer != "F1" {
				t.Fatal("wrong FAQ or order")
			}
		}
	}
	assertDenied(t, g, 100, 1)
	assertDenied(t, g, 99, 2)
	*now = time.Unix(b.CheckOut, 0)
	assertDenied(t, g, 99, 1)
	if err := db.QueryRow("SELECT status FROM bookings WHERE id=1").Scan(&status); err != nil || status != "access_available" {
		t.Fatal("checkout unexpectedly changed lifecycle")
	}
}
func TestAccessDeniedStatuses(t *testing.T) {
	for _, status := range []string{"pending_payment", "cancelled", "expired", "awaiting_inspection", "completed"} {
		t.Run(status, func(t *testing.T) {
			g, db, now, b, _ := paidAccess(t)
			*now = time.Unix(*b.AccessAvailableAt, 0)
			if _, err := db.Exec("UPDATE bookings SET status=? WHERE id=1", status); err != nil {
				t.Fatal(err)
			}
			assertDenied(t, g, 99, 1)
		})
	}
}
func TestStatusAloneDoesNotGrantAccess(t *testing.T) {
	g, db, _, _, _ := paidAccess(t)
	if _, err := db.Exec("UPDATE bookings SET status='access_available' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	assertDenied(t, g, 99, 1)
}
func TestAccessCalculationAndPolicyFreeze(t *testing.T) {
	p, db, _ := paymentFixture(t)
	configured := NewPayments(sqlite.NewOwnerStore(db), mock.Provider{}, ownerID, AccessOptions{BeforeCheckin: 90 * time.Minute, Now: p.now})
	payment := startPayment(t, configured)
	r, err := configured.ConfirmMock(t.Context(), ownerID, 1, payment.ID)
	if err != nil || r.Booking.AccessAvailableAt == nil || *r.Booking.AccessAvailableAt != r.Booking.CheckIn-5400 {
		t.Fatal("incorrect access timestamp")
	}
	different := NewPayments(sqlite.NewOwnerStore(db), mock.Provider{}, ownerID, AccessOptions{BeforeCheckin: time.Hour, Now: p.now})
	replay, err := different.ConfirmMock(t.Context(), ownerID, 1, payment.ID)
	if err != nil || *replay.Booking.AccessAvailableAt != *r.Booking.AccessAvailableAt {
		t.Fatal("replay changed scheduled access")
	}
}
func TestLegacyPaidBookingAndRestart(t *testing.T) {
	g, db, now, b, path := paidAccess(t)
	if _, err := db.Exec("UPDATE bookings SET access_available_at=NULL WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	before, err := g.Booking(t.Context(), 99, 1)
	if err != nil || before.AccessAvailableAt == nil || *before.AccessAvailableAt != b.CheckIn-7200 || before.AccessOpen {
		t.Fatal("legacy backfill failed")
	}
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	*now = time.Unix(*b.AccessAvailableAt, 0)
	restarted := NewGuest(sqlite.NewOwnerStore(db2), ownerID, AccessOptions{BeforeCheckin: 0, Now: func() time.Time { return *now }})
	open, err := restarted.Booking(t.Context(), 99, 1)
	if err != nil || !open.AccessOpen {
		t.Fatal("restart changed saved access time")
	}
}
func TestConcurrentLazyAccess(t *testing.T) {
	g, _, now, b, path := paidAccess(t)
	*now = time.Unix(*b.AccessAvailableAt, 0)
	db2, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	second := NewGuest(sqlite.NewOwnerStore(db2), ownerID, AccessOptions{BeforeCheckin: 2 * time.Hour, Now: func() time.Time { return *now }})
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, svc := range []*Guest{g, second} {
		wg.Go(func() { _, err := svc.Details(t.Context(), 99, 1, domain.AddressSection); errs <- err })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}
