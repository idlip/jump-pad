package httpserver

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jump-pad/internal/api"
	"jump-pad/internal/auth"
	"jump-pad/internal/paste"
	"jump-pad/internal/redirect"
	"jump-pad/internal/valid"
)

// The admin session: a cookie that names a session held in memory.
const (
	adminCookie     = "jump_pad_admin"
	sessionLifetime = 12 * time.Hour
	maxSessions     = 64
	loginsPerMinute = 5
)

// adminPage is what the admin page reads: the login form, or the tables.
type adminPage struct {
	pageData
	SignedIn    bool
	Status      int
	StatusText  string
	Error       string
	Redirects   []redirectRow
	Pastes      []pasteRow
	ShowExpired bool
	Sort        string
	Hidden      int
}

// redirectRow is one link in the admin table.
type redirectRow struct {
	redirect.Redirect
	Name      string
	AdminPath string
	URL       string
	Status    int
	Starts    string // when a row that waits for its start goes live
	Created   string
	Expires   string
}

// pasteRow is one paste in the admin table.
type pasteRow struct {
	paste.Paste
	Name      string
	AdminPath string
	URL       string
	Status    int
	Starts    string // when a row that waits for its start goes live
	Created   string
	Expires   string
}

// adminRoutes are the admin pages. The server registers them only when an
// admin token is set, the same as the admin API.
func (s *Server) adminRoutes() []api.Route {
	return []api.Route{{
		Method: "GET", Pattern: "/admin", Access: api.Public, Page: true,
		Summary: "Serve the admin page: the login form, or with a session the tables of every link and paste.",
		Handler: withNoStore(s.adminPage),
	}, {
		Method: "POST", Pattern: "/admin/login", Access: api.AdminToken, Page: true, Status: http.StatusSeeOther,
		Summary: "Start an admin session from the admin token, then answer 303 to the admin page.",
		Params:  []api.Param{{Name: "token", Required: true, Description: "The admin token, as a form field and never in a URL."}},
		Handler: withNoStore(api.LimitBody(1024, s.loginLimiter.Wrap(s.adminLogin, s.pageError))),
	}, {
		Method: "POST", Pattern: "/admin/logout", Access: api.Public, Page: true, Status: http.StatusSeeOther,
		Summary: "End the admin session, then answer 303 to the admin page.",
		Handler: withNoStore(s.adminLogout),
	}}
}

// adminPage serves the login form, or the tables to a signed-in admin.
func (s *Server) adminPage(w http.ResponseWriter, r *http.Request) {
	page := s.adminData(nil)
	if s.signedIn(r) {
		if err := s.fillTables(&page, r, time.Now()); err != nil {
			s.pageError(w, err)
			return
		}
	}
	s.render(w, http.StatusOK, "admin", page)
}

