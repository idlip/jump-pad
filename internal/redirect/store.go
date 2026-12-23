// Package redirect owns the redirects table: its schema, its store
// functions, and its HTTP handlers.
package redirect

import (
	"database/sql"
	"encoding/json"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/sqlite"
	"jump-pad/internal/valid"
)

// Redirect is one row of the redirects table.
type Redirect struct {
	Slug      string `json:"slug"`
	TargetURL string `json:"target_url"`
	CreatedAt int64  `json:"created_at"`
	valid.Limits
	Visits int64 `json:"visits"`
}

// Input is one create or edit request. The limits stay the raw user
// strings, so valid.ReadLimits runs in one place only.
type Input struct {
	Slug      string      `json:"slug" form:"slug"`
	TargetURL string      `json:"target_url" form:"target_url"`
	Start     string      `json:"start" form:"start"`
	Expiry    string      `json:"expiry" form:"expiry"`
	MaxVisits json.Number `json:"max_visits" form:"max_visits"`
	Timezone  string      `json:"timezone" form:"timezone"`
}

// columns are the stored columns of one row, in the order every SELECT
// and scan uses.
const columns = "slug, target_url, created_at, starts_at, expires_at, max_visits, visits"

// schema is the DDL for this table, run on every startup.
const schema = `
CREATE TABLE IF NOT EXISTS redirects (
	slug        TEXT PRIMARY KEY,
	target_url  TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	expires_at  INTEGER,
	starts_at   INTEGER,
	max_visits  INTEGER,
	visits      INTEGER NOT NULL DEFAULT 0
);
`

// Migrate creates the redirects table, and adds the columns that came
// later to a database that was created before them.
func Migrate(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	for _, column := range [][2]string{
		{"starts_at", "INTEGER"},
		{"max_visits", "INTEGER"},
		{"visits", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := sqlite.EnsureColumn(db, "redirects", column[0], column[1]); err != nil {
			return err
		}
	}
	return nil
}

// Create stores a redirect. A taken slug gets a numeric suffix, and the
// slug that the row landed on comes back.
func Create(db *sql.DB, in Input, now time.Time) (string, error) {
	slug, targetURL, limits, err := check(in, now, false)
	if err != nil {
		return "", err
	}

	return sqlite.InsertWithCollisionRetry(slug, func(candidate string) error {
		_, err := db.Exec(
			"INSERT INTO redirects (slug, target_url, created_at, starts_at, expires_at, max_visits) VALUES (?, ?, ?, ?, ?, ?)",
			candidate, targetURL, now.Unix(), limits.StartsAt, limits.ExpiresAt, limits.MaxVisits,
		)
		return err
	})
}

// Update replaces the row at oldSlug. A new slug is allowed, and a taken
// new slug returns api.ErrSlugTaken instead of a suffixed name, because an
// admin who types a name means that name. The visit count stays, so a
// higher limit opens a used-up row again.
func Update(db *sql.DB, oldSlug string, in Input, now time.Time) error {
	slug, targetURL, limits, err := check(in, now, true)
	if err != nil {
		return err
	}

	result, err := db.Exec(
		"UPDATE redirects SET slug = ?, target_url = ?, starts_at = ?, expires_at = ?, max_visits = ? WHERE slug = ?",
		slug, targetURL, limits.StartsAt, limits.ExpiresAt, limits.MaxVisits, valid.Fold(oldSlug),
	)
	if sqlite.IsUniqueViolation(err) {
		return api.ErrSlugTaken
	}
	if err != nil {
		return err
	}
	return oneRow(result)
}

// Get returns the row as stored, with no limit checked and no visit
// counted. The admin edits a scheduled, expired, or used-up row through
// this function.
func Get(db *sql.DB, slug string) (Redirect, error) {
	one, err := scan(db.QueryRow("SELECT "+columns+" FROM redirects WHERE slug = ?", valid.Fold(slug)))
	if err == sql.ErrNoRows {
		return Redirect{}, api.ErrNotFound
	}
	return one, err
}

// Lookup is what a public visitor gets: Get, then the start and expiry
// checks, then one counted visit when the row has a visit limit. A row
// with no limit is never written to. A request that receives no body, a
// HEAD, passes counted false, and a row with a limit then refuses it.
func Lookup(db *sql.DB, slug string, now time.Time, counted bool) (Redirect, error) {
	one, err := Get(db, slug)
	if err != nil {
		return Redirect{}, err
	}
	if err := valid.Live(one.Limits, now); err != nil {
		return Redirect{}, err
	}
	if one.MaxVisits == nil {
		return one, nil
	}
	if !counted {
		return Redirect{}, api.ErrHeadLimited
	}
	claimed, err := sqlite.ClaimVisit(db, "redirects", "slug", one.Slug)
	if err != nil {
		return Redirect{}, err
	}
	if !claimed {
		return Redirect{}, api.ErrExpired
	}
	one.Visits++
	return one, nil
}

// List returns every row, newest first.
func List(db *sql.DB) ([]Redirect, error) {
	return sqlite.QueryRows(db, "SELECT "+columns+" FROM redirects ORDER BY created_at DESC",
		func(rows *sql.Rows) (Redirect, error) { return scan(rows) })
}

// Delete removes one row.
func Delete(db *sql.DB, slug string) error {
	result, err := db.Exec("DELETE FROM redirects WHERE slug = ?", valid.Fold(slug))
	if err != nil {
		return err
	}
	return oneRow(result)
}

// check validates every field of an input and returns the stored forms.
// Create and Update share it, so the two cannot drift apart.
func check(in Input, now time.Time, editing bool) (slug, targetURL string, limits valid.Limits, err error) {
	if slug, err = valid.Slug(in.Slug); err != nil {
		return "", "", valid.Limits{}, err
	}
	if targetURL, err = valid.TargetURL(in.TargetURL); err != nil {
		return "", "", valid.Limits{}, err
	}
	if limits, err = valid.ReadLimits(in.Start, in.Expiry, in.MaxVisits, now, in.Timezone, editing); err != nil {
		return "", "", valid.Limits{}, err
	}
	return slug, targetURL, limits, nil
}

// scan reads one row in the order of columns.
func scan(row interface{ Scan(...any) error }) (Redirect, error) {
	var one Redirect
	err := row.Scan(&one.Slug, &one.TargetURL, &one.CreatedAt, &one.StartsAt, &one.ExpiresAt, &one.MaxVisits, &one.Visits)
	return one, err
}

// oneRow turns "no row matched" into api.ErrNotFound.
func oneRow(result sql.Result) error {
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return api.ErrNotFound
	}
	return nil
}
