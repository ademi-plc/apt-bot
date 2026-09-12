// Package migrations contains the SQLite migrations embedded in the executable.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
