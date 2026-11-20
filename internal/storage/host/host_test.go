package host

import (
	"context"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

type countingLister struct{ calls int }

func (c *countingLister) List(context.Context) ([]storage.Disk, error) {
	c.calls++
	t := 40
	return []storage.Disk{{Name: "sda", Role: storage.RoleUnassigned, SizeBytes: 100, TempC: &t}}, nil
}

func TestCachesWithinTTL(t *testing.T) {
	l := &countingLister{}
	b := NewWithLister(l, time.Minute)
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }

	ctx := context.Background()
	for range 3 {
		if _, err := b.Disks(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if l.calls != 1 {
		t.Fatalf("lister called %d times within TTL, want 1", l.calls)
	}
	now = now.Add(time.Minute)
	if _, err := b.Disks(ctx); err != nil {
		t.Fatal(err)
	}
	if l.calls != 2 {
		t.Fatalf("lister called %d times after TTL, want 2", l.calls)
	}
}

func TestReturnsCopies(t *testing.T) {
	b := NewWithLister(&countingLister{}, time.Minute)
	a, _ := b.Disks(context.Background())
	*a[0].TempC = 99
	again, _ := b.Disks(context.Background())
	if *again[0].TempC != 40 {
		t.Error("caller mutated the cache")
	}
}

func TestArrayNotConfigured(t *testing.T) {
	b := NewWithLister(&countingLister{}, time.Minute)
	a, err := b.Array(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a.State != storage.ArrayStopped || a.Protected || a.DataDisks != 0 || a.SizeBytes != 0 {
		t.Errorf("unexpected array: %+v", a)
	}
}