// adminLogin starts a session when the token is right. A wrong token waits
// auth.FailDelay, so online guessing is useless, and shows the form again.
func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
	if !auth.Equal(r.PostFormValue("token"), s.cfg.AdminToken) {
		time.Sleep(auth.FailDelay)
		s.render(w, http.StatusUnauthorized, "admin", s.adminData(api.ErrUnauthorized))
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookie,
		Value:    s.sessions.Create(time.Now()),
		Path:     "/admin",
		MaxAge:   int(sessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.base, "https://"),
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// adminLogout ends the session and clears the cookie.
func (s *Server) adminLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(adminCookie); err == nil {
		s.sessions.Delete(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Path: "/admin", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// signedIn says whether the request carries a live admin session.
func (s *Server) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(adminCookie)
	return err == nil && s.sessions.Valid(cookie.Value, time.Now())
}

// adminData fills the shared fields of the admin page, and the reason of a
// failed login.
func (s *Server) adminData(err error) adminPage {
	page := adminPage{pageData: s.pageData("Admin, jump-pad", "The admin page of this jump-pad.")}
	if err != nil {
		page.Status = api.StatusFor(err)
		page.StatusText = http.StatusText(page.Status)
		page.Error = err.Error()
	}
	return page
}

// fillTables lists every link and paste. Expired rows stay hidden unless
// the expired parameter is set, and the sort parameter picks the order.
func (s *Server) fillTables(page *adminPage, r *http.Request, now time.Time) error {
	redirects, err := redirect.List(s.db)
	if err != nil {
		return err
	}
	pastes, err := paste.List(s.db)
	if err != nil {
		return err
	}
	page.SignedIn = true
	page.ShowExpired = r.URL.Query().Has("expired")
	page.Sort = r.URL.Query().Get("sort")
	if page.Sort != "name" && page.Sort != "expires" {
		page.Sort = "created"
	}

	for _, one := range redirects {
		row := redirectRow{
			Redirect:  one,
			Name:      one.Slug,
			AdminPath: "/admin/redirects/" + url.PathEscape(one.Slug),
			URL:       s.base + s.redirectPrefix + one.Slug,
			Status:    rowStatus(http.StatusFound, one.Limits, one.Visits, now),
			Starts:    whenStarts(one.StartsAt, now),
			Created:   when(one.CreatedAt),
			Expires:   whenExpires(one.ExpiresAt),
		}
		if row.Status == http.StatusGone && !page.ShowExpired {
			page.Hidden++
			continue
		}
		page.Redirects = append(page.Redirects, row)
	}
	for _, one := range pastes {
		row := pasteRow{
			Paste:     one,
			Name:      one.ID,
			AdminPath: "/admin/pastes/" + url.PathEscape(one.ID),
			URL:       paste.ViewPrefix + one.ID,
			Status:    rowStatus(http.StatusOK, one.Limits, one.Visits, now),
			Starts:    whenStarts(one.StartsAt, now),
			Created:   when(one.CreatedAt),
			Expires:   whenExpires(one.ExpiresAt),
		}
		if row.Status == http.StatusGone && !page.ShowExpired {
			page.Hidden++
			continue
		}
		page.Pastes = append(page.Pastes, row)
	}

	sortRows(page.Redirects, page.Sort, func(row redirectRow) (string, *int64) { return row.Slug, row.ExpiresAt })
	sortRows(page.Pastes, page.Sort, func(row pasteRow) (string, *int64) { return row.ID, row.ExpiresAt })
	return nil
}

// sortRows orders rows by name, or by expiry with forever last. The lists
// already come newest first, which is the order for "created".
func sortRows[Row any](rows []Row, by string, key func(Row) (string, *int64)) {
	switch by {
	case "name":
		slices.SortStableFunc(rows, func(a, b Row) int {
			nameA, _ := key(a)
			nameB, _ := key(b)
			return strings.Compare(nameA, nameB)
		})
	case "expires":
		slices.SortStableFunc(rows, func(a, b Row) int {
			_, endA := key(a)
			_, endB := key(b)
			return cmp.Compare(endOrForever(endA), endOrForever(endB))
		})
	}
}

// rowStatus is what a visitor gets from a row now: its live status, 404
// before its start, or 410 after its expiry or its last visit.
func rowStatus(liveStatus int, limits valid.Limits, visits int64, now time.Time) int {
	if limits.MaxVisits != nil && visits >= *limits.MaxVisits {
		return http.StatusGone
	}
	switch valid.Live(limits, now) {
	case api.ErrNotFound:
		return http.StatusNotFound
	case api.ErrExpired:
		return http.StatusGone
	}
	return liveStatus
}

// whenStarts formats a start that is still ahead, or nothing.
func whenStarts(startsAt *int64, now time.Time) string {
	if upcoming(startsAt, now) == nil {
		return ""
	}
	return when(*startsAt)
}

// endOrForever turns "no expiry" into the largest time, so it sorts last.
func endOrForever(expiresAt *int64) int64 {
	if expiresAt == nil {
		return 1<<63 - 1
	}
	return *expiresAt
}

// when formats a unix time in the zone of the server.
func when(unix int64) string {
	return time.Unix(unix, 0).Local().Format("2006-01-02 15:04 MST")
}

// whenExpires formats an expiry, or says forever.
func whenExpires(expiresAt *int64) string {
	if expiresAt == nil {
		return "forever"
	}
	return when(*expiresAt)
}
