package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

func TestOneJobAtATime(t *testing.T) {
	m := NewManager("", nil)
	release := make(chan struct{})
	j, err := m.Start("sync", "manual", func(ctx context.Context, report func(storage.Progress), log func(string)) error {
		report(storage.Progress{Percent: 42})
		log("Syncing...")
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start("scrub", "manual", nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("second job: err = %v, want ErrBusy", err)
	}
	waitFor(t, func() bool { c, _ := m.Current(); return c.Progress.Percent == 42 })
	close(release)
	m.Wait()

	got, err := m.Get(j.ID)
	if err != nil || got.State != Succeeded || got.Progress.Percent != 100 || got.EndedAt == nil || got.Log[0] != "Syncing..." {
		t.Fatalf("finished job: %+v err=%v", got, err)
	}
	if _, running := m.Current(); running {
		t.Error("no job should be running")
	}
}

func TestCancel(t *testing.T) {
	m := NewManager("", nil)
	j, _ := m.Start("sync", "manual", func(ctx context.Context, _ func(storage.Progress), _ func(string)) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err := m.Cancel("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if err := m.Cancel(j.ID); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if got, _ := m.Get(j.ID); got.State != Cancelled {
		t.Errorf("state = %s", got.State)
	}
	if err := m.Cancel(j.ID); !errors.Is(err, ErrNotRunning) {
		t.Errorf("cancel finished job: %v", err)
	}
}

func TestRefusedAndFailed(t *testing.T) {
	var finished []Job
	m := NewManager("", func(j Job) { finished = append(finished, j) })
	m.Start("sync", "schedule", func(context.Context, func(storage.Progress), func(string)) error {
		return &storage.GuardError{Reasons: []string{"120 files deleted"}}
	})
	m.Wait()
	m.Start("scrub", "manual", func(context.Context, func(storage.Progress), func(string)) error {
		return errors.New("disk1: read error")
	})
	m.Wait()

	list := m.List()
	if len(list) != 2 || list[0].Kind != "scrub" {
		t.Fatalf("history must be newest first: %+v", list)
	}
	if list[0].State != Failed || list[0].Error != "disk1: read error" {
		t.Errorf("failed job: %+v", list[0])
	}
	if list[1].State != Refused || len(list[1].Reasons) != 1 || list[1].Trigger != "schedule" {
		t.Errorf("refused job: %+v", list[1])
	}
	if len(finished) != 2 {
		t.Errorf("onFinish called %d times", len(finished))
	}
}

func TestHistoryPersistsWhenDirectoryExists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "system")
	path := filepath.Join(dir, "jobs.json")
	ok := func(context.Context, func(storage.Progress), func(string)) error { return nil }

	// Array not mounted yet: history stays in memory.
	m := NewManager(path, nil)
	m.Start("sync", "manual", ok)
	m.Wait()
	if _, err := os.Stat(path); err == nil {
		t.Fatal("must not create the directory itself")
	}

	// Array up: the next job writes everything, including the earlier one.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m.Start("scrub", "manual", ok)
	m.Wait()

	// A new daemon (after reboot) sees both.
	again := NewManager(path, nil)
	if got := again.List(); len(got) != 2 || got[0].Kind != "scrub" || got[1].Kind != "sync" {
		t.Fatalf("reloaded history: %+v", got)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A copy cut off by a power failure must show up as failed afterwards.
func TestInterruptedCopyIsReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	hang := make(chan struct{})
	m := NewManager(path, nil)
	// the job still writes jobs.json when it ends: let it finish before the
	// temp dir is removed
	defer m.Wait()
	defer close(hang)
	if _, err := m.Start("copy-in", "manual", func(context.Context, func(storage.Progress), func(string)) error { <-hang; return nil }); err != nil {
		t.Fatal(err)
	}
	told := make(chan Job, 1)
	after := NewManager(path, func(j Job) { told <- j }).List()
	if len(after) != 1 || after[0].State != Failed || after[0].Error == "" {
		t.Fatalf("after the restart: %+v", after)
	}
	if j := <-told; j.ID != after[0].ID {
		t.Errorf("told about %s", j.ID)
	}
	if l := m.List(); len(l) != 1 || l[0].State != Running {
		t.Errorf("while it runs: %+v", l)
	}
}
