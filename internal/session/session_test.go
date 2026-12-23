package session

import (
	"testing"
	"time"
)

func TestSessionEndsAtItsLifetime(t *testing.T) {
	store := New(time.Hour, 10)
	now := time.Now()
	id := store.Create(now)

	if !store.Valid(id, now.Add(59*time.Minute)) {
		t.Fatal("the session ended before its lifetime")
	}
	if store.Valid(id, now.Add(time.Hour)) {
		t.Fatal("the session outlived its lifetime")
	}
	if store.Valid("not-an-id", now) {
		t.Fatal("an unknown id is valid")
	}
}

func TestDeleteEndsTheSession(t *testing.T) {
	store := New(time.Hour, 10)
	now := time.Now()
	id := store.Create(now)
	store.Delete(id)
	if store.Valid(id, now) {
		t.Fatal("the session is still valid after Delete")
	}
}

func TestFullStoreDropsTheOldest(t *testing.T) {
	store := New(time.Hour, 2)
	now := time.Now()
	first := store.Create(now)
	second := store.Create(now.Add(time.Minute))
	third := store.Create(now.Add(2 * time.Minute))

	if store.Valid(first, now) || !store.Valid(second, now) || !store.Valid(third, now) {
		t.Fatal("a full store did not drop exactly its oldest session")
	}
}
