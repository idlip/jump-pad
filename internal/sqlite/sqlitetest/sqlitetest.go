// Package sqlitetest opens a database for a test. It lives apart from
// package sqlite, so the testing package stays out of the server binary.
package sqlitetest

import (
	"database/sql"
	"path/filepath"
	"testing"

	"jump-pad/internal/sqlite"
)

// Open opens a fresh database file in a temporary directory, with the same
// settings as the server. Every connection of the pool sees the same data,
// and the file goes away when the test ends.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
