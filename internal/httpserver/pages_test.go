package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jump-pad/internal/config"
)

func TestLandingShowsTheExchangeOfThisServer(t *testing.T) {
	open := send(t, newPublicServer(t, ""), "GET", "/", "", "")
	body := open.Body.String()
	if open.Code != http.StatusOK || !strings.HasPrefix(open.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET / = %d %q", open.Code, open.Header().Get("Content-Type"))
	}
	if !strings.Contains(body, "curl -d content=hello "+testBase+"/pastes") || strings.Contains(body, "X-Auth-Token") {
		t.Fatalf("open server landing lacks the curl line or names a token:\n%s", body)
	}
	if strings.Contains(body, `href="/admin"`) {
		t.Fatal("the admin link shows with no admin token")
	}

	guarded := send(t, newPublicServer(t, "secret"), "GET", "/", "", "").Body.String()
	if !strings.Contains(guarded, `curl -H "X-Auth-Token: $TOKEN"`) {
		t.Fatalf("token server landing lacks the token header:\n%s", guarded)
	}
	if !strings.Contains(send(t, newAdminServer(t), "GET", "/", "", "").Body.String(), `href="/admin"`) {
		t.Fatal("the admin link is missing with an admin token")
	}
}

func TestLandingServesTheLinkForm(t *testing.T) {
	body := send(t, newPublicServer(t, ""), "GET", "/", "", "").Body.String()
	if !strings.Contains(body, `action="/new-redirect"`) || !strings.Contains(body, `name="slug"`) || !strings.Contains(body, `name="expiry"`) {
		t.Fatalf("landing lacks the link form:\n%s", body)
	}
	if !strings.Contains(body, ">jp.example/<") {
		t.Fatalf("landing does not start the short link with the host and no scheme:\n%s", body)
	}
	if !strings.Contains(body, "More options: lasts 1 week") {
		t.Fatalf("landing hides how long a new link lasts:\n%s", body)
	}
}

func TestLinkFormCreatesThenShowsTheLink(t *testing.T) {
	h := newPublicServer(t, "")
	posted := postForm(t, h, "/new-redirect", url.Values{"slug": {"docs"}, "target_url": {"https://example.com"}, "expiry": {"1w"}})
	if posted.Code != http.StatusSeeOther || posted.Header().Get("Location") != "/new-redirect?created=docs" {
		t.Fatalf("post = %d, Location %q", posted.Code, posted.Header().Get("Location"))
	}
	shown := send(t, h, "GET", "/new-redirect?created=docs", "", "").Body.String()
	if !strings.Contains(shown, `data-copy="`+testBase+`/docs"`) || !strings.Contains(shown, `data-share="`+testBase+`/docs"`) {
		t.Fatalf("the page does not offer the new link to copy and share:\n%s", shown)
	}
}

func TestFormKeepsTheValuesOnAnError(t *testing.T) {
	h := newPublicServer(t, "")
	posted := postForm(t, h, "/new-redirect", url.Values{"slug": {"docs"}, "target_url": {"javascript:alert(1)"}})
	body := posted.Body.String()
	if posted.Code != http.StatusBadRequest || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `value="docs"`) {
		t.Fatalf("bad post = %d, want 400 with the reason and the slug kept:\n%s", posted.Code, body)
	}
}

func TestPasteFormKeepsALeadingBlankLine(t *testing.T) {
	posted := postForm(t, newPublicServer(t, ""), "/new-paste", url.Values{"slug": {"bad slug"}, "content": {"\nfirst line"}})
	// A browser drops one newline right after <textarea>, so the page must send two.
	if body := posted.Body.String(); posted.Code != http.StatusBadRequest || !strings.Contains(body, ">\n\nfirst line</textarea") {
		t.Fatalf("bad post = %d, want 400 with the leading blank line kept:\n%s", posted.Code, body)
	}
}

func TestPasteFormGoesToTheReadPage(t *testing.T) {
	posted := postForm(t, newPublicServer(t, ""), "/new-paste", url.Values{"content": {"hello"}, "slug": {"notes"}})
	if posted.Code != http.StatusSeeOther || posted.Header().Get("Location") != "/view/notes?created=1" {
		t.Fatalf("post = %d, Location %q", posted.Code, posted.Header().Get("Location"))
	}
}

func TestFormNeedsTheCreateToken(t *testing.T) {
	h := newPublicServer(t, "secret")
	form := url.Values{"content": {"hello"}}
	if code := postForm(t, h, "/new-paste", form).Code; code != http.StatusUnauthorized {
		t.Fatalf("post with no token = %d, want 401", code)
	}
	form.Set("token", "secret")
	if code := postForm(t, h, "/new-paste", form).Code; code != http.StatusSeeOther {
		t.Fatalf("post with the token = %d, want 303", code)
	}
}

func TestFormRefusesAPostFromAnotherSite(t *testing.T) {
	request := httptest.NewRequest("POST", "/new-paste", strings.NewReader("content=hello"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	recorder := httptest.NewRecorder()
	newPublicServer(t, "").ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("cross-site post = %d %q, want 403 as a page", recorder.Code, recorder.Header().Get("Content-Type"))
	}
	if body := recorder.Body.String(); !strings.Contains(body, "This form came from another site") {
		t.Fatalf("the 403 page does not say what happened in plain words:\n%s", body)
	}
}

func TestReadPageShowsThePasteEscaped(t *testing.T) {
	h := newPublicServer(t, "")
	postForm(t, h, "/pastes", url.Values{"slug": {"notes"}, "content": {"<script>alert(1)</script>"}, "language": {"html"}})

	read := send(t, h, "GET", "/view/notes", "", "")
	body := read.Body.String()
	if read.Code != http.StatusOK || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") || strings.Contains(body, "<script>alert(1)") {
		t.Fatalf("read page = %d, want the text escaped:\n%s", read.Code, body)
	}
	if !strings.Contains(body, `<data value="200">`) || !strings.Contains(body, "X-Paste-Language: html") {
		t.Fatalf("read page lacks the exchange:\n%s", body)
	}
	created := send(t, h, "GET", "/view/notes?created=1", "", "").Body.String()
	if !strings.Contains(created, `data-copy="`+testBase+`/pastes/notes"`) || !strings.Contains(created, `data-share="`+testBase+`/pastes/notes"`) {
		t.Fatalf("the page after a create does not offer the link to copy and share:\n%s", created)
	}
}

func TestReadPageOfAGonePasteShowsNoContent(t *testing.T) {
	server := newServer(t, config.Config{BaseURL: testBase, PastePrefix: "/pastes/"})
	h := server.Routes()
	postForm(t, h, "/pastes", url.Values{"slug": {"stale"}, "content": {"secret words"}, "expiry": {"1h"}})
	expire(t, server, "pastes", "id", "stale")

	gone := send(t, h, "GET", "/view/stale", "", "")
	if gone.Code != http.StatusGone || strings.Contains(gone.Body.String(), "secret words") || !strings.Contains(gone.Body.String(), "This text has expired") {
		t.Fatalf("expired read page = %d, want 410 that says so in plain words, with no content:\n%s", gone.Code, gone.Body.String())
	}
	if code := send(t, h, "GET", "/view/missing", "", "").Code; code != http.StatusNotFound {
		t.Fatalf("missing read page = %d, want 404", code)
	}
}
