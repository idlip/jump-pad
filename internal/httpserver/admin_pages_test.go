package httpserver

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jump-pad/internal/paste"
	"jump-pad/internal/redirect"
)

// withCookie runs one GET with a cookie and returns the recorder.
func withCookie(t *testing.T, h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("GET", path, nil)
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

// logIn posts the admin token and returns the session cookie.
func logIn(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	posted := postForm(t, h, "/admin/login", url.Values{"token": {adminToken}})
	cookies := posted.Result().Cookies()
	if posted.Code != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatalf("login = %d with %d cookies, want 303 and one cookie", posted.Code, len(cookies))
	}
	return cookies[0]
}

func TestAdminLoginStartsAndEndsASession(t *testing.T) {
	h := newAdminServer(t)
	if body := send(t, h, "GET", "/admin", "", "").Body.String(); !strings.Contains(body, `action="/admin/login"`) {
		t.Fatalf("the admin page with no session does not show the login form:\n%s", body)
	}
	if code := postForm(t, h, "/admin/login", url.Values{"token": {"wrong-token-0123456789"}}).Code; code != http.StatusUnauthorized {
		t.Fatalf("login with a wrong token = %d, want 401", code)
	}

	cookie := logIn(t, h)
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/admin" {
		t.Fatalf("session cookie = %+v, want HttpOnly, Secure, SameSite=Strict, Path=/admin", cookie)
	}
	postForm(t, h, "/redirects", url.Values{"slug": {"docs"}, "target_url": {"https://example.com"}})
	if got := withCookie(t, h, "/admin", cookie).Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("admin page Cache-Control = %q, want no-store", got)
	}
	if body := withCookie(t, h, "/admin", cookie).Body.String(); !strings.Contains(body, `<data value="302">`) || !strings.Contains(body, ">docs</a>") {
		t.Fatalf("the signed-in admin page lacks the link table:\n%s", body)
	}

	request := httptest.NewRequest("POST", "/admin/logout", nil)
	request.AddCookie(cookie)
	h.ServeHTTP(httptest.NewRecorder(), request)
	if body := withCookie(t, h, "/admin", cookie).Body.String(); !strings.Contains(body, `action="/admin/login"`) {
		t.Fatal("the session still works after logout")
	}
}

func TestAdminTablesHideExpiredRows(t *testing.T) {
	server := newServer(t, adminConfig())
	h := server.Routes()
	postForm(t, h, "/redirects", url.Values{"slug": {"live"}, "target_url": {"https://example.com"}})
	postForm(t, h, "/redirects", url.Values{"slug": {"gone"}, "target_url": {"https://example.com"}, "expiry": {"1h"}})
	expire(t, server, "redirects", "slug", "gone")
	cookie := logIn(t, h)

	hidden := withCookie(t, h, "/admin", cookie).Body.String()
	if strings.Contains(hidden, ">gone</a>") || !strings.Contains(hidden, "1 expired rows hidden") {
		t.Fatalf("the default view shows the expired row:\n%s", hidden)
	}
	if shown := withCookie(t, h, "/admin?expired=1", cookie).Body.String(); !strings.Contains(shown, `<data value="410">`) {
		t.Fatalf("the expired view lacks the 410 row:\n%s", shown)
	}
}

func TestAdminLoginIsLimited(t *testing.T) {
	h := newAdminServer(t)
	for range loginsPerMinute {
		postForm(t, h, "/admin/login", url.Values{"token": {"wrong-token-0123456789"}})
	}
	if code := postForm(t, h, "/admin/login", url.Values{"token": {adminToken}}).Code; code != http.StatusTooManyRequests {
		t.Fatalf("login past the limit = %d, want 429", code)
	}
}

