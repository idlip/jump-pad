package paste

import (
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/valid"
)

// Routes returns the public routes of this feature. base is the base_url
// setting. The create route answers with the full URL of the raw text, and
// the raw route answers with the content, both as plain text for curl.
func Routes(db *sql.DB, prefix, base string) []api.Route {
	return []api.Route{{
		Method:  "POST",
		Pattern: "/pastes",
		Access:  api.CreateToken,
		Limited: true,
		Summary: "Store a paste. Answer 201 with the full URL of its raw text as plain text and in the Location header.",
		Params: []api.Param{
			{Name: "content", Required: true, Description: "The text to store. The cap is 500 KB."},
			{Name: "slug", Description: "Wanted id. A random 12 character id takes its place when this is empty."},
			{Name: "language", Description: "Language hint for syntax highlighting, such as python."},
			{Name: "expiry", Description: valid.ExpiryHelp},
			{Name: "timezone", Description: valid.TimezoneHelp},
		},
		Handler: api.LimitBody(MaxBytes, createHandler(db, base+prefix)),
	}, {
		Method:  "GET",
		Pattern: fmt.Sprintf("%s{id}", prefix),
		Access:  api.Public,
		Summary: "Answer with the raw content of a paste as plain text.",
		Params:  []api.Param{{Name: "id", Required: true, Description: "The paste id in the path."}},
		Handler: rawHandler(db),
	}}
}

// createHandler stores one paste from a form or JSON body, and answers
// with linkPrefix plus the final id.
func createHandler(db *sql.DB, linkPrefix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if err := api.Decode(r, &in); err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}

		id, err := Create(db, in, time.Now())
		if err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}
		api.WriteLink(w, linkPrefix+id)
	}
}

// rawHandler answers with the content as plain text. The language hint
// travels in the X-Paste-Language header.
func rawHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		content, language, err := Lookup(db, r.PathValue("id"), time.Now())
		if err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}
		if language != "" {
			w.Header().Set("X-Paste-Language", language)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte(content))
	}
}
