package redirect

import (
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/sqlite/sqlitetest"
)

// openTest returns a fresh migrated database for one test.
func openTest(t *testing.T) *sql.DB {
	t.Helper()
	db := sqlitetest.Open(t)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestCreateAndLookup(t *testing.T) {
	db := openTest(t)
	now := time.Now()

	slug, err := Create(db, Input{Slug: "docs", TargetURL: "https://example.com"}, now)
	if err != nil || slug != "docs" {
		t.Fatalf("Create = %q, %v", slug, err)
	}

	one, err := Lookup(db, "docs", now, true)
	if err != nil || one.TargetURL != "https://example.com" {
		t.Fatalf("Lookup = %+v, %v", one, err)
	}

	if _, err := Lookup(db, "missing", now, true); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("Lookup(missing) = %v, want api.ErrNotFound", err)
	}
}

func TestCreateCollisionGetsSuffix(t *testing.T) {
	db := openTest(t)
	now := time.Now()

	if _, err := Create(db, Input{Slug: "docs", TargetURL: "https://a.example"}, now); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	slug, err := Create(db, Input{Slug: "docs", TargetURL: "https://b.example"}, now)
	if err != nil || slug != "docs-2" {
		t.Fatalf("second Create = %q, %v, want docs-2", slug, err)
	}
}

func TestGetReturnsExpiredRowAndLookupRefusesIt(t *testing.T) {
	db := openTest(t)
	now := time.Now()

	if _, err := Create(db, Input{Slug: "gone", TargetURL: "https://example.com", Expiry: "1h"}, now); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := Lookup(db, "gone", now.Add(2*time.Hour), true); !errors.Is(err, api.ErrExpired) {
		t.Fatalf("Lookup = %v, want api.ErrExpired", err)
	}
	one, err := Get(db, "gone")
	if err != nil || one.TargetURL != "https://example.com" {
		t.Fatalf("Get = %+v, %v, want the row as stored", one, err)
	}
}

func TestUpdateReplacesEveryField(t *testing.T) {
	db := openTest(t)
	now := time.Now()
	if _, err := Create(db, Input{Slug: "docs", TargetURL: "https://a.example"}, now); err != nil {
		t.Fatalf("Create: %v", err)
	}

	err := Update(db, "docs", Input{Slug: "guide", TargetURL: "https://b.example", Expiry: "1d"}, now)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}

	one, err := Get(db, "guide")
	if err != nil {
		t.Fatalf("Get after rename: %v", err)
	}
	if one.TargetURL != "https://b.example" || one.ExpiresAt == nil {
		t.Fatalf("row after Update = %+v", one)
	}
	if _, err := Get(db, "docs"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("old slug still exists: %v", err)
	}
}

func TestUpdateToTakenSlug(t *testing.T) {
	db := openTest(t)
	now := time.Now()
	for _, slug := range []string{"docs", "notes"} {
		if _, err := Create(db, Input{Slug: slug, TargetURL: "https://example.com"}, now); err != nil {
			t.Fatalf("Create(%s): %v", slug, err)
		}
	}

	err := Update(db, "notes", Input{Slug: "docs", TargetURL: "https://example.com"}, now)
	if !errors.Is(err, api.ErrSlugTaken) {
		t.Fatalf("Update to a taken slug = %v, want api.ErrSlugTaken", err)
	}
}

func TestListAndDelete(t *testing.T) {
	db := openTest(t)
	now := time.Now()
	for _, slug := range []string{"docs", "notes"} {
		if _, err := Create(db, Input{Slug: slug, TargetURL: "https://example.com"}, now); err != nil {
			t.Fatalf("Create(%s): %v", slug, err)
		}
	}

	all, err := List(db)
	if err != nil || len(all) != 2 {
		t.Fatalf("List = %d rows, %v, want 2", len(all), err)
	}

	if err := Delete(db, "docs"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := Delete(db, "docs"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("second Delete = %v, want api.ErrNotFound", err)
	}
}

func TestLookupWaitsForTheStart(t *testing.T) {
	db := openTest(t)
	now := time.Now()
	if _, err := Create(db, Input{Slug: "later", TargetURL: "https://example.com", Start: "1h"}, now); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := Lookup(db, "later", now, true); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("Lookup before the start = %v, want api.ErrNotFound", err)
	}
	if _, err := Lookup(db, "later", now.Add(2*time.Hour), true); err != nil {
		t.Fatalf("Lookup after the start = %v, want the row", err)
	}
	if _, err := Get(db, "later"); err != nil {
		t.Fatalf("Get before the start = %v, want the row for the admin", err)
	}
}

func TestMigrateAddsTheNewColumnsToAnOldDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	if _, err := db.Exec(`CREATE TABLE redirects (slug TEXT PRIMARY KEY, target_url TEXT NOT NULL, created_at INTEGER NOT NULL, expires_at INTEGER)`); err != nil {
		t.Fatalf("seed the old schema: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := Create(db, Input{Slug: "docs", TargetURL: "https://example.com", Start: "1h", MaxVisits: "1"}, time.Now()); err != nil {
		t.Fatalf("Create after Migrate: %v", err)
	}
}

func TestLookupCountsVisitsToTheLimit(t *testing.T) {
	db := openTest(t)
	now := time.Now()
	Create(db, Input{Slug: "twice", TargetURL: "https://example.com", MaxVisits: "2"}, now)
	Create(db, Input{Slug: "open", TargetURL: "https://example.com"}, now)

	for visit, want := range []error{nil, nil, api.ErrExpired} {
		if _, err := Lookup(db, "twice", now, true); !errors.Is(err, want) && err != want {
			t.Fatalf("visit %d = %v, want %v", visit+1, err, want)
		}
	}
	if one, err := Get(db, "twice"); err != nil || one.Visits != 2 {
		t.Fatalf("Get after the limit = %+v, %v, want the row with 2 visits", one, err)
	}

	Lookup(db, "open", now, true)
	if one, _ := Get(db, "open"); one.Visits != 0 {
		t.Fatalf("a row with no limit counted %d visits, want none written", one.Visits)
	}
}

func TestVisitLimitHoldsUnderConcurrentVisits(t *testing.T) {
	db := openTest(t)
	Create(db, Input{Slug: "five", TargetURL: "https://example.com", MaxVisits: "5"}, time.Now())

	var served atomic.Int64
	var wait sync.WaitGroup
	for range 20 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := Lookup(db, "five", time.Now(), true); err == nil {
				served.Add(1)
			}
		}()
	}
	wait.Wait()
	if served.Load() != 5 {
		t.Fatalf("20 visits at once served %d, want exactly 5", served.Load())
	}
}
