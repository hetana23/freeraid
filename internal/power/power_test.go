package power

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
)

func newEnv(t *testing.T) (*Manager, chan bool) {
	d := t.TempDir()
	if err := config.Save(filepath.Join(d, "c.yaml"), config.Default()); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "since_epoch"), []byte("1000\n"), 0o644)
	os.WriteFile(filepath.Join(d, "wakealarm"), nil, 0o644)
	m, off := New(filepath.Join(d, "c.yaml"), true, config.PowerSchedule{}), make(chan bool, 9)
	m.RTC, m.Shutdown, m.Notify = d, func() { off <- true }, func(string, string) {}
	m.started = time.Time{}
	return m, off
}

func isOff(c chan bool) bool {
	select {
	case <-c:
		return true
	case <-time.After(50 * time.Millisecond):
		return false
	}
}

func at(h, m int) time.Time { return time.Date(2026, 12, 3, h, m, 5, 0, time.Local) }

func TestSave(t *testing.T) {
	m, _ := newEnv(t)
	var r *RefusedError
	for _, s := range []config.PowerSchedule{{Off: "1", On: "07:00"}, {Off: "07:00", On: "07:10"}, {Off: "07:10", On: "07:00"}, {Off: "07:00"}} {
		if err := m.Save(s); !errors.As(err, &r) {
			t.Errorf("%v: %v", s, err)
		}
	}
	m.Missed = func(in func(time.Time) bool) []string {
		if in(at(2, 15)) {
			return []string{"동기화 02:15"}
		}
		return nil
	}
	if err := m.Save(config.PowerSchedule{Off: "23:30", On: "07:00"}); !errors.As(err, &r) || !strings.Contains(r.Reason, "02:15") {
		t.Errorf("a missed sync: %v", err)
	}
	if err := m.Save(config.PowerSchedule{Off: "03:00", On: "07:00"}); err != nil {
		t.Error(err)
	}
	if err := m.Save(config.PowerSchedule{}); err != nil || m.Status().Off != "" {
		t.Error(err)
	}
}

func TestTick(t *testing.T) {
	m, off := newEnv(t)
	m.set = config.PowerSchedule{Off: "23:30", On: "07:00"}
	m.tick(at(23, 29))
	if isOff(off) {
		t.Error("too early")
	}
	busy := true
	m.Busy = func() bool { return busy }
	m.tick(at(23, 30))
	if isOff(off) {
		t.Error("must wait for the job")
	}
	busy = false
	m.tick(at(23, 59))
	if !isOff(off) {
		t.Error("off after the job")
	}
	// 7 h 0 min 55 s later, in the clock's own time.
	if b, _ := os.ReadFile(filepath.Join(m.RTC, "wakealarm")); string(b) != strconv.Itoa(1000+7*3600+55) {
		t.Errorf("alarm %s", b)
	}
	// Turned on at the switch-off minute: stays on.
	m.started = at(23, 29)
	m.tick(at(23, 30))
	if isOff(off) {
		t.Error("just started")
	}
	// No alarm, no shutdown.
	m.started = time.Time{}
	os.Remove(filepath.Join(m.RTC, "since_epoch"))
	m.tick(at(23, 30))
	if isOff(off) {
		t.Error("would never come back on")
	}
}

func TestBeforeShutdown(t *testing.T) {
	m, _ := newEnv(t)
	alarm := func() string { b, _ := os.ReadFile(filepath.Join(m.RTC, "wakealarm")); return string(b) }
	if m.BeforeShutdown(true, at(20, 0)); alarm() != "" {
		t.Error("no schedule: the BIOS alarm is not ours")
	}
	m.set = config.PowerSchedule{Off: "23:30", On: "07:00"}
	if m.BeforeShutdown(true, at(20, 0)); alarm() != strconv.Itoa(1000+11*3600-5) {
		t.Errorf("alarm %s", alarm())
	}
	if m.BeforeShutdown(false, at(20, 0)); alarm() != "0" {
		t.Error("stays off after a power failure")
	}
	m.BeforeShutdown(true, at(20, 0))
	if err := m.Save(config.PowerSchedule{}); err != nil || alarm() != "0" {
		t.Error("turning the schedule off removes the alarm", err)
	}
}
