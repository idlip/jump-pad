package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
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
