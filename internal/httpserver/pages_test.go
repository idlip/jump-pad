package httpserver

import (
	"net/http"
	"strings"
	"testing"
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
