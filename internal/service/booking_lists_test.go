package service

import (
	"apt-bot/internal/domain"
	"errors"
	"fmt"
	"testing"
)

func TestOwnerBookingLists(t *testing.T) {
	o, db, _ := fixture(t)
	statuses := []domain.Status{domain.PendingPayment, domain.Paid, domain.AccessAvailable, domain.AwaitingInspection, domain.Completed, domain.Cancelled, domain.Expired}
	for _, status := range statuses {
		for i := 0; i < 12; i++ {
			if _, err := db.Exec(`INSERT INTO bookings(apartment_id,check_in_at,check_out_at,amount_cents,currency,status) VALUES(1,2000,3000,100,'RUB',?)`, status); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		label, command string
		want           map[domain.Status]bool
	}{
		{"📅 Бронирования", "/bookings", map[domain.Status]bool{domain.PendingPayment: true, domain.Paid: true, domain.AccessAvailable: true}},
		{"🧹 Ожидают проверки", "/inspections", map[domain.Status]bool{domain.AwaitingInspection: true}},
		{"📚 История", "/history", map[domain.Status]bool{domain.Completed: true, domain.Cancelled: true, domain.Expired: true}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if _, err := o.Handle(t.Context(), 99, tc.label); !errors.Is(err, domain.ErrForbidden) {
				t.Fatal("guest list access")
			}
			if _, err := o.Handle(t.Context(), 99, tc.command+" 10"); !errors.Is(err, domain.ErrForbidden) {
				t.Fatal("guest pagination access")
			}
			seen := map[int64]bool{}
			offset := 0
			for {
				input := tc.label
				if offset > 0 {
					input = fmt.Sprintf("%s %d", tc.command, offset)
				}
				v := act(t, o, input)
				if len(v.Bookings) > 10 {
					t.Fatal("page too large")
				}
				for _, b := range v.Bookings {
					if !tc.want[b.Status] || seen[b.ID] {
						t.Fatal("incorrect filtering or duplicate")
					}
					seen[b.ID] = true
					card := act(t, o, fmt.Sprintf("/booking %d", b.ID))
					if card.Booking.ID != b.ID {
						t.Fatal("card inaccessible")
					}
				}
				if len(v.Bookings) < 10 {
					break
				}
				offset += 10
			}
			if len(seen) != 12*len(tc.want) {
				t.Fatal("missing records")
			}
			if _, err := o.Handle(t.Context(), ownerID, tc.command+" -1"); !errors.Is(err, domain.ErrChoice) {
				t.Fatal("negative offset accepted")
			}
		})
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM bookings").Scan(&count); err != nil || count != 84 {
		t.Fatal("records deleted")
	}
}
