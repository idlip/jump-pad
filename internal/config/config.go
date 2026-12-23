// Package config holds the runtime settings and the key=value file parser.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// MinAdminTokenLength is the shortest admin token the server accepts. A
// shorter secret is not worth guarding.
const MinAdminTokenLength = 16

// Config holds the runtime settings, layered defaults, then file, then
// flags.
type Config struct {
	Addr           string         // e.g. ":8080"
	BaseURL        string         // public origin, e.g. "https://jp.example"; every answered link starts with it
	DBPath         string         // sqlite file path
	AuthToken      string         // secret for the create routes; empty means open
	AdminToken     string         // secret for the admin routes; empty removes them
	WebDir         string         // on-disk frontend override; empty uses the embedded copy
	RedirectPrefix string         // path before a redirect slug, e.g. "/r/"; empty means the root
	PastePrefix    string         // path before a raw paste id, e.g. "/p/"; empty means "/pastes/"
	CreateLimit    int            // creates a minute for one client; 0 turns the limit off
	TrustedProxies []netip.Prefix // proxies whose X-Forwarded-For header is believed
}

// Defaults returns the built-in settings, before any file or flag.
func Defaults() Config {
	return Config{
		Addr:        ":8080",
		DBPath:      "jumppad.db",
		PastePrefix: "/pastes/",
		CreateLimit: 10,
	}
}

// NormalizePrefix gives a prefix a leading and a trailing slash. An empty
// prefix becomes the root.
func NormalizePrefix(prefix string) string {
	if prefix == "" {
		return "/"
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix = prefix + "/"
	}
	return prefix
}

// Validate refuses a configuration that cannot serve safely. The server
// stops at startup instead of running with a silent weakness.
func (c Config) Validate() error {
	if NormalizePrefix(c.RedirectPrefix) == NormalizePrefix(c.PastePrefix) {
		return fmt.Errorf("redirect_prefix and paste_prefix must differ, and both resolve to %q", NormalizePrefix(c.RedirectPrefix))
	}
	if c.CreateLimit < 0 {
		return fmt.Errorf("create_limit must be 0 (off) or more, and is %d", c.CreateLimit)
	}
	if err := validBaseURL(c.BaseURL); err != nil {
		return err
	}
	if c.AdminToken == "" {
		return nil
	}
	if len(c.AdminToken) < MinAdminTokenLength {
		return fmt.Errorf("admin_token must be at least %d characters", MinAdminTokenLength)
	}
	if c.AdminToken == c.AuthToken {
		return errors.New("admin_token must differ from auth_token, or the create token gains admin power")
	}
	return nil
}

// WithFile parses a key=value file, where a blank line and a #-comment are
// skipped, and returns a copy of c with every known key applied.
func (c Config) WithFile(data string) (Config, error) {
	for number, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, found := strings.Cut(line, "=")
		if !found {
			return c, fmt.Errorf("line %d has no '=': %q", number+1, line)
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)

		if err := c.Set(key, value); err != nil {
			return c, fmt.Errorf("line %d: %w", number+1, err)
		}
	}

	return c, nil
}

// Keys lists every configuration key. Set accepts each one, and a test in
// cmd/jump-pad makes sure each one also has a command line flag.
var Keys = []string{
	"base_url", "addr", "db_path", "auth_token", "admin_token", "web_dir",
	"redirect_prefix", "paste_prefix", "create_limit", "trusted_proxies",
}

// ErrUnknownKey is the error of Set for a key that is not in Keys.
var ErrUnknownKey = errors.New("unknown key")

// Set applies one key. The file parser and the command line flags both
// call it, so a value parses the same way from either.
func (c *Config) Set(key, value string) error {
	switch key {
	case "addr":
		c.Addr = value
	case "base_url":
		c.BaseURL = value
	case "db_path":
		c.DBPath = value
	case "auth_token":
		c.AuthToken = value
	case "admin_token":
		c.AdminToken = value
	case "web_dir":
		c.WebDir = value
	case "redirect_prefix":
		c.RedirectPrefix = value
	case "paste_prefix":
		c.PastePrefix = value
	case "create_limit":
		limit, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("create_limit %q is not a whole number", value)
		}
		c.CreateLimit = limit
	case "trusted_proxies":
		proxies, err := parseProxies(value)
		if err != nil {
			return err
		}
		c.TrustedProxies = proxies
	default:
		return fmt.Errorf("%w %q", ErrUnknownKey, key)
	}
	return nil
}

// parseProxies reads a list of addresses or CIDR blocks, split by commas
// or spaces. A bare address becomes a block of one address.
func parseProxies(list string) ([]netip.Prefix, error) {
	var proxies []netip.Prefix
	for _, entry := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			proxies = append(proxies, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("trusted_proxies entry %q is not an address or a CIDR block", entry)
		}
		addr = addr.Unmap()
		proxies = append(proxies, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return proxies, nil
}

// validBaseURL makes sure base_url is an http or https origin with no path,
// query, or fragment. It is required, so a link never comes from the Host
// header of a request, which a client can forge.
func validBaseURL(raw string) error {
	if raw == "" {
		return errors.New("base_url must be set, e.g. https://jp.example, so every answered link starts with it")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("base_url %q must be an http or https address, e.g. https://jp.example", raw)
	}
	if strings.Trim(parsed.Path, "/") != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return fmt.Errorf("base_url %q must have no path, query, user, or fragment", raw)
	}
	return nil
}
