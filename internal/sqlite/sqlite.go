// Package sqlite holds the storage mechanics that every feature package
// shares: opening the file, running migrations, adding a missing column,
// reading rows, and retrying a slug collision. It also carries the driver
// import, so no other package needs it.
package sqlite

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"

	"jump-pad/internal/api"

	_ "modernc.org/sqlite"
)

// maxCollisionSuffix is the last candidate: slug, slug-2, up to slug-20.
const maxCollisionSuffix = 20

// busyTimeout is how long a write waits for the lock of another write,
// in milliseconds. Without it a second writer fails at once with
// "database is locked".
const busyTimeout = 5000

// Open opens the database file in WAL mode, with a busy timeout. A test
// opens a file too, through package sqlitetest, so it runs the same setup.
func Open(path string) (*sql.DB, error) {
	return sql.Open("sqlite", fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(%d)", path, busyTimeout))
}

// Migrate runs each feature migration in order. It is safe on every
// startup, because each step is idempotent.
func Migrate(db *sql.DB, steps ...func(*sql.DB) error) error {
	for _, step := range steps {
		if err := step(db); err != nil {
			return err
		}
	}
	return nil
}

// EnsureColumn adds a column when a table does not have it yet. CREATE
// TABLE IF NOT EXISTS does nothing for a table that already exists, so
// every new column needs this.
func EnsureColumn(db *sql.DB, table, column, ddl string) error {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var id, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&id, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	_, err = db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, ddl))
	return err
}

// QueryRows runs query and collects one value per row with scan. It saves
// every list function the same rows, defer, scan, and error handling.
func QueryRows[T any](db *sql.DB, query string, scan func(*sql.Rows) (T, error), args ...any) ([]T, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var all []T
	for rows.Next() {
		one, err := scan(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return all, rows.Err()
}

// InsertWithCollisionRetry tries base, then base-2 up to base-20, and
// stops at the first candidate that does not hit a UNIQUE collision.
func InsertWithCollisionRetry(base string, insert func(candidate string) error) (string, error) {
	for attempt := 1; attempt <= maxCollisionSuffix; attempt++ {
		candidate := base
		if attempt > 1 {
			candidate = fmt.Sprintf("%s-%d", base, attempt)
		}
		err := insert(candidate)
		if err == nil {
			return candidate, nil
		}
		if !IsUniqueViolation(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("%w: %q and its %d suffixes are all taken", api.ErrSlugTaken, base, maxCollisionSuffix-1)
}

// IsUniqueViolation says whether err is a primary key or unique collision.
func IsUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint")
}

// RandomID returns a 12 character hex id from 6 random bytes.
func RandomID() string {
	raw := make([]byte, 6)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

// ClaimVisit counts one visit to a row that has a visit limit, and reports
// false once the limit is reached. One UPDATE both checks and counts, and
// SQLite runs one write at a time, so two visits can never both take the
// last one. table and key are names from this program, never user input.
func ClaimVisit(db *sql.DB, table, key, name string) (bool, error) {
	result, err := db.Exec(fmt.Sprintf(
		"UPDATE %s SET visits = visits + 1 WHERE %s = ? AND max_visits IS NOT NULL AND visits < max_visits", table, key,
	), name)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}
