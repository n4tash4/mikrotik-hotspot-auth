package server

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

type flow struct {
	Provider string
	Verifier string
	Nonce    string
	Orig     string
	MAC      string
	IP       string
	Email    string // set once the guest is signed in and waiting for approval
	Expires  time.Time
}

type stateStore struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]*flow
}

func newStateStore(ttl time.Duration) *stateStore {
	return &stateStore{ttl: ttl, m: make(map[string]*flow)}
}

func (s *stateStore) put(key string, f *flow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f.Expires = time.Now().Add(s.ttl)
	s.m[key] = f
}

func (s *stateStore) take(key string) *flow {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.m[key]
	if !ok {
		return nil
	}
	delete(s.m, key)
	if time.Now().After(f.Expires) {
		return nil
	}
	return f
}

// get returns the flow without consuming it (nil if missing or expired).
func (s *stateStore) get(key string) *flow {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.m[key]
	if !ok || time.Now().After(f.Expires) {
		return nil
	}
	return f
}

func (s *stateStore) sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, f := range s.m {
		if now.After(f.Expires) {
			delete(s.m, k)
		}
	}
}

func randToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
