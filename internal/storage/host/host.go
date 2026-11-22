// Package host is a read-only storage backend that shows the real disks of
// the running machine, all unassigned, with no array. It is the first step
// towards the SnapRAID/NonRAID backends, which will add roles on top of the
// same discovery.
package host

import (
	"context"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/discovery"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// Lister is satisfied by *discovery.Discoverer.
type Lister interface {
	List(ctx context.Context) ([]storage.Disk, error)
}

// Backend caches discovery results: the UI polls every few seconds, but
// lsblk + smartctl per disk is too heavy to run that often.
type Backend struct {
	lister Lister
	ttl    time.Duration
	now    func() time.Time

	mu      sync.Mutex
	cached  []storage.Disk
	fetched time.Time

	byIDDir string
	setup   *SetupOptions // nil: import/create disabled
	run     sysexec.Runner
}

// New returns a backend that refreshes disk data at most every ttl.
func New(ttl time.Duration) *Backend {
	return NewWithLister(discovery.New(), ttl)
}

// NewWithLister is New with an injectable lister (for tests).
func NewWithLister(l Lister, ttl time.Duration) *Backend {
	return &Backend{lister: l, ttl: ttl, now: time.Now, byIDDir: "/dev/disk/by-id", run: sysexec.Run}
}

// Name implements storage.Backend.
func (b *Backend) Name() string { return "host" }

// Disks implements storage.Backend.
func (b *Backend) Disks(ctx context.Context) ([]storage.Disk, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cached == nil || b.now().Sub(b.fetched) >= b.ttl {
		disks, err := b.lister.List(ctx)
		if err != nil {
			return nil, err
		}
		b.cached, b.fetched = disks, b.now()
	}
	out := make([]storage.Disk, len(b.cached))
	for i, d := range b.cached {
		out[i] = d.Clone()
	}
	return out, nil
}

// Array implements storage.Backend. No array is configured in this mode.
func (b *Backend) Array(ctx context.Context) (storage.ArrayStatus, error) {
	disks, err := b.Disks(ctx)
	if err != nil {
		return storage.ArrayStatus{}, err
	}
	return storage.Summarize(disks, storage.ArrayStopped, storage.ParityNone), nil
}
