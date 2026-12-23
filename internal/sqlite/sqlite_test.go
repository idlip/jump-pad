package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"jump-pad/internal/api"
)

// openTest returns a fresh database file for one test. Package sqlitetest
// does the same for other packages, but it imports this one.
func openTest(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestEnsureColumn(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec("CREATE TABLE items (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create table: %v", err)
	}

	if err := EnsureColumn(db, "items", "language", "TEXT"); err != nil {
		t.Fatalf("EnsureColumn: %v", err)
	}
	if err := EnsureColumn(db, "items", "language", "TEXT"); err != nil {
		t.Fatalf("second EnsureColumn: %v", err) // must be safe on every startup
	}

	if _, err := db.Exec("INSERT INTO items (id, language) VALUES ('a', 'go')"); err != nil {
		t.Fatalf("insert after EnsureColumn: %v", err)
	}
}

func TestInsertWithCollisionRetry(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec("CREATE TABLE items (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	insert := func(candidate string) error {
		_, err := db.Exec("INSERT INTO items (id) VALUES (?)", candidate)
		return err
	}

	first, err := InsertWithCollisionRetry("docs", insert)
	if err != nil || first != "docs" {
		t.Fatalf("first = %q, %v", first, err)
	}

	second, err := InsertWithCollisionRetry("docs", insert)
	if err != nil || second != "docs-2" {
		t.Fatalf("second = %q, %v, want docs-2", second, err)
	}
}

func TestQueryRows(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec("CREATE TABLE items (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO items (id) VALUES ('a'), ('b')"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	ids, err := QueryRows(db, "SELECT id FROM items ORDER BY id", func(rows *sql.Rows) (string, error) {
		var id string
		err := rows.Scan(&id)
		return id, err
	})
	if err != nil {
		t.Fatalf("QueryRows: %v", err)
	}
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("QueryRows = %v, want [a b]", ids)
	}
}

func TestWriteWaitsForLock(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec("CREATE TABLE items (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create table: %v", err)
	}

	holder, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("conn: %v", err)
	}
	defer holder.Close()
	if _, err := holder.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("take the write lock: %v", err)
	}

	done := make(chan error)
	go func() {
		_, err := db.Exec("INSERT INTO items (id) VALUES ('a')")
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := holder.ExecContext(context.Background(), "COMMIT"); err != nil {
		t.Fatalf("release the write lock: %v", err)
	}

	if err := <-done; err != nil {
		t.Fatalf("second write = %v, want it to wait for the lock", err)
	}
}

func TestCollisionRetryGivesUp(t *testing.T) {
	_, err := InsertWithCollisionRetry("docs", func(string) error {
		return errors.New("UNIQUE constraint failed: items.id")
	})
	if !errors.Is(err, api.ErrSlugTaken) {
		t.Fatalf("err = %v, want api.ErrSlugTaken", err)
	}
}

func TestClaimVisitStopsAtTheLimit(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec("CREATE TABLE items (id TEXT PRIMARY KEY, visits INTEGER NOT NULL DEFAULT 0, max_visits INTEGER)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO items (id, max_visits) VALUES ('a', 2)"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	for visit, want := range []bool{true, true, false} {
		if claimed, err := ClaimVisit(db, "items", "id", "a"); err != nil || claimed != want {
			t.Fatalf("visit %d = %v, %v, want %v", visit+1, claimed, err, want)
		}
	}
}
