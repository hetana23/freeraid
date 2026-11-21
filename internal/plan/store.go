// Package plan keeps previewed storage plans until they are applied or
// expire, and checks the user's confirmation before one may run.
package plan

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

// TTL is how long a plan stays valid (design §6.1: 10 minutes).
const TTL = 10 * time.Minute

var (
	ErrNotFound = errors.New("no such plan (expired or already used)")
	ErrExpired  = errors.New("plan expired; preview it again")
)

// ConfirmError lists the disks whose serial confirmation was missing or wrong.
type ConfirmError struct{ Disks []string }

func (e *ConfirmError) Error() string {
	return "serial confirmation missing or wrong for: " + strings.Join(e.Disks, ", ")
}

// Store holds plans in memory. A reboot (RAM-booted OS) drops them, which
// is the safe outcome.
type Store struct {
	mu    sync.Mutex
	plans map[string]storage.Plan
	now   func() time.Time
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{plans: map[string]storage.Plan{}, now: time.Now} }

// Put assigns id and timestamps and stores the plan.
func (s *Store) Put(p storage.Plan) storage.Plan {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gcLocked()
	p.ID = newID()
	p.CreatedAt = s.now()
	p.ExpiresAt = p.CreatedAt.Add(TTL)
	s.plans[p.ID] = p
	return p
}

// Get returns a stored, unexpired plan.
func (s *Store) Get(id string) (storage.Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.plans[id]
	if !ok {
		return storage.Plan{}, ErrNotFound
	}
	if s.now().After(p.ExpiresAt) {
		delete(s.plans, id)
		return storage.Plan{}, ErrExpired
	}
	return p, nil
}

// Take checks the confirmation and removes the plan, so it can be applied
// only once. serials are the last four characters typed for each disk in
// Destroys, in any order.
func (s *Store) Take(id string, serials []string) (storage.Plan, error) {
	p, err := s.Get(id)
	if err != nil {
		return p, err
	}
	if err := CheckSerials(p, serials); err != nil {
		return p, err
	}
	s.mu.Lock()
	delete(s.plans, id)
	s.mu.Unlock()
	return p, nil
}

// CheckSerials requires, for every disk to be erased, the last four
// characters of its serial (case-insensitive). Each typed value can
// confirm one disk only.
func CheckSerials(p storage.Plan, typed []string) error {
	left := make([]string, 0, len(typed))
	for _, t := range typed {
		left = append(left, strings.ToUpper(strings.TrimSpace(t)))
	}
	var bad []string
	for _, d := range p.Destroys {
		want := strings.ToUpper(last4(d.Serial))
		found := -1
		for i, t := range left {
			if t == want && want != "" {
				found = i
				break
			}
		}
		if found < 0 {
			name := d.Slot
			if name == "" {
				name = d.Device
			}
			bad = append(bad, fmt.Sprintf("%s (%s)", name, d.Model))
			continue
		}
		left = append(left[:found], left[found+1:]...)
	}
	if len(bad) > 0 {
		return &ConfirmError{Disks: bad}
	}
	return nil
}

func last4(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

func (s *Store) gcLocked() {
	now := s.now()
	for id, p := range s.plans {
		if now.After(p.ExpiresAt) {
			delete(s.plans, id)
		}
	}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
