// Package valid turns raw user input into a checked value: a slug, a
// target URL, or an expiry time. Every error wraps api.ErrInvalid, so a
// handler maps it to 400 without a type switch.
package valid

import (
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"jump-pad/internal/api"
)

// slugPattern is the only allowed slug character set, after the case fold.
var slugPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// reserved holds the top level path names that a slug must not take. A
// feature package adds its own names with Reserve.
var (
	reservedLock sync.RWMutex
	reserved     = map[string]bool{
		"admin":        true,
		"api":          true,
		"new-paste":    true,
		"new-redirect": true,
		"pastes":       true,
		"redirects":    true,
		"static":       true,
		"view":         true,
	}
)

// Reserve adds path names that a slug must not take.
func Reserve(names ...string) {
	reservedLock.Lock()
	defer reservedLock.Unlock()
	for _, name := range names {
		reserved[Fold(name)] = true
	}
}

// IsReserved says whether a name is already taken by a route.
func IsReserved(name string) bool {
	reservedLock.RLock()
	defer reservedLock.RUnlock()
	return reserved[Fold(name)]
}

// Slug folds a user slug to lowercase, then checks the character set and
// the reserved names. It returns the folded slug.
func Slug(s string) (string, error) {
	folded := Fold(s)

	if !slugPattern.MatchString(folded) {
		return "", api.Invalid("slug %q must match %s", s, slugPattern.String())
	}
	if IsReserved(folded) {
		return "", api.Invalid("slug %q is reserved", folded)
	}

	return folded, nil
}

// Fold lowercases the ASCII letters A to Z and nothing else. Every slug
// and id goes through it, on create and on every lookup, so a name has one
// spelling. strings.ToLower is not enough: it maps the Kelvin sign to "k",
// which would give a slug a second spelling.
func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

