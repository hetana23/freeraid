package snapraid

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
)

func TestHdparmStandby(t *testing.T) {
	for m, want := range map[int]int{0: 0, 1: 12, 10: 120, 20: 240, 30: 241, 60: 242, 45: 242, 330: 251, 999: 251} {
		if got := hdparmStandby(m); got != want {
			t.Errorf("%d min: %d, want %d", m, got, want)
		}
	}
}

func TestSettingsDefaultsAndSave(t *testing.T) {
	e := newEnv(t)
	cfgPath, _ := addEnv(t, e)
	s := e.b.Settings()
	if s.Sync != "0 3 * * *" || s.ScrubPercent != 8 || !s.Autostart || s.SpindownMinutes != 30 || s.CreatePolicy != "mspmfs" {
		t.Fatalf("defaults: %+v", s)
	}
	// Defaults are stored as unset; changes are stored.
	s.Sync, s.SpindownMinutes, s.Autostart, s.Scrub = "0 2 * * 1", 0, false, "off"
	if err := e.b.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	saved, err := config.Load(cfgPath, false)
	if err != nil {
		t.Fatal(err)
	}
	sc := saved.Storage.SnapRAID
	if sc.Schedule.Sync != "0 2 * * 1" || sc.Schedule.Scrub != "off" || sc.Spindown() != 0 || sc.AutostartEnabled() ||
		sc.Schedule.ScrubPercent != 0 || sc.Pool.CreatePolicy != "" {
		t.Errorf("saved %+v", sc)
	}
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "create_policy") || strings.Contains(string(raw), "scrub_percent") {
		t.Errorf("defaults must not be written:\n%s", raw)
	}
	bad := e.b.Settings()
	bad.Sync = "every day"
	var r *storage.RefusedError
	if err := e.b.SaveSettings(bad); !errors.As(err, &r) {
		t.Errorf("bad cron: %v", err)
	}
	bad = e.b.Settings()
	bad.SpindownMinutes = 999
	if err := e.b.SaveSettings(bad); !errors.As(err, &r) {
		t.Errorf("bad spindown: %v", err)
	}
}

func TestSpindownOnlyHDDs(t *testing.T) {
	e := newEnv(t)
	l := e.b.lister.(*fakeLister)
	for i := range l.disks {
		l.disks[i].Rotational = l.disks[i].ID != e.b.cfg.Data[1].ID // disk2 is an SSD
	}
	m := 60
	e.b.cfg.SpindownMinutes = &m
	e.b.applySpindown(context.Background(), l.disks)
	var got []string
	for _, c := range e.run.calls {
		if strings.HasPrefix(c, "hdparm") {
			got = append(got, c)
		}
	}
	if len(got) != 3 || !strings.HasPrefix(got[0], "hdparm -S 242 ") || strings.Contains(strings.Join(got, " "), e.dev("sdd")) {
		t.Errorf("hdparm calls: %v", got)
	}
}
