package sqlitetest

import (
	"context"
	"testing"
)

func TestEveryConnectionSeesTheSameData(t *testing.T) {
	db := Open(t)
	first, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("first conn: %v", err)
	}
	defer first.Close()
	if _, err := first.ExecContext(context.Background(), "CREATE TABLE items (id TEXT)"); err != nil {
		t.Fatalf("create table: %v", err)
	}

	// The first connection stays busy, so the pool opens a second one.
	if _, err := db.Exec("INSERT INTO items (id) VALUES ('a')"); err != nil {
		t.Fatalf("insert on a second connection: %v", err)
	}
}
