// Package session keeps the admin sessions in memory. A restart forgets
// them, so the admin logs in again; nothing secret is stored anywhere.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// Store holds the session ids and when each one ends. It holds at most max
// sessions, so repeated logins cannot fill memory.
type Store struct {
	lifetime time.Duration
	max      int

	lock sync.Mutex
	ends map[string]time.Time
}

// New returns a store whose sessions last lifetime, fixed from the login.
func New(lifetime time.Duration, max int) *Store {
	return &Store{lifetime: lifetime, max: max, ends: map[string]time.Time{}}
}

// Lifetime is how long a session lasts, for the cookie.
func (s *Store) Lifetime() time.Duration {
	return s.lifetime
}

// Create starts a session and returns its id: 32 random bytes in hex. A
// full store drops its ended sessions first, and then its oldest one.
func (s *Store) Create(now time.Time) string {
	raw := make([]byte, 32)
	rand.Read(raw)
	id := hex.EncodeToString(raw)

	s.lock.Lock()
	defer s.lock.Unlock()
	if len(s.ends) >= s.max {
		s.dropEnded(now)
	}
	if len(s.ends) >= s.max {
		s.dropOldest()
	}
	s.ends[id] = now.Add(s.lifetime)
	return id
}

// Valid says whether id names a session that has not ended.
func (s *Store) Valid(id string, now time.Time) bool {
	s.lock.Lock()
	defer s.lock.Unlock()
	end, ok := s.ends[id]
	return ok && now.Before(end)
}

// Delete ends a session, as a logout does.
func (s *Store) Delete(id string) {
	s.lock.Lock()
	defer s.lock.Unlock()
	delete(s.ends, id)
}

// dropEnded removes every session that has ended.
func (s *Store) dropEnded(now time.Time) {
	for id, end := range s.ends {
		if !now.Before(end) {
			delete(s.ends, id)
		}
	}
}

// dropOldest removes the session that ends first.
func (s *Store) dropOldest() {
	var oldest string
	for id, end := range s.ends {
		if oldest == "" || end.Before(s.ends[oldest]) {
			oldest = id
		}
	}
	delete(s.ends, oldest)
}
