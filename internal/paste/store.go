// Package paste owns the pastes table: its schema, its store functions,
// and its HTTP handlers.
package paste

import (
	"database/sql"
	"encoding/json"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/sqlite"
	"jump-pad/internal/valid"
)

// MaxBytes is the size cap for paste content, checked on the server for
// every route that stores content.
const MaxBytes = 500 * 1024

// Paste is one row of the pastes table. A list answer leaves Content
// empty, because a few large pastes would make every page load heavy.
type Paste struct {
	ID        string `json:"id"`
	Content   string `json:"content,omitempty"`
	Language  string `json:"language"`
	CreatedAt int64  `json:"created_at"`
	valid.Limits
	Visits int64 `json:"visits"`
}

// Input is one create or edit request. Slug is optional on create, and a
// random id takes its place.
type Input struct {
	Slug      string      `json:"slug" form:"slug"`
	Content   string      `json:"content" form:"content"`
	Language  string      `json:"language" form:"language"`
	Start     string      `json:"start" form:"start"`
	Expiry    string      `json:"expiry" form:"expiry"`
	MaxVisits json.Number `json:"max_visits" form:"max_visits"`
	Timezone  string      `json:"timezone" form:"timezone"`
}

// schema is the DDL for this table, run on every startup.
const schema = `
CREATE TABLE IF NOT EXISTS pastes (
	id          TEXT PRIMARY KEY,
	content     TEXT NOT NULL,
	created_at  INTEGER NOT NULL,
	expires_at  INTEGER,
	language    TEXT,
	starts_at   INTEGER,
	max_visits  INTEGER,
	visits      INTEGER NOT NULL DEFAULT 0
);
`

// Migrate creates the pastes table, and adds the columns that came later
// to a database that was created before them.
func Migrate(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	for _, column := range [][2]string{
		{"language", "TEXT"},
		{"starts_at", "INTEGER"},
		{"max_visits", "INTEGER"},
		{"visits", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := sqlite.EnsureColumn(db, "pastes", column[0], column[1]); err != nil {
			return err
		}
	}
	return nil
}

// Create stores content under the given slug, or under a random id when
// the slug is empty. It returns the id that the row landed on.
func Create(db *sql.DB, in Input, now time.Time) (string, error) {
	limits, err := check(in, now, false)
	if err != nil {
		return "", err
	}

	base := sqlite.RandomID()
	if in.Slug != "" {
		if base, err = valid.Slug(in.Slug); err != nil {
			return "", err
		}
	}

	return sqlite.InsertWithCollisionRetry(base, func(candidate string) error {
		_, err := db.Exec(
			"INSERT INTO pastes (id, content, created_at, starts_at, expires_at, max_visits, language) VALUES (?, ?, ?, ?, ?, ?, ?)",
			candidate, in.Content, now.Unix(), limits.StartsAt, limits.ExpiresAt, limits.MaxVisits, in.Language,
		)
		return err
	})
}

// Update replaces the row at oldID. A new id is allowed, and a taken new
// id returns api.ErrSlugTaken. The visit count stays, so a higher limit
// opens a used-up row again.
func Update(db *sql.DB, oldID string, in Input, now time.Time) error {
	limits, err := check(in, now, true)
	if err != nil {
		return err
	}
	id, err := valid.Slug(in.Slug)
	if err != nil {
		return err
	}

	result, err := db.Exec(
		"UPDATE pastes SET id = ?, content = ?, language = ?, starts_at = ?, expires_at = ?, max_visits = ? WHERE id = ?",
		id, in.Content, in.Language, limits.StartsAt, limits.ExpiresAt, limits.MaxVisits, valid.Fold(oldID),
	)
	if sqlite.IsUniqueViolation(err) {
		return api.ErrSlugTaken
	}
	if err != nil {
		return err
	}
	return oneRow(result)
}

// Get returns the row as stored, content included, with no limit checked
// and no visit counted. The admin edits a scheduled, expired, or used-up
// row through this function.
func Get(db *sql.DB, id string) (Paste, error) {
	var one Paste
	var language sql.NullString
	err := db.QueryRow(
		"SELECT id, content, created_at, starts_at, expires_at, max_visits, visits, language FROM pastes WHERE id = ?", valid.Fold(id),
	).Scan(&one.ID, &one.Content, &one.CreatedAt, &one.StartsAt, &one.ExpiresAt, &one.MaxVisits, &one.Visits, &language)
	if err == sql.ErrNoRows {
		return Paste{}, api.ErrNotFound
	}
	one.Language = language.String
	return one, err
}

// Lookup is what a public visitor gets: Get, then the start and expiry
// checks, then one counted visit when the row has a visit limit. A row
// with no limit is never written to. A request that receives no body, a
// HEAD, passes counted false, and a row with a limit then refuses it.
func Lookup(db *sql.DB, id string, now time.Time, counted bool) (Paste, error) {
	one, err := Get(db, id)
	if err != nil {
		return Paste{}, err
	}
	if err := valid.Live(one.Limits, now); err != nil {
		return Paste{}, err
	}
	if one.MaxVisits == nil {
		return one, nil
	}
	if !counted {
		return Paste{}, api.ErrHeadLimited
	}
	claimed, err := sqlite.ClaimVisit(db, "pastes", "id", one.ID)
	if err != nil {
		return Paste{}, err
	}
	if !claimed {
		return Paste{}, api.ErrExpired
	}
	one.Visits++
	return one, nil
}

// List returns every row without its content, newest first.
func List(db *sql.DB) ([]Paste, error) {
	return sqlite.QueryRows(db,
		"SELECT id, created_at, starts_at, expires_at, max_visits, visits, language FROM pastes ORDER BY created_at DESC",
		func(rows *sql.Rows) (Paste, error) {
			var one Paste
			var language sql.NullString
			err := rows.Scan(&one.ID, &one.CreatedAt, &one.StartsAt, &one.ExpiresAt, &one.MaxVisits, &one.Visits, &language)
			one.Language = language.String
			return one, err
		})
}

// Delete removes one row.
func Delete(db *sql.DB, id string) error {
	result, err := db.Exec("DELETE FROM pastes WHERE id = ?", valid.Fold(id))
	if err != nil {
		return err
	}
	return oneRow(result)
}

// check validates the fields that Create and Update share, and returns the
// limits.
func check(in Input, now time.Time, editing bool) (valid.Limits, error) {
	if in.Content == "" {
		return valid.Limits{}, api.Invalid("content must not be empty")
	}
	if len(in.Content) > MaxBytes {
		return valid.Limits{}, api.ErrTooLarge
	}
	return valid.ReadLimits(in.Start, in.Expiry, in.MaxVisits, now, in.Timezone, editing)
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
