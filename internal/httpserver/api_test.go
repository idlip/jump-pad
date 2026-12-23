package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jump-pad/internal/config"
)

// decodeJSON reads a JSON answer into a map, and fails when the answer is
// not JSON.
func decodeJSON(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("Content-Type = %q, want JSON, body %q", recorder.Header().Get("Content-Type"), recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer %q is not a JSON object: %v", recorder.Body.String(), err)
	}
	return body
}

func TestAPIRoundTrip(t *testing.T) {
	h := newPublicServer(t, "")

	created := send(t, h, "POST", "/api/v1/redirects", `{"slug":"docs","target_url":"https://example.com"}`, "")
	link := testBase + "/docs"
	body := decodeJSON(t, created)
	if created.Code != http.StatusCreated || created.Header().Get("Location") != link || body["url"] != link || body["target_url"] != "https://example.com" {
		t.Fatalf("create redirect = %d, Location %q, %v", created.Code, created.Header().Get("Location"), body)
	}
	if read := decodeJSON(t, send(t, h, "GET", "/api/v1/redirects/docs", "", "")); read["slug"] != "docs" || read["url"] != link {
		t.Fatalf("read redirect = %v", read)
	}

	created = send(t, h, "POST", "/api/v1/pastes", `{"slug":"notes","content":"hello","language":"go"}`, "")
	body = decodeJSON(t, created)
	if created.Code != http.StatusCreated || body["url"] != testBase+"/pastes/notes" || body["view_url"] != testBase+"/view/notes" || body["content"] != nil {
		t.Fatalf("create paste = %d, %v, want links and no content", created.Code, body)
	}
	if read := decodeJSON(t, send(t, h, "GET", "/api/v1/pastes/notes", "", "")); read["content"] != "hello" || read["language"] != "go" {
		t.Fatalf("read paste = %v", read)
	}
}

func TestOpenAPIDescribesTheRunningServer(t *testing.T) {
	public := decodeJSON(t, send(t, newPublicServer(t, ""), "GET", "/api/v1/openapi.json", "", ""))
	paths := public["paths"].(map[string]any)
	if public["openapi"] != "3.1.0" || paths["/api/v1/redirects"] == nil {
		t.Fatalf("document = %v, want OpenAPI 3.1 with the v1 routes", public)
	}
	if paths["/admin/api/items"] != nil {
		t.Fatal("the admin routes appear with no admin token")
	}

	admin := decodeJSON(t, send(t, newAdminServer(t), "GET", "/api/v1/openapi.json", "", ""))
	if admin["paths"].(map[string]any)["/admin/api/items"] == nil {
		t.Fatal("the admin routes are missing with an admin token")
	}
}

func TestAPITakesTheTokenFromTheHeaderOnly(t *testing.T) {
	h := newPublicServer(t, "secret")
	inQuery := send(t, h, "POST", "/api/v1/pastes?token=secret", `{"content":"hello"}`, "")
	if inQuery.Code != http.StatusUnauthorized || decodeJSON(t, inQuery)["error"] == nil {
		t.Fatalf("token in the query = %d %q, want 401 as JSON", inQuery.Code, inQuery.Body.String())
	}
	if code := send(t, h, "POST", "/api/v1/pastes", `{"content":"hello"}`, "secret").Code; code != http.StatusCreated {
		t.Fatalf("token in the header = %d, want 201", code)
	}
}

func TestAPIErrorsAreJSON(t *testing.T) {
	cfg := config.Defaults()
	cfg.BaseURL = testBase
	cfg.CreateLimit = 1
	server := newServer(t, cfg)
	h := server.Routes()

	send(t, h, "POST", "/api/v1/pastes", `{"slug":"stale","content":"old"}`, "")
	expire(t, server, "pastes", "id", "stale")
	limited := send(t, h, "POST", "/api/v1/pastes", `{"content":"one too many"}`, "")

	for name, one := range map[string]struct {
		recorder *httptest.ResponseRecorder
		status   int
	}{
		"missing":  {send(t, h, "GET", "/api/v1/redirects/missing", "", ""), http.StatusNotFound},
		"expired":  {send(t, h, "GET", "/api/v1/pastes/stale", "", ""), http.StatusGone},
		"too many": {limited, http.StatusTooManyRequests},
	} {
		if one.recorder.Code != one.status || decodeJSON(t, one.recorder)["error"] == nil {
			t.Errorf("%s = %d %q, want %d with a JSON error", name, one.recorder.Code, one.recorder.Body.String(), one.status)
		}
	}
	if limited.Header().Get("Retry-After") == "" {
		t.Error("429 has no Retry-After header")
	}
}

