package plan

import (
	"errors"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

func TestPutGetExpire(t *testing.T) {
	s := NewStore()
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	p := s.Put(storage.Plan{Op: "stop"})
	if p.ID == "" || !p.ExpiresAt.Equal(now.Add(TTL)) {
		t.Fatalf("plan = %+v", p)
	}
	if _, err := s.Get(p.ID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(TTL + time.Second)
	if _, err := s.Get(p.ID); !errors.Is(err, ErrExpired) {
		t.Errorf("err = %v, want ErrExpired", err)
	}
	if _, err := s.Get(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired plan must be gone: %v", err)
	}
}

func TestTakeIsSingleUse(t *testing.T) {
	s := NewStore()
	p := s.Put(storage.Plan{Op: "start"})
	if _, err := s.Take(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(p.ID, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("second apply: %v", err)
	}
}

func TestErasingPlansNeedAcknowledgement(t *testing.T) {
	erase := storage.Plan{Destroys: []storage.DiskRef{{Slot: "disk2", Model: "ST4000VN008"}}}
	if err := CheckAck(erase, false); !errors.Is(err, ErrNotAcknowledged) {
		t.Errorf("unacknowledged erase: %v", err)
	}
	if err := CheckAck(erase, true); err != nil {
		t.Errorf("acknowledged erase: %v", err)
	}
	if err := CheckAck(storage.Plan{}, false); err != nil {
		t.Errorf("a plan that erases nothing needs no acknowledgement: %v", err)
	}
	s := NewStore()
	p := s.Put(erase)
	if _, err := s.Take(p.ID, false); !errors.Is(err, ErrNotAcknowledged) {
		t.Fatalf("take: %v", err)
	}
	if _, err := s.Take(p.ID, true); err != nil {
		t.Errorf("a refused take must not burn the plan: %v", err)
	}
}
