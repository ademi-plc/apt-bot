package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	migrations "apt-bot/migrations/sqlite"
	"github.com/pressly/goose/v3"
	modernsqlite "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "nested", "test ?#.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMigrationsAndSeed(t *testing.T) {
	db := testDB(t)
	for _, table := range []string{"apartments", "apartment_faq", "bookings", "payments", "scheduled_jobs", "dialog_sessions"} {
		var count int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("missing table %s: count=%d err=%v", table, count, err)
		}
	}
	// A second startup must not duplicate or overwrite seed data.
	if _, err := db.Exec("UPDATE apartments SET address = 'Edited' WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM apartments").Scan(&count); err != nil || count != 5 {
		t.Fatalf("seed count=%d err=%v", count, err)
	}
	for id := 1; id <= 5; id++ {
		var name string
		if err := db.QueryRow("SELECT name FROM apartments WHERE id = ?", id).Scan(&name); err != nil || name != fmt.Sprintf("Квартира %d", id) {
			t.Fatalf("seed %d: %q %v", id, name, err)
		}
	}
	var address string
	if err := db.QueryRow("SELECT address FROM apartments WHERE id = 1").Scan(&address); err != nil || address != "Edited" {
		t.Fatalf("seed overwritten: %q %v", address, err)
	}
}

func insertBooking(db *sql.DB, apartmentID int, hash string) (sql.Result, error) {
	return db.Exec(`INSERT INTO bookings
		(apartment_id, check_in_at, check_out_at, amount_cents, currency, invite_token_hash,
		invite_expires_at, payment_expires_at, access_available_at)
		VALUES (?, 2000, 3000, 10000, 'RUB', ?, 1500, 1500, 1900)`, apartmentID, hash)
}

func requireConstraint(t *testing.T, err error, code int) {
	t.Helper()
	var sqliteErr *modernsqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code() != code {
		t.Fatalf("want SQLite constraint %d, got %v", code, err)
	}
}

func TestForeignKeys(t *testing.T) {
	db := testDB(t)
	_, err := insertBooking(db, 999, strings.Repeat("a", 64))
	requireConstraint(t, err, 787) // SQLITE_CONSTRAINT_FOREIGNKEY
	for _, query := range []string{
		"INSERT INTO apartment_faq (apartment_id, question, answer) VALUES (999, 'Q', 'A')",
		"INSERT INTO payments (booking_id, provider, amount_cents, currency) VALUES (999, 'mock', 100, 'RUB')",
		"INSERT INTO scheduled_jobs (booking_id, job_type, scheduled_at) VALUES (999, 'reminder', 2000)",
	} {
		_, err := db.Exec(query)
		requireConstraint(t, err, 787)
	}
	if _, err := insertBooking(db, 1, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DELETE FROM apartments WHERE id = 1")
	requireConstraint(t, err, 787)
}

func TestInviteHashUnique(t *testing.T) {
	db := testDB(t)
	if _, err := insertBooking(db, 1, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	_, err := insertBooking(db, 2, strings.Repeat("a", 64))
	requireConstraint(t, err, 2067) // SQLITE_CONSTRAINT_UNIQUE
	if _, err := insertBooking(db, 2, strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
}

func TestJobUnique(t *testing.T) {
	db := testDB(t)
	for _, hash := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		if _, err := insertBooking(db, 1, hash); err != nil {
			t.Fatal(err)
		}
	}
	query := "INSERT INTO scheduled_jobs (booking_id, job_type, scheduled_at) VALUES (?, ?, 2000)"
	if _, err := db.Exec(query, 1, "reminder"); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(query, 1, "reminder")
	requireConstraint(t, err, 2067)
	if _, err := db.Exec(query, 2, "reminder"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(query, 1, "review"); err != nil {
		t.Fatal(err)
	}
}

func TestPragmasOnReplacementConnection(t *testing.T) {
	db := testDB(t)
	db.SetMaxIdleConns(0)
	for _, tc := range []struct {
		pragma string
		want   int
	}{{"foreign_keys", 1}, {"busy_timeout", 5000}} {
		var got int
		if err := db.QueryRow("PRAGMA " + tc.pragma).Scan(&got); err != nil || got != tc.want {
			t.Fatalf("%s=%d err=%v", tc.pragma, got, err)
		}
	}
	_, err := insertBooking(db, 999, strings.Repeat("a", 64))
	requireConstraint(t, err, 787)
}

func TestBookingStatuses(t *testing.T) {
	db := testDB(t)
	if _, err := insertBooking(db, 1, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"pending_payment", "paid", "access_available", "awaiting_inspection", "completed", "cancelled", "expired"} {
		if _, err := db.Exec("UPDATE bookings SET status = ? WHERE id = 1", status); err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.Exec("UPDATE bookings SET status = 'unknown' WHERE id = 1")
	requireConstraint(t, err, 275) // SQLITE_CONSTRAINT_CHECK
}

func TestMigrationRollback(t *testing.T) {
	db := testDB(t)
	p, err := goose.NewProvider(goose.DialectSQLite3, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "test.sqlite"))
	if db != nil {
		db.Close()
		t.Fatal("unexpected open database")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestUpgradePreservesExistingBookingsAndChildren(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "upgrade.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := goose.NewProvider(goose.DialectSQLite3, db, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := insertBooking(db, 1, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"INSERT INTO payments(booking_id,provider,amount_cents,currency) VALUES(1,'mock',10000,'RUB')",
		"INSERT INTO scheduled_jobs(booking_id,job_type,scheduled_at) VALUES(1,'reminder',2900)",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"bookings", "payments", "scheduled_jobs"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s: %d %v", table, n, err)
		}
	}
	var hash string
	if err := db.QueryRow("SELECT invite_token_hash FROM bookings WHERE id=1").Scan(&hash); err != nil || hash != strings.Repeat("a", 64) {
		t.Fatalf("hash changed: %s %v", hash, err)
	}
	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Fatal("foreign key violation after upgrade")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	_, err = db.Exec("DELETE FROM bookings WHERE id=1")
	requireConstraint(t, err, 787)
	_, err = insertBooking(db, 2, hash)
	requireConstraint(t, err, 2067)
	_, err = db.Exec("INSERT INTO scheduled_jobs(booking_id,job_type,scheduled_at) VALUES(1,'reminder',3000)")
	requireConstraint(t, err, 2067)
	// Existing complete rows can also survive a downgrade and subsequent upgrade.
	if _, err := p.DownTo(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
}
