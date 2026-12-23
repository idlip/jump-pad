package redirect

import (
	"database/sql"
	"fmt"
	"net/http"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/valid"
)

// Routes returns the public routes of this feature. base is the base_url
// setting. The create route answers with the full URL as plain text,
// because a person with curl reads that answer.
func Routes(db *sql.DB, prefix, base string) []api.Route {
	return []api.Route{{
		Method:  "POST",
		Pattern: "/redirects",
		Access:  api.CreateToken,
		Limited: true,
		Summary: "Create a redirect. Answer 201 with its full URL as plain text and in the Location header.",
		Params: []api.Param{
			{Name: "slug", Required: true, Description: "Wanted short name. A taken name gets a numeric suffix."},
			{Name: "target_url", Required: true, Description: "Full http or https URL to send the visitor to."},
			{Name: "expiry", Description: valid.ExpiryHelp},
			{Name: "timezone", Description: valid.TimezoneHelp},
		},
		Handler: createHandler(db, base+prefix),
	}, {
		Method:  "GET",
		Pattern: fmt.Sprintf("%s{slug}", prefix),
		Access:  api.Public,
		Summary: "Send a visitor to the target URL of a slug.",
		Params:  []api.Param{{Name: "slug", Required: true, Description: "The short name in the path."}},
		Handler: lookupHandler(db),
	}}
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
		one, err := Lookup(db, r.PathValue("slug"), time.Now())
		if err != nil {
			http.Error(w, err.Error(), api.StatusFor(err))
			return
		}
		http.Redirect(w, r, one.TargetURL, http.StatusFound)
	}
}