func TestScheduledLinkAnswers404UntilItsStart(t *testing.T) {
	server := newServer(t, adminConfig())
	h := server.Routes()
	created := decodeJSON(t, send(t, h, "POST", "/api/v1/redirects", `{"slug":"later","target_url":"https://example.com","start":"1h"}`, ""))
	if created["starts_at"] == nil {
		t.Fatalf("create answer = %v, want starts_at", created)
	}
	if code := send(t, h, "GET", "/later", "", "").Code; code != http.StatusNotFound {
		t.Fatalf("visit before the start = %d, want 404", code)
	}
	if code := send(t, h, "GET", "/api/v1/redirects/later", "", "").Code; code != http.StatusNotFound {
		t.Fatalf("API read before the start = %d, want 404", code)
	}

	if _, err := server.db.Exec("UPDATE redirects SET starts_at = ? WHERE slug = 'later'", time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatalf("move the start into the past: %v", err)
	}
	if code := send(t, h, "GET", "/later", "", "").Code; code != http.StatusFound {
		t.Fatalf("visit after the start = %d, want 302", code)
	}
}

func TestOneTimePasteReadsOnce(t *testing.T) {
	h := newPublicServer(t, "")
	created := send(t, h, "POST", "/api/v1/pastes", `{"slug":"secret","content":"only once","max_visits":1}`, "")
	if body := decodeJSON(t, created); created.Code != http.StatusCreated || body["max_visits"] != float64(1) {
		t.Fatalf("create = %d %v, want 201 with max_visits 1", created.Code, body)
	}
	if first := send(t, h, "GET", "/pastes/secret", "", ""); first.Code != http.StatusOK || first.Body.String() != "only once" {
		t.Fatalf("first read = %d %q", first.Code, first.Body.String())
	}
	if second := send(t, h, "GET", "/pastes/secret", "", ""); second.Code != http.StatusGone || strings.Contains(second.Body.String(), "only once") {
		t.Fatalf("second read = %d %q, want 410 with no content", second.Code, second.Body.String())
	}
}

func TestHeadNeitherSpendsNorReadsALimitedRow(t *testing.T) {
	h := newPublicServer(t, "")
	send(t, h, "POST", "/api/v1/pastes", `{"slug":"secret","content":"only once","max_visits":1}`, "")
	send(t, h, "POST", "/api/v1/redirects", `{"slug":"hidden","target_url":"https://example.com/private","max_visits":1}`, "")
	send(t, h, "POST", "/api/v1/pastes", `{"slug":"open","content":"anyone"}`, "")

	for _, path := range []string{"/pastes/secret", "/view/secret", "/api/v1/pastes/secret", "/hidden", "/api/v1/redirects/hidden"} {
		head := send(t, h, "HEAD", path, "", "")
		if head.Code != http.StatusMethodNotAllowed || head.Header().Get("Location") != "" {
			t.Fatalf("HEAD %s = %d, Location %q, want 405 and no target", path, head.Code, head.Header().Get("Location"))
		}
	}
	if code := send(t, h, "HEAD", "/pastes/open", "", "").Code; code != http.StatusOK {
		t.Fatalf("HEAD on a row with no limit = %d, want 200", code)
	}
	if read := send(t, h, "GET", "/pastes/secret", "", ""); read.Body.String() != "only once" {
		t.Fatalf("GET after the HEADs = %d %q, want the one visit unspent", read.Code, read.Body.String())
	}
}

func TestPublicReadsStayOutOfCaches(t *testing.T) {
	h := newPublicServer(t, "")
	send(t, h, "POST", "/api/v1/pastes", `{"slug":"notes","content":"hello"}`, "")
	send(t, h, "POST", "/api/v1/redirects", `{"slug":"docs","target_url":"https://example.com"}`, "")
	for _, path := range []string{"/pastes/notes", "/view/notes", "/api/v1/pastes/notes", "/docs", "/api/v1/redirects/docs"} {
		if got := send(t, h, "GET", path, "", "").Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", path, got)
		}
	}
}
