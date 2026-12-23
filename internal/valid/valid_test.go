package valid

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"jump-pad/internal/api"
)

func TestSlug(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"MyLink", "mylink", false},
		{"my-link_2", "my-link_2", false},
		{"has space", "", true},
		{"has/slash", "", true},
		{"pastes", "", true},
		{"admin", "", true},
		{"", "", true},
	}

	for _, one := range cases {
		got, err := Slug(one.in)
		if one.wantErr {
			if err == nil {
				t.Errorf("Slug(%q): want an error, got nil", one.in)
			} else if !errors.Is(err, api.ErrInvalid) {
				t.Errorf("Slug(%q) error = %v, want it to wrap api.ErrInvalid", one.in, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("Slug(%q): unexpected error: %v", one.in, err)
			continue
		}
		if got != one.want {
			t.Errorf("Slug(%q) = %q, want %q", one.in, got, one.want)
		}
	}
}

func TestTargetURL(t *testing.T) {
	cases := []struct {
		in      string
		wantErr bool
	}{
		{"https://example.com", false},
		{"http://localhost:8080/x", false},
		{"https://192.168.1.1", false},
		{"https://idlip", true},       // no dot, not an IP, not localhost
		{"javascript:alert(1)", true}, // not http or https
		{"not a url", true},
		{"", true},
	}

	for _, one := range cases {
		_, err := TargetURL(one.in)
		if one.wantErr && err == nil {
			t.Errorf("TargetURL(%q): want an error, got nil", one.in)
		}
		if !one.wantErr && err != nil {
			t.Errorf("TargetURL(%q): unexpected error: %v", one.in, err)
		}
	}
}

func TestExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if at, err := Expiry("", now, ""); err != nil || at != nil {
		t.Fatalf(`Expiry("") = %v, %v, want nil, nil`, at, err)
	}

	got, err := Expiry("2027-06-15", now, "")
	if err != nil {
		t.Fatalf("Expiry: %v", err)
	}
	want := time.Date(2027, 6, 16, 0, 0, 0, 0, time.UTC).Unix() // the end of 15 June
	if got == nil || *got != want {
		t.Fatalf("Expiry(2027-06-15) = %v, want %d", got, want)
	}

	if _, _, err := Lifetime("", "2020-01-01", now, "", false); err == nil {
		t.Fatal("a create with a past expiry: want an error, got nil")
	}
	if _, expiresAt, err := Lifetime("", "2020-01-01", now, "", true); err != nil || expiresAt == nil {
		t.Fatalf("an edit that keeps a past expiry = %v, %v, want it kept", expiresAt, err)
	}

	if at, err := Expiry("72h", now, ""); err != nil || at == nil || *at != now.Add(72*time.Hour).Unix() {
		t.Fatalf(`Expiry("72h") = %v, %v`, at, err)
	}
}

func TestExpiryReadsDatesInTheGivenZone(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatalf("load zone: %v", err)
	}

	for choice, want := range map[string]time.Time{
		"2026-06-15":                time.Date(2026, 6, 16, 0, 0, 0, 0, kolkata),
		"2026-06-15T18:00":          time.Date(2026, 6, 15, 18, 0, 0, 0, kolkata),
		"2026-06-15T18:00:00+02:00": time.Date(2026, 6, 15, 16, 0, 0, 0, time.UTC),
	} {
		if at, err := Expiry(choice, now, "Asia/Kolkata"); err != nil || *at != want.Unix() {
			t.Fatalf("Expiry(%q) = %v, %v, want %v", choice, at, err, want)
		}
	}
	if _, err := Expiry("2026-06-15", now, "Mars/Olympus"); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("unknown zone = %v, want api.ErrInvalid", err)
	}
}

func TestExpiryReadsDaysAndWeeks(t *testing.T) {
	now := time.Now()
	for choice, span := range map[string]time.Duration{
		"3d":  3 * 24 * time.Hour,
		"30d": 30 * 24 * time.Hour,
		"2w":  14 * 24 * time.Hour,
		"1m":  time.Minute,
	} {
		if at, err := Expiry(choice, now, ""); err != nil || *at != now.Add(span).Unix() {
			t.Fatalf("Expiry(%q) = %v, %v, want now + %v", choice, at, err, span)
		}
	}
	if _, err := Expiry("99999w", now, ""); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("Expiry(99999w) = %v, want api.ErrInvalid", err)
	}
}

func TestExpiryRefusesNonPositiveDuration(t *testing.T) {
	now := time.Now()
	for _, choice := range []string{"-1h", "0s"} {
		if at, err := Expiry(choice, now, ""); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("Expiry(%q) = %v, %v, want api.ErrInvalid", choice, at, err)
		}
	}
}

func TestFoldTouchesASCIIOnly(t *testing.T) {
	if got := Fold("Docs\u212A"); got != "docs\u212A" {
		t.Fatalf("Fold = %q, want the Kelvin sign kept", got)
	}
}

func TestReserve(t *testing.T) {
	if IsReserved("coupons") {
		t.Fatal("coupons is reserved before Reserve ran")
	}
	Reserve("coupons")
	if !IsReserved("coupons") {
		t.Fatal("coupons is not reserved after Reserve ran")
	}
	if _, err := Slug("coupons"); err == nil {
		t.Fatal("Slug(coupons): want an error after Reserve ran")
	}
}

func TestLifetimeAndLive(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if _, _, err := Lifetime("2d", "1d", now, "", false); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a start after the expiry = %v, want api.ErrInvalid", err)
	}
	startsAt, expiresAt, err := Lifetime("1h", "1d", now, "", false)
	if err != nil {
		t.Fatalf("Lifetime: %v", err)
	}
	for at, want := range map[time.Time]error{
		now:                     api.ErrNotFound,
		now.Add(2 * time.Hour):  nil,
		now.Add(48 * time.Hour): api.ErrExpired,
	} {
		if got := Live(Limits{StartsAt: startsAt, ExpiresAt: expiresAt}, at); got != want {
			t.Errorf("Live at %v = %v, want %v", at, got, want)
		}
	}
}

func TestMaxVisits(t *testing.T) {
	if limit, err := MaxVisits("3"); err != nil || *limit != 3 {
		t.Fatalf("MaxVisits(3) = %v, %v", limit, err)
	}
	if limit, err := MaxVisits(""); err != nil || limit != nil {
		t.Fatalf("MaxVisits(empty) = %v, %v, want no limit", limit, err)
	}
	for _, bad := range []json.Number{"0", "-1", "1.5", "many"} {
		if _, err := MaxVisits(bad); !errors.Is(err, api.ErrInvalid) {
			t.Errorf("MaxVisits(%q) = %v, want api.ErrInvalid", bad, err)
		}
	}
}
