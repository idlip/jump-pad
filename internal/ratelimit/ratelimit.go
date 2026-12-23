// Package ratelimit caps how often one client can call a route. A client
// is one IPv4 address, or one IPv6 /64 block, because one home connection
// gets a whole /64. The X-Forwarded-For header counts only when it comes
// from a trusted proxy, because anyone can write it.
package ratelimit

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"jump-pad/internal/api"
)

// idleAfter is how long a client stays remembered after its last request.
const idleAfter = 10 * time.Minute

// Limiter holds one token bucket for each client.
type Limiter struct {
	perMinute int
	trusted   []netip.Prefix

	lock      sync.Mutex
	clients   map[netip.Prefix]*client
	lastSweep time.Time
}

// client is the bucket of one client, and when it was last seen.
type client struct {
	bucket   *rate.Limiter
	lastSeen time.Time
}

// New returns a limiter that allows perMinute requests a minute for each
// client, with a burst of perMinute. trusted lists the proxies whose
// X-Forwarded-For header is believed.
func New(perMinute int, trusted []netip.Prefix) *Limiter {
	return &Limiter{
		perMinute: perMinute,
		trusted:   trusted,
		clients:   map[netip.Prefix]*client{},
	}
}

// Wrap answers 429 with a Retry-After header when the client is over its
// limit, and calls h otherwise. refuse writes the 429 in the error shape of
// the route.
func (l *Limiter) Wrap(h http.HandlerFunc, refuse func(http.ResponseWriter, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		wait := l.reserve(l.clientKey(r), time.Now())
		if wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			refuse(w, api.ErrTooMany)
			return
		}
		h(w, r)
	}
}

// reserve takes one token for key, and returns how long the client must
// wait when no token is left. A refused request takes no token.
func (l *Limiter) reserve(key netip.Prefix, now time.Time) time.Duration {
	l.lock.Lock()
	defer l.lock.Unlock()
	l.forgetIdle(now)

	one := l.clients[key]
	if one == nil {
		one = &client{bucket: rate.NewLimiter(rate.Limit(float64(l.perMinute)/60), l.perMinute)}
		l.clients[key] = one
	}
	one.lastSeen = now

	reservation := one.bucket.ReserveN(now, 1)
	wait := reservation.DelayFrom(now)
	if wait > 0 {
		reservation.CancelAt(now)
	}
	return wait
}

// forgetIdle drops the clients that were idle for idleAfter, at most once
// a minute, so memory stays small without a background goroutine.
func (l *Limiter) forgetIdle(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for key, one := range l.clients {
		if now.Sub(one.lastSeen) > idleAfter {
			delete(l.clients, key)
		}
	}
}

// clientKey names the client of r. Behind a trusted proxy it is the
// nearest address in X-Forwarded-For that is not a trusted proxy.
func (l *Limiter) clientKey(r *http.Request) netip.Prefix {
	addr := remoteAddr(r)
	if l.isTrusted(addr) {
		if forwarded, ok := l.forwardedClient(r); ok {
			addr = forwarded
		}
	}
	return block(addr)
}

// forwardedClient reads X-Forwarded-For from the right, skipping trusted
// proxies. An address that does not parse ends the walk, so a forged
// entry cannot hide behind a broken one.
func (l *Limiter) forwardedClient(r *http.Request) (netip.Addr, bool) {
	var hops []string
	for _, value := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(value, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return netip.Addr{}, false
		}
		addr = addr.Unmap()
		if !l.isTrusted(addr) {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// isTrusted says whether addr belongs to a trusted proxy.
func (l *Limiter) isTrusted(addr netip.Addr) bool {
	for _, prefix := range l.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// remoteAddr reads the address of the connection, and turns an IPv4
// address in IPv6 form back into IPv4. A value that does not parse gives
// the zero address, so all such requests share one bucket.
func remoteAddr(r *http.Request) netip.Addr {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr().Unmap()
}

// block turns an address into the key of its client: the address itself
// for IPv4, and its /64 block for IPv6.
func block(addr netip.Addr) netip.Prefix {
	addr = addr.Unmap()
	if addr.Is4() {
		return netip.PrefixFrom(addr, 32)
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return netip.Prefix{}
	}
	return prefix
}
