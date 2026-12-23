package config

import (
	"net/netip"
	"reflect"
	"testing"
)

func TestWithFile(t *testing.T) {
	data := `
# a comment, skipped

addr = :9090
db_path=custom.db
auth_token = secret123
admin_token = admin-token-0123456789
redirect_prefix = /r/
paste_prefix = /p/
create_limit = 5
trusted_proxies = 127.0.0.1, 10.0.0.0/8
`
	cfg, err := Defaults().WithFile(data)
	if err != nil {
		t.Fatalf("WithFile: %v", err)
	}

	want := Config{
		Addr:           ":9090",
		DBPath:         "custom.db",
		AuthToken:      "secret123",
		AdminToken:     "admin-token-0123456789",
		RedirectPrefix: "/r/",
		PastePrefix:    "/p/",
		CreateLimit:    5,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.0/8")},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("cfg = %+v, want %+v", cfg, want)
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{"defaults", Defaults(), false},
		{"an admin token that is long enough", Config{PastePrefix: "/pastes/", AdminToken: "admin-token-0123456789"}, false},
		{"the two prefixes resolve the same", Config{RedirectPrefix: "", PastePrefix: "/"}, true},
		{"the admin token is too short", Config{PastePrefix: "/pastes/", AdminToken: "short"}, true},
		{"the two tokens are equal", Config{PastePrefix: "/pastes/", AuthToken: "admin-token-0123456789", AdminToken: "admin-token-0123456789"}, true},
		{"a negative create limit", Config{PastePrefix: "/pastes/", CreateLimit: -1}, true},
	}

	for _, one := range cases {
		err := one.cfg.Validate()
		if one.wantErr && err == nil {
			t.Errorf("%s: want an error, got nil", one.name)
		}
		if !one.wantErr && err != nil {
			t.Errorf("%s: unexpected error: %v", one.name, err)
		}
	}
}

func TestSetRefusesABadValue(t *testing.T) {
	var cfg Config
	for key, value := range map[string]string{
		"create_limit":    "ten",
		"trusted_proxies": "10.0.0.0/8, not-an-address",
		"no_such_key":     "x",
	} {
		if err := cfg.Set(key, value); err == nil {
			t.Errorf("Set(%s, %q) = nil, want an error", key, value)
		}
	}
}
