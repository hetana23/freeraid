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
	if _, err := s.Take(p.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(p.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("second apply: %v", err)
	}
}

func TestSerialConfirmation(t *testing.T) {
	p := storage.Plan{Destroys: []storage.DiskRef{
		{Slot: "disk2", Model: "ST4000VN008", Serial: "ZDH3000C"},
		{Slot: "", Device: "/dev/sdf", Model: "WD80", Serial: "VK2000BB"},
	}}
	cases := map[string]struct {
		typed []string
		ok    bool
	}{
		"both, any order, any case": {[]string{"00bb", "000C"}, true},
		"one missing":               {[]string{"000C"}, false},
		"wrong digits":              {[]string{"000C", "1234"}, false},
		"same value twice":          {[]string{"000C", "000C"}, false},
		"nothing":                   {nil, false},
	}
	for name, c := range cases {
		err := CheckSerials(p, c.typed)
		var ce *ConfirmError
		if c.ok != (err == nil) || (!c.ok && !errors.As(err, &ce)) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A plan that erases nothing needs no confirmation.
	if err := CheckSerials(storage.Plan{}, nil); err != nil {
		t.Errorf("no destroys: %v", err)
	}
	// A disk without a readable serial can never be confirmed by typing.
	if err := CheckSerials(storage.Plan{Destroys: []storage.DiskRef{{Slot: "disk9"}}}, []string{""}); err == nil {
		t.Error("empty serial must not be confirmable")
	}
}
