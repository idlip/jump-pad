package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"jump-pad/internal/api"
)

// call sends one request from remote, with an optional X-Forwarded-For
// value, and returns the recorder.
func call(h http.HandlerFunc, remote, forwardedFor string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "/pastes", nil)
	request.RemoteAddr = remote
	if forwardedFor != "" {
		request.Header.Set("X-Forwarded-For", forwardedFor)
	}
	recorder := httptest.NewRecorder()
	h(recorder, request)
	return recorder
}

// ok is the handler behind the limit.
func ok(w http.ResponseWriter, r *http.Request) {}

func TestOverTheLimitAnswers429(t *testing.T) {
	h := New(2, nil).Wrap(ok, api.WritePlainError)
	for range 2 {
		if code := call(h, "192.0.2.1:1000", "").Code; code != http.StatusOK {
			t.Fatalf("request within the limit = %d, want 200", code)
		}
	}

	over := call(h, "192.0.2.1:1000", "")
	if over.Code != http.StatusTooManyRequests || over.Header().Get("Retry-After") == "" {
		t.Fatalf("request over the limit = %d, Retry-After %q, want 429 with a value", over.Code, over.Header().Get("Retry-After"))
	}
	if code := call(h, "192.0.2.2:1000", "").Code; code != http.StatusOK {
		t.Fatalf("another client = %d, want 200", code)
	}
}

func TestForwardedForCountsOnlyFromATrustedProxy(t *testing.T) {
	proxy := netip.MustParsePrefix("10.0.0.1/32")
	h := New(1, []netip.Prefix{proxy}).Wrap(ok, api.WritePlainError)

	// Behind the trusted proxy, two visitors get one bucket each.
	call(h, "10.0.0.1:1000", "198.51.100.1")
	if code := call(h, "10.0.0.1:1000", "198.51.100.2").Code; code != http.StatusOK {
		t.Fatalf("second visitor behind the proxy = %d, want 200", code)
	}

	// From an untrusted address, a forged header changes nothing.
	call(h, "192.0.2.9:1000", "198.51.100.3")
	if code := call(h, "192.0.2.9:1000", "198.51.100.4").Code; code != http.StatusTooManyRequests {
		t.Fatalf("forged header = %d, want 429", code)
	}
}

func TestIPv6BlockSharesOneLimit(t *testing.T) {
	h := New(1, nil).Wrap(ok, api.WritePlainError)
	call(h, "[2001:db8:1:2::1]:1000", "")
	if code := call(h, "[2001:db8:1:2::ffff]:1000", "").Code; code != http.StatusTooManyRequests {
		t.Fatalf("second address in the same /64 = %d, want 429", code)
	}
}