// postWithCookie runs one form POST with a cookie and returns the recorder.
func postWithCookie(t *testing.T, h http.Handler, path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

func TestAdminEditKeepsTheExpiryAndRefusesATakenName(t *testing.T) {
	server := newServer(t, adminConfig())
	h := server.Routes()
	postForm(t, h, "/redirects", url.Values{"slug": {"docs"}, "target_url": {"https://a.example"}, "expiry": {"1w"}})
	postForm(t, h, "/redirects", url.Values{"slug": {"taken"}, "target_url": {"https://a.example"}})
	before, _ := redirect.Get(server.db, "docs")
	cookie := logIn(t, h)

	form := withCookie(t, h, "/admin/redirects/docs/edit", cookie).Body.String()
	expiry := regexp.MustCompile(`name="expiry"[^>]*value="([^"]*)"`).FindStringSubmatch(form)
	if expiry == nil || expiry[1] == "" {
		t.Fatalf("the edit form does not hold the current expiry:\n%s", form)
	}
	saved := postWithCookie(t, h, "/admin/redirects/docs/edit", url.Values{"slug": {"docs"}, "target_url": {"https://b.example"}, "expiry": {html.UnescapeString(expiry[1])}}, cookie)
	after, _ := redirect.Get(server.db, "docs")
	if saved.Code != http.StatusSeeOther || after.TargetURL != "https://b.example" || *after.ExpiresAt != *before.ExpiresAt {
		t.Fatalf("save = %d, row %+v, want the new target and the same expiry %d", saved.Code, after, *before.ExpiresAt)
	}

	if code := postWithCookie(t, h, "/admin/redirects/docs/edit", url.Values{"slug": {"taken"}, "target_url": {"https://b.example"}}, cookie).Code; code != http.StatusConflict {
		t.Fatalf("rename to a taken slug = %d, want 409", code)
	}
}

func TestAdminAddsAndRemovesOnlyWithASession(t *testing.T) {
	server := newServer(t, adminConfig())
	h := server.Routes()
	cookie := logIn(t, h)

	if code := postWithCookie(t, h, "/admin/pastes/add", url.Values{"slug": {"notes"}, "content": {"hello"}}, cookie).Code; code != http.StatusSeeOther {
		t.Fatalf("add = %d, want 303", code)
	}
	postWithCookie(t, h, "/admin/pastes/notes/remove", nil, nil)
	if _, err := paste.Get(server.db, "notes"); err != nil {
		t.Fatal("a remove with no session removed the row")
	}
	postWithCookie(t, h, "/admin/pastes/notes/remove", nil, cookie)
	if _, err := paste.Get(server.db, "notes"); err == nil {
		t.Fatal("the remove with a session kept the row")
	}
}

func TestAdminTableDoesNotLinkALimitedRow(t *testing.T) {
	server := newServer(t, adminConfig())
	h := server.Routes()
	send(t, h, "POST", "/api/v1/pastes", `{"slug":"secret","content":"only once","max_visits":1}`, "")
	send(t, h, "POST", "/api/v1/pastes", `{"slug":"open","content":"anyone"}`, "")

	body := withCookie(t, h, "/admin", logIn(t, h)).Body.String()
	if strings.Contains(body, `href="/view/secret"`) || !strings.Contains(body, `href="/view/open"`) {
		t.Fatalf("the admin table links a limited row, or not an open one:\n%s", body)
	}
	if one, _ := paste.Get(server.db, "secret"); one.Visits != 0 {
		t.Fatalf("showing the admin table counted %d visits", one.Visits)
	}
}

func TestAdminSavesAnExpiredRowAsItStands(t *testing.T) {
	server := newServer(t, adminConfig())
	h := server.Routes()
	postForm(t, h, "/redirects", url.Values{"slug": {"gone"}, "target_url": {"https://a.example"}, "expiry": {"1h"}})
	expire(t, server, "redirects", "slug", "gone")
	cookie := logIn(t, h)

	form := withCookie(t, h, "/admin/redirects/gone/edit", cookie).Body.String()
	expiry := regexp.MustCompile(`name="expiry"[^>]*value="([^"]*)"`).FindStringSubmatch(form)
	saved := postWithCookie(t, h, "/admin/redirects/gone/edit", url.Values{"slug": {"gone"}, "target_url": {"https://b.example"}, "expiry": {html.UnescapeString(expiry[1])}}, cookie)
	if saved.Code != http.StatusSeeOther {
		t.Fatalf("save of an expired row as loaded = %d %q, want 303", saved.Code, saved.Body.String())
	}
	if one, _ := redirect.Get(server.db, "gone"); one.TargetURL != "https://b.example" {
		t.Fatalf("target after the save = %q", one.TargetURL)
	}
	if code := send(t, h, "GET", "/gone", "", "").Code; code != http.StatusGone {
		t.Fatalf("visit after the save = %d, want the row still expired, 410", code)
	}
}
