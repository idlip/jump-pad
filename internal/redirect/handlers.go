package redirect

import (
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/valid"
)

// Answer is one redirect as the JSON API shows it, with its full link.
type Answer struct {
	Redirect
	URL string `json:"url"`
}

// createParams are the fields of a create, the same for plain text and JSON.
var createParams = []api.Param{
	{Name: "slug", Required: true, Description: "Wanted short name. A taken name gets a numeric suffix."},
	{Name: "target_url", Required: true, Description: "Full http or https URL to send the visitor to."},
	{Name: "start", Description: valid.StartHelp},
	{Name: "expiry", Description: valid.ExpiryHelp},
	{Name: "max_visits", Description: valid.MaxVisitsHelp, Type: "integer"},
	{Name: "timezone", Description: valid.TimezoneHelp},
}

// slugParam is the slug in the path of a read.
var slugParam = []api.Param{{Name: "slug", Required: true, Description: "The short name in the path."}}

// Routes returns the public routes of this feature. base is the base_url
// setting. The plain routes answer text for curl, and the /api/v1 routes
// answer JSON for programs.
func Routes(db *sql.DB, prefix, base string) []api.Route {
	return []api.Route{{
		Method:  "POST",
		Pattern: "/redirects",
		Access:  api.CreateToken,
		Limited: true,
		Summary: "Create a redirect. Answer 201 with its full URL as plain text and in the Location header.",
		Params:  createParams,
		Handler: createHandler(db, base+prefix),
	}, {
		Method:  "GET",
		Pattern: fmt.Sprintf("%s{slug}", prefix),
		Access:  api.Public,
		Status:  http.StatusFound,
		Summary: "Send a visitor to the target URL of a slug.",
		Params:  slugParam,
		Handler: api.NoStore(lookupHandler(db)),
	}, {
		Method:  "POST",
		Pattern: "/api/v1/redirects",
		Access:  api.CreateToken,
		Limited: true,
		JSON:    true,
		Answer:  Answer{},
		Summary: "Create a redirect. Answer 201 with the redirect as JSON, its url included, and the url in the Location header.",
		Params:  createParams,
		Handler: createJSONHandler(db, base+prefix),
	}, {
		Method:  "GET",
		Pattern: "/api/v1/redirects/{slug}",
		Access:  api.Public,
		JSON:    true,
		Answer:  Answer{},
		Summary: "Answer with one redirect as JSON. An expired one answers 410.",
		Params:  slugParam,
		Handler: api.NoStore(readJSONHandler(db, base+prefix)),
	}}
}

// createJSONHandler stores one redirect and answers 201 with it as JSON.
func createJSONHandler(db *sql.DB, linkPrefix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if err := api.Decode(r, &in); err != nil {
			api.WriteError(w, err)
			return
		}
		slug, err := Create(db, in, time.Now())
		if err != nil {
			api.WriteError(w, err)
			return
		}
		one, err := Get(db, slug)
		if err != nil {
			api.WriteError(w, err)
			return
		}
		api.WriteCreated(w, linkPrefix+slug, Answer{Redirect: one, URL: linkPrefix + slug})
	}
}

// readJSONHandler answers with one live redirect as JSON.
func readJSONHandler(db *sql.DB, linkPrefix string) http.HandlerFunc {
	return api.Handle(func(r *http.Request) (any, int, error) {
		one, err := Lookup(db, r.PathValue("slug"), time.Now(), r.Method != http.MethodHead)
		if err != nil {
			return nil, 0, err
		}
		return Answer{Redirect: one, URL: linkPrefix + one.Slug}, http.StatusOK, nil
	})
}

// createHandler stores one redirect from a form or JSON body, and answers
// with linkPrefix plus the final slug.
func createHandler(db *sql.DB, linkPrefix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in Input
		if err := api.Decode(r, &in); err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}

		slug, err := Create(db, in, time.Now())
		if err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}
		api.WriteLink(w, linkPrefix+slug)
	}
}

// lookupHandler answers 302 to the target URL, or 404 or 410. It is not
// 301, because a browser keeps a 301 forever, and a later edit, remove,
// or expiry would never reach a past visitor.
func lookupHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		one, err := Lookup(db, r.PathValue("slug"), time.Now(), r.Method != http.MethodHead)
		if err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}
		http.Redirect(w, r, one.TargetURL, http.StatusFound)
	}
}