// TargetURL accepts an http or https URL with a host that looks real. A
// bare label such as "idlip" is not a domain, and a scheme such as
// javascript: is never a legitimate target.
func TargetURL(raw string) (string, error) {
	if raw == "" {
		return "", api.Invalid("target_url must not be empty")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return "", api.Invalid("target_url %q does not parse: %v", raw, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", api.Invalid("target_url %q must use http or https, and not %q", raw, parsed.Scheme)
	}

	host := parsed.Hostname()
	if host == "" {
		return "", api.Invalid("target_url %q has no host", raw)
	}
	if host != "localhost" && net.ParseIP(host) == nil && !strings.Contains(host, ".") {
		return "", api.Invalid("target_url %q: %q does not look like a domain", raw, host)
	}

	return raw, nil
}

// ExpiryHelp describes the accepted expiry values. Every route that takes
// an expiry prints it in the route docs.
const ExpiryHelp = "Empty for forever, or days or weeks such as 3d or 2w, a future date, or a duration such as 72h."

// TimezoneHelp describes the timezone field. Every route that takes an
// expiry also takes it.
// StartHelp describes the start field. Every route that takes an expiry
// also takes it.
const StartHelp = "Empty to answer at once, or the same forms as expiry. Before it, the row answers 404."

// MaxVisitsHelp describes the max_visits field.
const MaxVisitsHelp = "A whole number of public reads; after the last one the row answers 410. For no limit, leave it out, send an empty form field, or send null in JSON."

const TimezoneHelp = "IANA zone name, such as Asia/Kolkata, to read an expiry date in. Empty means the zone of the server."

// dayPattern reads "3d" or "2w". Four digits at most, so 9999w still fits
// in a time.Duration.
var dayPattern = regexp.MustCompile(`^([1-9][0-9]{0,3})([dw])$`)

// Expiry turns a user expiry choice into an absolute unix time, or nil for
// "no expiry". It accepts "", "forever", "permanent", days or weeks such as
// "3d" or "2w", a future date or time, or any duration that
// time.ParseDuration reads, where "1m" is one minute. zone is an IANA name
// such as "Asia/Kolkata" for a date with no offset. An empty zone means the
// zone of now, which is the TZ of the server.
func Expiry(choice string, now time.Time, zone string) (*int64, error) {
	location, err := zoneLocation(zone, now)
	if err != nil {
		return nil, err
	}
	switch choice {
	case "", "forever", "permanent":
		return nil, nil
	}
	if span, ok := dayDuration(choice); ok {
		return unixPointer(now.Add(span)), nil
	}
	if at, ok := absoluteTime(choice, location); ok {
		return unixPointer(at), nil // Lifetime decides whether a past time may stand
	}

	span, err := time.ParseDuration(choice)
	if err != nil {
		return nil, api.Invalid("expiry %q is not a date or a duration", choice)
	}
	if span <= 0 {
		return nil, api.Invalid("expiry duration %q must be more than zero", choice)
	}
	return unixPointer(now.Add(span)), nil
}

// zoneLocation reads an IANA zone name. An empty name gives the zone of now.
func zoneLocation(zone string, now time.Time) (*time.Location, error) {
	if zone == "" {
		return now.Location(), nil
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, api.Invalid("timezone %q is unknown", zone)
	}
	return location, nil
}

// absoluteTime reads an RFC 3339 time, a date with a time, or a bare date.
// The last two carry no offset, so they are read in location. A bare date
// means the end of that day, so a link set to expire on a day still works
// on that day.
func absoluteTime(choice string, location *time.Location) (time.Time, bool) {
	if at, err := time.Parse(time.RFC3339, choice); err == nil {
		return at, true
	}
	if at, err := time.ParseInLocation("2006-01-02T15:04", choice, location); err == nil {
		return at, true
	}
	if day, err := time.ParseInLocation(time.DateOnly, choice, location); err == nil {
		return day.AddDate(0, 0, 1), true
	}
	return time.Time{}, false
}

// dayDuration reads days or weeks, which time.ParseDuration does not know.
func dayDuration(choice string) (time.Duration, bool) {
	match := dayPattern.FindStringSubmatch(choice)
	if match == nil {
		return 0, false
	}
	count, _ := strconv.Atoi(match[1]) // the pattern allows digits only
	days := count
	if match[2] == "w" {
		days = count * 7
	}
	return time.Duration(days) * 24 * time.Hour, true
}

// unixPointer boxes a unix time, so it fits a nullable database column.
func unixPointer(at time.Time) *int64 {
	value := at.Unix()
	return &value
}

// Lifetime turns the start and expiry choices into unix times. Both take
// the grammar of Expiry, and an empty choice means none. A start must come
// before the expiry, or the row would never be live. A create must name
// future times. An admin edit may keep past ones, so a form that sends the
// stored times back saves an expired row as it stands.
func Lifetime(start, expiry string, now time.Time, zone string, editing bool) (startsAt, expiresAt *int64, err error) {
	if startsAt, err = Expiry(start, now, zone); err != nil {
		return nil, nil, err
	}
	if expiresAt, err = Expiry(expiry, now, zone); err != nil {
		return nil, nil, err
	}
	if !editing {
		for _, choice := range []struct {
			name string
			at   *int64
		}{{start, startsAt}, {expiry, expiresAt}} {
			if choice.at != nil && *choice.at <= now.Unix() {
				return nil, nil, api.Invalid("%q must be in the future", choice.name)
			}
		}
	}
	if startsAt != nil && expiresAt != nil && *startsAt >= *expiresAt {
		return nil, nil, api.Invalid("start %q must come before expiry %q", start, expiry)
	}
	return startsAt, expiresAt, nil
}

// Limits decide whether a row answers the public: a start, an expiry, and
// a number of visits. Each one is optional. Both tables embed it, so the
// rule lives in one place.
type Limits struct {
	StartsAt  *int64 `json:"starts_at"`
	ExpiresAt *int64 `json:"expires_at"`
	MaxVisits *int64 `json:"max_visits"`
}

// ReadLimits turns the raw choices of a create or an edit into Limits.
// editing lets an admin edit keep past times, as Lifetime says.
func ReadLimits(start, expiry string, maxVisits json.Number, now time.Time, zone string, editing bool) (Limits, error) {
	startsAt, expiresAt, err := Lifetime(start, expiry, now, zone, editing)
	if err != nil {
		return Limits{}, err
	}
	visits, err := MaxVisits(maxVisits)
	if err != nil {
		return Limits{}, err
	}
	return Limits{StartsAt: startsAt, ExpiresAt: expiresAt, MaxVisits: visits}, nil
}

// MaxVisits reads a visit limit: empty for none, or a whole number from 1.
func MaxVisits(raw json.Number) (*int64, error) {
	if raw == "" {
		return nil, nil
	}
	limit, err := raw.Int64()
	if err != nil || limit < 1 {
		return nil, api.Invalid("max_visits %q must be a whole number of 1 or more", raw)
	}
	return &limit, nil
}

// Live says whether the times of a row let it answer a visitor now: 404
// before its start, and 410 after its expiry. A start delays serving and
// does not hide the name, which stays taken, so a create of the same slug
// gets a suffix. The visit limit needs the database, so the store checks it.
func Live(limits Limits, now time.Time) error {
	if limits.StartsAt != nil && now.Unix() < *limits.StartsAt {
		return api.ErrNotFound
	}
	if limits.ExpiresAt != nil && now.Unix() > *limits.ExpiresAt {
		return api.ErrExpired
	}
	return nil
}
