package sqlite

import (
	"apt-bot/internal/domain"
	"strings"
	"testing"
)

func TestDepositConstraints(t *testing.T) {
	db := testDB(t)
	if _, err := insertBooking(db, 1, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	query := `INSERT INTO deposits(booking_id,provider,operation_key,amount_cents,currency,status,requested_at,release_deadline_at,created_at,updated_at) VALUES(?,'mock',?,?,'RUB','requested',1000,4000,1000,1000)`
	if _, err := db.Exec(query, 1, "one", 500000); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(query, 1, "two", 500000)
	requireConstraint(t, err, 2067)
	_, err = db.Exec(query, 999, "missing", 500000)
	requireConstraint(t, err, 787)
	for _, set := range []string{"amount_cents=-1", "amount_cents=0", "amount_cents=1.5", "currency='USD'", "authorized_amount_cents=500001", "authorized_amount_cents=-1", "captured_amount_cents=1", "status='captured'"} {
		_, err := db.Exec("UPDATE deposits SET " + set + " WHERE id=1")
		requireConstraint(t, err, 275)
	}
	_, err = db.Exec("DELETE FROM bookings WHERE id=1")
	requireConstraint(t, err, 787)
	var kind string
	if err := db.QueryRow("SELECT typeof(amount_cents) FROM deposits").Scan(&kind); err != nil || kind != "integer" {
		t.Fatal("money storage type")
	}
}
func TestDepositTransactionRollback(t *testing.T) {
	db := testDB(t)
	if _, err := insertBooking(db, 1, strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	store := NewOwnerStore(db)
	err := store.DepositTransaction(t.Context(), func(tx domain.DepositTransaction) error {
		_, err := tx.InsertDeposit(domain.Deposit{BookingID: 1, Provider: "mock", OperationKey: "stable", AmountCents: 100, Currency: "RUB", Status: domain.DepositRequested, ReleaseDeadlineAt: 4000})
		if err != nil {
			return err
		}
		return domain.ErrDeposit
	})
	if err != domain.ErrDeposit {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM deposits").Scan(&n); err != nil || n != 0 {
		t.Fatal("partial transaction committed")
	}
}
