package sqlite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupSnapshot(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.sqlite")
	output := filepath.Join(t.TempDir(), "backup ?#.sqlite")
	db, err := Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if _, err := insertBooking(db, 1, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`UPDATE apartments SET address='Configured address' WHERE id=1`, `INSERT INTO payments(booking_id,provider,amount_cents,currency) VALUES(1,'mock',10000,'RUB')`, `INSERT INTO scheduled_jobs(booking_id,job_type,scheduled_at) VALUES(1,'review_request',4000)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := Backup(t.Context(), source, output); err != nil {
		t.Fatal(err)
	}
	if err := Backup(t.Context(), source, output); err == nil {
		t.Fatal("existing backup overwritten")
	}
	info, err := os.Stat(output)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file permissions")
	}
	copy, err := Open(t.Context(), output)
	if err != nil {
		t.Fatal(err)
	}
	defer copy.Close()
	var integrity string
	if err := copy.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("corrupt backup", err)
	}
	for table, want := range map[string]int{"apartments": 5, "bookings": 1, "payments": 1, "scheduled_jobs": 1} {
		var n int
		if err := copy.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != want {
			t.Fatal("missing snapshot rows", table, err)
		}
	}
	var address string
	if err := copy.QueryRow("SELECT address FROM apartments WHERE id=1").Scan(&address); err != nil || address != "Configured address" {
		t.Fatal("lost configured apartment")
	}
	rows, err := copy.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() || rows.Err() != nil {
		t.Fatal("foreign keys damaged")
	}
}
func TestBackupRejectsMissingSourceAndPreservesOutput(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "existing")
	if err := os.WriteFile(out, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Backup(t.Context(), filepath.Join(dir, "missing"), out); err == nil {
		t.Fatal("missing source accepted")
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != "keep" {
		t.Fatal("overwritten")
	}
}
