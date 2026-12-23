package httpserver

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/paste"
	"jump-pad/internal/redirect"
)

// adminKind is one table the admin edits: how to read a row into form
// values, how to save a form, and how to remove a row.
type adminKind struct {
	path    string // the path segment, such as "redirects"
	noun    string // the word on the page, such as "link"
	key     string // the name of the row key, such as "slug"
	maxBody int64
	load    func(name string) (url.Values, *int64, error)
	save    func(name string, r *http.Request) error // an empty name adds a row
	remove  func(name string) error
}

// adminEditPage is what the add and edit form reads.
type adminEditPage struct {
	pageData
	Noun       string
	Action     string
	Name       string // the row being edited; empty when adding
	Values     url.Values
	Current    string // the expiry the row holds now, for the hint
	Status     int
	StatusText string
	Error      string
	Languages  []option
}

// adminKinds lists the two tables.
func (s *Server) adminKinds() []adminKind {
	return []adminKind{{
		path: "redirects", noun: "link", key: "slug", maxBody: 4096,
		load: func(name string) (url.Values, *int64, error) {
			one, err := redirect.Get(s.db, name)
			return url.Values{"slug": {one.Slug}, "target_url": {one.TargetURL}, "start": {timeValue(upcoming(one.StartsAt, time.Now()))}, "max_visits": {countValue(one.MaxVisits)}}, one.ExpiresAt, err
		},
		save: func(name string, r *http.Request) error {
			var in redirect.Input
			if err := api.Decode(r, &in); err != nil {
				return err
			}
			if name == "" {
				_, err := redirect.Create(s.db, in, time.Now())
				return err
			}
			return redirect.Update(s.db, name, in, time.Now())
		},
		remove: func(name string) error { return redirect.Delete(s.db, name) },
	}, {
		path: "pastes", noun: "paste", key: "id", maxBody: paste.MaxBytes + 4096,
		load: func(name string) (url.Values, *int64, error) {
			one, err := paste.Get(s.db, name)
			return url.Values{"slug": {one.ID}, "content": {one.Content}, "language": {one.Language}, "start": {timeValue(upcoming(one.StartsAt, time.Now()))}, "max_visits": {countValue(one.MaxVisits)}}, one.ExpiresAt, err
		},
		save: func(name string, r *http.Request) error {
			var in paste.Input
			if err := api.Decode(r, &in); err != nil {
				return err
			}
			if name == "" {
				_, err := paste.Create(s.db, in, time.Now())
				return err
			}
			return paste.Update(s.db, name, in, time.Now())
		},
		remove: func(name string) error { return paste.Delete(s.db, name) },
	}}
}

// adminFormRoutes are the add, edit, and remove routes of both tables.
// Each needs a session, and each keeps out of the browser cache.
func (s *Server) adminFormRoutes() []api.Route {
	var routes []api.Route
	for _, kind := range s.adminKinds() {
		base := "/admin/" + kind.path
		one := fmt.Sprintf("%s/{%s}", base, kind.key)
		routes = append(
			routes,
			s.adminRoute("GET", base+"/add", "Serve the form that adds a "+kind.noun+".", s.editForm(kind, false)),
			s.adminRoute("POST", base+"/add", "Add a "+kind.noun+" from the form, then answer 303 to the admin page.", api.LimitBody(kind.maxBody, s.saveForm(kind, false))),
			s.adminRoute("GET", one+"/edit", "Serve the form that edits a "+kind.noun+", filled with the row as stored.", s.editForm(kind, true)),
			s.adminRoute("POST", one+"/edit", "Replace a "+kind.noun+" from the form, then answer 303 to the admin page.", api.LimitBody(kind.maxBody, s.saveForm(kind, true))),
			s.adminRoute("POST", one+"/remove", "Remove a "+kind.noun+", then answer 303 to the admin page.", s.removeRow(kind)),
		)
	}
	return routes
}

// adminRoute describes one admin page route behind a session.
func (s *Server) adminRoute(method, pattern, summary string, h http.HandlerFunc) api.Route {
	route := api.Route{Method: method, Pattern: pattern, Access: api.AdminToken, Page: true, Summary: summary, Handler: api.NoStore(s.requireSession(h))}
	if method == "POST" {
		route.Status = http.StatusSeeOther
	}
	return route
}

// requireSession sends a visitor with no admin session to the login form,
// and changes nothing.
func (s *Server) requireSession(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.signedIn(r) {
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
			return
		}
		h(w, r)
	}
}

// editForm serves the add form, or the edit form filled with the row. The
// expiry field holds the current expiry with its offset, so a save that
// leaves it alone keeps it.
func (s *Server) editForm(kind adminKind, editing bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := ""
		values := url.Values{}
		var expiresAt *int64
		if editing {
			name = r.PathValue(kind.key)
			var err error
			if values, expiresAt, err = kind.load(name); err != nil {
				s.pageError(w, err)
				return
			}
			values.Set("expiry", timeValue(expiresAt))
		}
		s.render(w, http.StatusOK, "admin-edit", s.editPage(kind, name, values, whenExpires(expiresAt), nil))
	}
}

// saveForm adds or replaces a row. An error shows the form again with the
// values sent and the reason, a taken name answering 409.
func (s *Server) saveForm(kind adminKind, editing bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := ""
		if editing {
			name = r.PathValue(kind.key)
		}
		err := kind.save(name, r)
		if err == nil {
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
			return
		}
		s.render(w, api.StatusFor(err), "admin-edit", s.editPage(kind, name, r.PostForm, r.PostFormValue("expiry"), err))
	}
}

// removeRow removes one row and returns to the admin page.
func (s *Server) removeRow(kind adminKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := kind.remove(r.PathValue(kind.key)); err != nil {
			s.pageError(w, err)
			return
		}
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	}
}

// editPage fills the add and edit form.
func (s *Server) editPage(kind adminKind, name string, values url.Values, current string, err error) adminEditPage {
	action := "/admin/" + kind.path + "/add"
	title := "Add a " + kind.noun
	if name != "" {
		action = "/admin/" + kind.path + "/" + url.PathEscape(name) + "/edit"
		title = "Edit " + name
	}
	page := adminEditPage{
		pageData:  s.pageData(title+", jump-pad", "The admin form of this jump-pad."),
		Noun:      kind.noun,
		Action:    action,
		Name:      name,
		Values:    values,
		Current:   current,
		Languages: languages,
	}
	if err != nil {
		page.Status = api.StatusFor(err)
		page.StatusText = http.StatusText(page.Status)
		page.Error = err.Error()
	}
	return page
}

// timeValue writes a stored time in RFC 3339 with its offset, so a form
// that sends it back unchanged keeps the same time in any zone. No time
// gives an empty field.
func timeValue(unix *int64) string {
	if unix == nil {
		return ""
	}
	return time.Unix(*unix, 0).Local().Format(time.RFC3339)
}

// upcoming keeps a start that is still ahead. A start that has passed
// means the same as no start, and a form must not send a past time back.
func upcoming(startsAt *int64, now time.Time) *int64 {
	if startsAt == nil || *startsAt <= now.Unix() {
		return nil
	}
	return startsAt
}

// countValue writes a stored visit limit, or nothing for no limit.
func countValue(limit *int64) string {
	if limit == nil {
		return ""
	}
	return strconv.FormatInt(*limit, 10)
}
