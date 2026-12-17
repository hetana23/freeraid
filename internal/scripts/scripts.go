// Package scripts runs the user's own shell scripts — like Unraid's User
// Scripts plugin (docs/ko/design-settings.md): on a schedule, when the
// array starts or stops, or by hand, with the output kept for the screen.
//
// Each script is a folder on the boot USB, config/scripts/<name>/, with
// "script" (run by bash as root), "schedule" and "description". FAT32 keeps
// no exec bit, so bash is called directly. Output goes to RAM
// (/run/openraid/scripts/<name>.log, the last run, capped).
package scripts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/openraid/openraid/internal/config"
)

// Schedules besides a cron expression.
const (
	Off        = "off"
	ArrayStart = "array-start" // after the array (and shares, apps) started
	ArrayStop  = "array-stop"  // before the array stops; waited for, up to StopWait
)

// StopWait is how long a script run before the array stops may take.
var StopWait = 5 * time.Minute

// logCap is the most output kept from one run.
const logCap = 2 << 20

// Script is one script as the API shows it.
type Script struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Schedule    string `json:"schedule"`         // cron, off, array-start, array-stop
	Text        string `json:"script,omitempty"` // Get only
	Running     bool   `json:"running"`
	// The last run (since openraidd started): times RFC 3339, exit code
	// (-1: stopped or failed to start) and what started it.
	LastStart string `json:"lastStart,omitempty"`
	LastEnd   string `json:"lastEnd,omitempty"`
	LastExit  *int   `json:"lastExit,omitempty"`
	LastBy    string `json:"lastBy,omitempty"` // 사용자, 일정, 어레이 시작, 어레이 정지
}

// RefusedError is a request the manager will not carry out (shown to the user).
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// ErrNotFound: no script with that name.
var ErrNotFound = errors.New("not found")

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

type run struct {
	cmd   *exec.Cmd
	start time.Time
	end   time.Time
	exit  *int
	by    string
	done  chan struct{}
}

// Manager keeps the scripts and their runs.
type Manager struct {
	Dir      string // /boot/config/scripts
	LogDir   string // /run/openraid/scripts
	Writable bool
	// OnChange is called after a script's schedule may have changed.
	OnChange func()

	mu   sync.Mutex
	runs map[string]*run
}

// New returns a manager for the scripts in dir.
func New(dir string, writable bool) *Manager {
	return &Manager{Dir: dir, LogDir: "/run/openraid/scripts", Writable: writable, runs: map[string]*run{}}
}

func (m *Manager) read(name, file string) string {
	b, _ := os.ReadFile(filepath.Join(m.Dir, name, file))
	return strings.TrimSpace(string(b))
}

func (m *Manager) exists(name string) bool {
	_, err := os.Stat(filepath.Join(m.Dir, name, "script"))
	return nameRE.MatchString(name) && err == nil
}

