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
