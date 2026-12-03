// Package power turns the NAS off and on at set times every day —
// docs/ko/design-settings.md §8. The PC's clock wakes it up (RTC alarm).
package power

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/config"
)

// Status is GET /system/power-schedule.
type Status struct {
	Supported bool   `json:"supported"`
	Off       string `json:"off"` // "00:30", "" when not used
	On        string `json:"on"`
	// Missed are scheduled tasks that fall into the time the NAS is off.
	Missed []string `json:"missed,omitempty"`
}

// RefusedError is a request that cannot be done as asked.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// Manager keeps the schedule.
type Manager struct {
	ConfigPath string
	Writable   bool
	RTC        string                                           // sysfs folder of the clock
	Missed     func(within func(clock time.Time) bool) []string // tasks that would not run
	Busy       func() bool                                      // a job runs: wait for it
	Notify     func(title, msg string)
	Shutdown   func()

	mu      sync.Mutex
	set     config.PowerSchedule
	started time.Time
	due     time.Time // switch-off time that has come
}

// New returns a manager for the saved settings.
func New(configPath string, writable bool, set config.PowerSchedule) *Manager {
	return &Manager{ConfigPath: configPath, Writable: writable, RTC: "/sys/class/rtc/rtc0", set: set, started: time.Now()}
}

func minutes(hhmm string) (int, error) {
	t, err := time.Parse("15:04", hhmm)
	return t.Hour()*60 + t.Minute(), err
}

// within tells whether a clock time lies in the off period.
func within(s config.PowerSchedule) func(time.Time) bool {
	off, err1 := minutes(s.Off)
	on, err2 := minutes(s.On)
	return func(t time.Time) bool {
		if err1 != nil || err2 != nil {
			return false
		}
		m := t.Hour()*60 + t.Minute()
		return (m-off+1440)%1440 < (on-off+1440)%1440
	}
}

func (m *Manager) missed(s config.PowerSchedule) []string {
	if s.Off == "" || m.Missed == nil {
		return nil
	}
	return m.Missed(within(s))
}

func (m *Manager) supported() bool {
	_, err := os.Stat(filepath.Join(m.RTC, "wakealarm"))
	return err == nil
}

// Status reports the schedule.
func (m *Manager) Status() Status {
	m.mu.Lock()
	s := m.set
	m.mu.Unlock()
	return Status{Supported: m.supported(), Off: s.Off, On: s.On, Missed: m.missed(s)}
}

// Save changes the schedule (both empty: off).
func (m *Manager) Save(s config.PowerSchedule) error {
	if s != (config.PowerSchedule{}) {
		off, err1 := minutes(s.Off)
		on, err2 := minutes(s.On)
		switch {
		case !m.supported():
			return &RefusedError{"이 PC 는 정해진 시각에 켜는 기능이 없습니다"}
		case err1 != nil || err2 != nil:
			return &RefusedError{"시각은 00:30 같은 형식이어야 합니다"}
		case (on-off+1440)%1440 < 30 || (off-on+1440)%1440 < 30:
			return &RefusedError{"끄는 시각과 켜는 시각은 30분 이상 떨어져야 합니다"}
		}
		if l := m.missed(s); len(l) > 0 {
			return &RefusedError{"꺼져 있는 동안 예약된 작업이 있습니다: " + strings.Join(l, ", ") + ". 먼저 그 작업의 시각을 켜져 있는 시간으로 바꾸세요"}
		}
	}
	if !m.Writable {
		return &RefusedError{"설정이 부팅 USB에 저장되지 않는 상태라 바꿀 수 없습니다"}
	}
	cfg, err := config.Load(m.ConfigPath, false)
	if err != nil {
		return err
	}
	cfg.System.PowerSchedule = s
	if err := config.Save(m.ConfigPath, cfg); err != nil {
		return err
	}
	m.mu.Lock()
	was := m.set
	m.set, m.due = s, time.Time{}
	m.mu.Unlock()
	if s.Off == "" && was.Off != "" {
		m.clear() // one may still be waiting
	}
	return nil
}

// Watch runs until ctx ends.
func (m *Manager) Watch(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			m.tick(now.In(time.Local))
		}
	}
}

func (m *Manager) tick(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.set.Off == "" {
		return
	}
	// Someone who turns the NAS on at that very minute wants it on.
	if now.Format("15:04") == m.set.Off && m.due.IsZero() && now.Sub(m.started) > 3*time.Minute {
		m.due = now
	}
	if m.due.IsZero() {
		return
	}
	on := next(now, m.set.On)
	if !within(m.set)(now) || on.Sub(now) < 15*time.Minute {
		m.due = time.Time{} // a long job took most of the night: stay on
		return
	}
	if m.Busy != nil && m.Busy() {
		return
	}
	m.due = time.Time{}
	if err := m.alarm(on.Sub(now)); err != nil {
		slog.Error("scheduled power off", "err", err)
		m.Notify("예약 종료를 하지 않았습니다", "다시 켜지는 알람을 맞추지 못해 NAS 를 켜 둡니다: "+err.Error())
		return
	}
	slog.Info("scheduled power off", "on", on.Format(time.RFC3339))
	go m.Shutdown()
}

func next(now time.Time, hhmm string) time.Time {
	min, _ := minutes(hhmm)
	t := time.Date(now.Year(), now.Month(), now.Day(), min/60, min%60, 0, 0, now.Location())
	if !t.After(now) {
		t = time.Date(now.Year(), now.Month(), now.Day()+1, min/60, min%60, 0, 0, now.Location())
	}
	return t
}

// BeforeShutdown is for a shutdown outside the schedule: with wake the NAS
// still comes on at the set time, without (power failure) it stays off. An
// alarm set in the BIOS is left alone when there is no schedule.
func (m *Manager) BeforeShutdown(wake bool, now time.Time) {
	m.mu.Lock()
	s := m.set
	m.mu.Unlock()
	switch {
	case s.Off == "":
	case !wake:
		m.clear()
	default:
		if err := m.alarm(next(now, s.On).Sub(now)); err != nil {
			slog.Error("wake-up alarm", "err", err)
		}
	}
}

func (m *Manager) clear() { _ = os.WriteFile(filepath.Join(m.RTC, "wakealarm"), []byte("0"), 0o644) }

// alarm sets the clock's alarm. It counts in the clock's own time, which is
// not UTC on every PC.
func (m *Manager) alarm(in time.Duration) error {
	read := func(f string) (int64, error) {
		b, err := os.ReadFile(filepath.Join(m.RTC, f))
		if err != nil {
			return 0, err
		}
		return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	now, err := read("since_epoch")
	if err != nil {
		return err
	}
	at := now + int64(in.Seconds())
	p := filepath.Join(m.RTC, "wakealarm")
	m.clear() // an old alarm must go first
	if err := os.WriteFile(p, []byte(strconv.FormatInt(at, 10)), 0o644); err != nil {
		return err
	}
	if got, err := read("wakealarm"); err != nil || got != at {
		return errors.Join(fmt.Errorf("the clock did not keep the alarm"), err)
	}
	return nil
}