// Names lists the scripts.
func (m *Manager) Names() []string {
	es, _ := os.ReadDir(m.Dir)
	var out []string
	for _, e := range es {
		if e.IsDir() && m.exists(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

func (m *Manager) info(name string) Script {
	s := Script{Name: name, Description: m.read(name, "description"), Schedule: m.read(name, "schedule")}
	if s.Schedule == "" {
		s.Schedule = Off
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runs[name]; r != nil {
		s.LastStart, s.LastBy = r.start.Format(time.RFC3339), r.by
		select {
		case <-r.done:
			s.LastEnd, s.LastExit = r.end.Format(time.RFC3339), r.exit
		default:
			s.Running = true
		}
	}
	return s
}

// List returns every script without its text.
func (m *Manager) List() []Script {
	out := []Script{}
	for _, n := range m.Names() {
		out = append(out, m.info(n))
	}
	return out
}

// Get returns one script with its text.
func (m *Manager) Get(name string) (Script, error) {
	if !m.exists(name) {
		return Script{}, ErrNotFound
	}
	s := m.info(name)
	b, err := os.ReadFile(filepath.Join(m.Dir, name, "script"))
	s.Text = string(b)
	return s, err
}

// ValidSchedule checks a schedule.
func ValidSchedule(s string) error {
	switch s {
	case "", Off, ArrayStart, ArrayStop:
		return nil
	}
	if _, err := cron.ParseStandard(s); err != nil {
		return fmt.Errorf("일정 %q 를 알 수 없습니다 (cron 5칸, 예: \"0 3 * * *\")", s)
	}
	return nil
}

// Save creates or replaces a script. old is its current name ("" for a
// new one); a different name renames it.
func (m *Manager) Save(old string, s Script) error {
	if !m.Writable {
		return &RefusedError{Reason: "설정 USB 에 쓸 수 없어 스크립트를 저장할 수 없습니다"}
	}
	if !nameRE.MatchString(s.Name) {
		return &RefusedError{Reason: "이름은 영문 소문자·숫자·-·_ 로 1~63자, 첫 글자는 영문자나 숫자여야 합니다"}
	}
	if err := ValidSchedule(s.Schedule); err != nil {
		return &RefusedError{Reason: err.Error()}
	}
	if strings.TrimSpace(s.Text) == "" {
		return &RefusedError{Reason: "스크립트 내용이 비어 있습니다"}
	}
	if len(s.Text) > 1<<20 {
		return &RefusedError{Reason: "스크립트가 너무 큽니다 (1 MB 까지)"}
	}
	switch {
	case old == "":
		if m.exists(s.Name) {
			return &RefusedError{Reason: "같은 이름의 스크립트가 있습니다"}
		}
	case !m.exists(old):
		return ErrNotFound
	case old != s.Name:
		if m.exists(s.Name) {
			return &RefusedError{Reason: "같은 이름의 스크립트가 있습니다"}
		}
		if m.running(old) {
			return &RefusedError{Reason: "실행 중인 스크립트는 이름을 바꿀 수 없습니다"}
		}
		if err := os.Rename(filepath.Join(m.Dir, old), filepath.Join(m.Dir, s.Name)); err != nil {
			return err
		}
	}
	dir := filepath.Join(m.Dir, s.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	text := strings.ReplaceAll(s.Text, "\r\n", "\n") // pasted from Windows
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	sched := s.Schedule
	if sched == "" {
		sched = Off
	}
	for file, v := range map[string]string{"script": text, "schedule": sched + "\n", "description": strings.TrimSpace(s.Description) + "\n"} {
		if err := writeSynced(filepath.Join(dir, file), []byte(v)); err != nil {
			return err
		}
	}
	m.changed()
	return nil
}

// Delete removes a script (stopping it first).
func (m *Manager) Delete(name string) error {
	if !m.Writable {
		return &RefusedError{Reason: "설정 USB 에 쓸 수 없습니다"}
	}
	if !m.exists(name) {
		return ErrNotFound
	}
	_ = m.Stop(name)
	if err := os.RemoveAll(filepath.Join(m.Dir, name)); err != nil {
		return err
	}
	_ = os.Remove(m.logPath(name))
	m.changed()
	return nil
}

func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

func (m *Manager) running(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[name]
	if r == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

func (m *Manager) logPath(name string) string { return filepath.Join(m.LogDir, name+".log") }

// Run starts a script in the background; by says what started it.
func (m *Manager) Run(name, by string) error {
	_, err := m.start(name, by)
	return err
}

func (m *Manager) start(name, by string) (*run, error) {
	if !m.exists(name) {
		return nil, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runs[name]; r != nil {
		select {
		case <-r.done:
		default:
			return nil, &RefusedError{Reason: "이미 실행 중입니다"}
		}
	}
	if err := os.MkdirAll(m.LogDir, 0o755); err != nil {
		return nil, err
	}
	out, err := os.Create(m.logPath(name))
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("bash", filepath.Join(m.Dir, name, "script"))
	cmd.Dir = "/tmp"
	cmd.Env = append(os.Environ(), "HOME=/root", "OPENRAID_SCRIPT="+name, "OPENRAID_TRIGGER="+by,
		"FREERAID_SCRIPT="+name, "FREERAID_TRIGGER="+by) // the names scripts written before the rename use
	w := &capped{w: out, left: logCap}
	cmd.Stdout, cmd.Stderr = w, w
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Stop ends its children too
	r := &run{cmd: cmd, start: time.Now(), by: by, done: make(chan struct{})}
	if err := cmd.Start(); err != nil {
		out.Close()
		code := -1
		r.exit, r.end = &code, time.Now()
		close(r.done)
		m.runs[name] = r
		return nil, fmt.Errorf("스크립트를 시작하지 못했습니다: %w", err)
	}
	m.runs[name] = r
	slog.Info("script started", "script", name, "by", by)
	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			code = -1
			if ee, ok := err.(*exec.ExitError); ok && ee.Exited() {
				code = ee.ExitCode()
			}
		}
		if w.cut {
			fmt.Fprintf(out, "\n… 출력이 %d MB 를 넘어 나머지는 버렸습니다\n", logCap>>20)
		}
		out.Close()
		m.mu.Lock()
		r.exit, r.end = &code, time.Now()
		m.mu.Unlock()
		close(r.done)
		slog.Info("script ended", "script", name, "exit", code)
	}()
	return r, nil
}

// Stop ends a running script and what it started (SIGTERM, then SIGKILL).
func (m *Manager) Stop(name string) error {
	m.mu.Lock()
	r := m.runs[name]
	m.mu.Unlock()
	if r == nil || !m.running(name) {
		return &RefusedError{Reason: "실행 중이 아닙니다"}
	}
	pg := -r.cmd.Process.Pid
	_ = syscall.Kill(pg, syscall.SIGTERM)
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(pg, syscall.SIGKILL)
		<-r.done
	}
	return nil
}

// Log returns the output of the last run.
func (m *Manager) Log(name string) (string, error) {
	if !m.exists(name) {
		return "", ErrNotFound
	}
	b, err := os.ReadFile(m.logPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// Scheduled returns the scripts with a cron schedule.
func (m *Manager) Scheduled() map[string]string {
	out := map[string]string{}
	for _, n := range m.Names() {
		if s := m.read(n, "schedule"); ValidSchedule(s) == nil && s != "" && s != Off && s != ArrayStart && s != ArrayStop {
			out[n] = s
		}
	}
	return out
}

// OnArray runs the scripts for an array event: ArrayStart ones in the
// background, ArrayStop ones waited for (up to StopWait each, then
// stopped) so they finish while the disks are still there.
func (m *Manager) OnArray(ctx context.Context, event string) {
	by := map[string]string{ArrayStart: "어레이 시작", ArrayStop: "어레이 정지"}[event]
	for _, n := range m.Names() {
		if m.read(n, "schedule") != event {
			continue
		}
		r, err := m.start(n, by)
		if err != nil {
			slog.Warn("script", "script", n, "err", err)
			continue
		}
		if event != ArrayStop {
			continue
		}
		select {
		case <-r.done:
		case <-ctx.Done():
			_ = m.Stop(n)
		case <-time.After(StopWait):
			slog.Warn("script took too long before the array stop; stopped", "script", n)
			_ = m.Stop(n)
		}
	}
}

// capped writes up to left bytes and drops the rest.
type capped struct {
	w    io.Writer
	left int
	cut  bool
	mu   sync.Mutex
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	if len(p) > c.left {
		p, c.cut = p[:c.left], true
	}
	c.left -= len(p)
	if len(p) > 0 {
		if _, err := c.w.Write(p); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func writeSynced(p string, data []byte) error {
	tmp := p + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	config.SyncFS(p) // FAT32 boot USB: data before the rename survives a power cut
	return nil
}
