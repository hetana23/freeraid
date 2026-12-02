package schedule

import (
	"context"
	"testing"
)

func TestStartValidatesAndSkipsOff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := Start(ctx, []Entry{{Name: "sync", Spec: "0 3 * * *", Run: func() {}}, {Name: "scrub", Spec: Off, Run: func() {}}}); err != nil {
		t.Fatal(err)
	}
	if err := Start(ctx, []Entry{{Name: "bad", Spec: "every night", Run: func() {}}}); err == nil {
		t.Fatal("invalid spec must be rejected")
	}
}

func TestSchedulerReplace(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewScheduler(ctx)
	if err := s.Set([]Entry{{Name: "a", Spec: "0 3 * * *", Run: func() {}}}); err != nil {
		t.Fatal(err)
	}
	old := s.c
	if err := s.Set([]Entry{{Name: "a", Spec: "bad"}}); err == nil || s.c != old {
		t.Error("an invalid set must be refused and keep the running one")
	}
	if err := s.Set([]Entry{{Name: "a", Spec: "off"}, {Name: "b", Spec: "30 2 * * 1", Run: func() {}}}); err != nil || len(s.c.Entries()) != 1 {
		t.Errorf("replace: %v %d", err, len(s.c.Entries()))
	}
}
