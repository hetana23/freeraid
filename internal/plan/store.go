// Package plan keeps previewed storage plans until they are applied or
// expire, and checks the user's acknowledgement before a plan that erases
// disks may run.
package plan

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

// TTL is how long a plan stays valid (design §6.1: 10 minutes).
const TTL = 10 * time.Minute

var (
	ErrNotFound = errors.New("no such plan (expired or already used)")
	ErrExpired  = errors.New("plan expired; preview it again")
	// ErrNotAcknowledged: the plan erases disks and the user did not tick
	// "I understand the data will be erased".
	ErrNotAcknowledged = errors.New("this plan puts data at risk: acknowledge it first")
)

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

// Take checks the acknowledgement and removes the plan, so it can be
// applied only once. Plans that erase disks need acknowledged == true.
func (s *Store) Take(id string, acknowledged bool) (storage.Plan, error) {
	p, err := s.Get(id)
	if err != nil {
		return p, err
	}
	if err := CheckAck(p, acknowledged); err != nil {
		return p, err
	}
	s.mu.Lock()
	delete(s.plans, id)
	s.mu.Unlock()
	return p, nil
}

// CheckAck requires an explicit acknowledgement for plans that erase disks.
// (A serial-number confirmation was tried first and dropped: almost nobody
// knows their disks' serials.)
func CheckAck(p storage.Plan, acknowledged bool) error {
	if (len(p.Destroys) > 0 || p.Confirm != "") && !acknowledged {
		return ErrNotAcknowledged
	}
	return nil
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
