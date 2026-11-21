package snapraid

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/storage"
)

func TestPlanStopAndApply(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	var refused *storage.RefusedError
	if _, err := e.b.PlanOp(ctx, OpStop, nil); !errors.As(err, &refused) {
		t.Fatalf("stopping a stopped array must be refused: %v", err)
	}

	e.mountAll()
	p, err := e.b.PlanOp(ctx, OpStop, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Op != OpStop || len(p.Steps) != 2 || len(p.Warnings) == 0 || p.Fingerprint == "" || len(p.Destroys) != 0 {
		t.Errorf("plan = %+v", p)
	}
	if len(e.run.calls) != 0 {
		t.Errorf("planning must not run anything: %v", e.run.calls)
	}

	_, report := collect()
	if err := e.b.ApplyOp(ctx, p, report); err != nil {
		t.Fatal(err)
	}
	want := "systemctl stop mnt-user.mount\nsystemctl stop mnt-parity1.mount mnt-disk1.mount mnt-disk2.mount mnt-disk3.mount"
	if got := strings.Join(e.run.calls, "\n"); got != want {
		t.Errorf("commands:\n%s\nwant:\n%s", got, want)
	}
	e.mounts = map[string]mountInfo{} // systemd unmounted everything
	a, _ := e.b.Array(ctx)
	if a.State != storage.ArrayStopped || !a.StoppedByUser {
		t.Errorf("after stop: %+v", a)
	}
	for _, pr := range a.Problems {
		if strings.Contains(pr, "시작 실패") {
			t.Errorf("a deliberate stop is not a failure: %q", pr)
		}
	}
}

func TestPlanStartWarnsAboutMissingDisk(t *testing.T) {
	e := newEnv(t, testConfig().Data[1].ID) // disk2 absent
	p, err := e.b.PlanOp(context.Background(), OpStart, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "disk2") || strings.Contains(p.Steps[1].Title, "disk2") {
		t.Errorf("plan = %+v", p)
	}
	e.mountAll()
	var refused *storage.RefusedError
	if _, err := e.b.PlanOp(context.Background(), OpStart, nil); !errors.As(err, &refused) {
		t.Errorf("starting a started array must be refused: %v", err)
	}
}

func TestPlanForceSyncShowsGuardReasons(t *testing.T) {
	e := newEnv(t) // diff sample carries SnapRAID's empty-disk warning
	e.mountAll()
	calls := e.streamFake(t, 0)
	p, err := e.b.PlanOp(context.Background(), OpForceSync, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(p.Warnings, "\n")
	if !strings.Contains(joined, "disk3") || !p.Steps[0].Destructive {
		t.Errorf("plan = %+v", p)
	}
	if len(*calls) != 0 {
		t.Error("planning must not sync")
	}
	_, report := collect()
	if err := e.b.ApplyOp(context.Background(), p, report); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "--force-empty sync") {
		t.Errorf("apply must force: %v", *calls)
	}
}

func TestFingerprintTracksDisksAndMounts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fp1, _ := e.b.Fingerprint(ctx)
	fp2, _ := e.b.Fingerprint(ctx)
	if fp1 == "" || fp1 != fp2 {
		t.Fatalf("fingerprint must be stable: %q %q", fp1, fp2)
	}
	e.mountAll()
	fp3, _ := e.b.Fingerprint(ctx)
	if fp3 == fp1 {
		t.Error("mount changes must change the fingerprint")
	}
	// disk2's device link disappears (pulled out).
	if err := os.Remove(filepath.Join(e.b.byIDDir, testConfig().Data[1].ID)); err != nil {
		t.Fatal(err)
	}
	if fp4, _ := e.b.Fingerprint(ctx); fp4 == fp3 {
		t.Error("a removed disk must change the fingerprint")
	}
}

func TestUnknownOp(t *testing.T) {
	e := newEnv(t)
	if _, err := e.b.PlanOp(context.Background(), "format-everything", nil); !errors.Is(err, storage.ErrUnknownOp) {
		t.Errorf("err = %v", err)
	}
}
