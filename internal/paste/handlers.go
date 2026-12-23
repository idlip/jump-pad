package paste

import (
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/valid"
)

// ViewPrefix is the path before a paste id on the highlighted read page.
const ViewPrefix = "/view/"

// Answer is one paste as the JSON API shows it, with the link to its raw
// text and the link to its read page.
type Answer struct {
	Paste
	URL     string `json:"url"`
	ViewURL string `json:"view_url"`
}

// createParams are the fields of a create, the same for plain text and JSON.
var createParams = []api.Param{
	{Name: "content", Required: true, Description: "The text to store. The cap is 500 KB."},
	{Name: "slug", Description: "Wanted id. A random 12 character id takes its place when this is empty."},
	{Name: "language", Description: "Language hint for syntax highlighting, such as python."},
	{Name: "start", Description: valid.StartHelp},
	{Name: "expiry", Description: valid.ExpiryHelp},
	{Name: "max_visits", Description: valid.MaxVisitsHelp, Type: "integer"},
	{Name: "timezone", Description: valid.TimezoneHelp},
}

// idParam is the paste id in the path of a read.
var idParam = []api.Param{{Name: "id", Required: true, Description: "The paste id in the path."}}

// Routes returns the public routes of this feature. base is the base_url
// setting. The plain routes answer text for curl, and the /api/v1 routes
// answer JSON for programs.
func Routes(db *sql.DB, prefix, base string) []api.Route {
	return []api.Route{{
		Method:  "POST",
		Pattern: "/pastes",
		Access:  api.CreateToken,
		Limited: true,
		Summary: "Store a paste. Answer 201 with the full URL of its raw text as plain text and in the Location header.",
		Params:  createParams,
		Handler: api.LimitBody(MaxBytes, createHandler(db, base+prefix)),
	}, {
		Method:  "GET",
		Pattern: fmt.Sprintf("%s{id}", prefix),
		Access:  api.Public,
		Summary: "Answer with the raw content of a paste as plain text.",
		Params:  idParam,
		Handler: api.NoStore(rawHandler(db)),
	}, {
		Method:  "POST",
		Pattern: "/api/v1/pastes",
		Access:  api.CreateToken,
		Limited: true,
		JSON:    true,
		Answer:  Answer{},
		Summary: "Store a paste. Answer 201 with the paste as JSON, without its content, and its url in the Location header.",
		Params:  createParams,
		Handler: api.LimitBody(MaxBytes, createJSONHandler(db, prefix, base)),
	}, {
		Method:  "GET",
		Pattern: "/api/v1/pastes/{id}",
		Access:  api.Public,
		JSON:    true,
		Answer:  Answer{},
		Summary: "Answer with one paste as JSON, its content included. An expired one answers 410.",
		Params:  idParam,
		Handler: api.NoStore(readJSONHandler(db, prefix, base)),
	}}
}

// answer adds the links of one paste for the JSON API.
func answer(one Paste, prefix, base string) Answer {
	return Answer{Paste: one, URL: base + prefix + one.ID, ViewURL: base + ViewPrefix + one.ID}
}

// createJSONHandler stores one paste and answers 201 with it as JSON. The
// answer leaves the content out, because the client just sent it.
func createJSONHandler(db *sql.DB, prefix, base string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if err := api.Decode(r, &in); err != nil {
			api.WriteError(w, err)
			return
		}
		id, err := Create(db, in, time.Now())
		if err != nil {
			api.WriteError(w, err)
			return
		}
		one, err := Get(db, id)
		if err != nil {
			api.WriteError(w, err)
			return
		}
		one.Content = ""
		created := answer(one, prefix, base)
		api.WriteCreated(w, created.URL, created)
	}
}

// readJSONHandler answers with one live paste as JSON, content included.
func readJSONHandler(db *sql.DB, prefix, base string) http.HandlerFunc {
	return api.Handle(func(r *http.Request) (any, int, error) {
		one, err := Lookup(db, r.PathValue("id"), time.Now(), r.Method != http.MethodHead)
		if err != nil {
			return nil, 0, err
		}
		return answer(one, prefix, base), http.StatusOK, nil
	})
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
		one, err := Lookup(db, r.PathValue("id"), time.Now(), r.Method != http.MethodHead)
		if err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}
		if one.Language != "" {
			w.Header().Set("X-Paste-Language", one.Language)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte(one.Content))
	}
}
