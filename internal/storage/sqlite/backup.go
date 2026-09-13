package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// Backup uses SQLite VACUUM INTO for a consistent snapshot, even with an active writer.
// The reserved empty output file is allowed by SQLite; O_EXCL prevents overwriting.
// Use a trusted output directory. The backup contains apartment secrets and guest IDs.
func Backup(ctx context.Context, source, output string) (err error) {
	if output == "" {
		return fmt.Errorf("backup output is required")
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return fmt.Errorf("invalid backup output path")
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return fmt.Errorf("invalid database path")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("source database must be an existing regular file")
	}
	u := url.URL{Scheme: "file", Path: abs}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return fmt.Errorf("cannot open backup source")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	file, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("cannot create backup: output must not exist and directory must be writable")
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(output)
		return fmt.Errorf("cannot close backup output")
	}
	defer func() {
		if err != nil {
			_ = os.Remove(output)
		}
	}()
	if _, err = db.ExecContext(ctx, "VACUUM main INTO ?", output); err != nil {
		return fmt.Errorf("SQLite snapshot failed (%T)", err)
	}
	// Flush the completed snapshot before reporting success.
	f, err := os.OpenFile(output, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("cannot open completed backup")
	}
	err = f.Sync()
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("cannot flush backup")
	}
	return nil
}
