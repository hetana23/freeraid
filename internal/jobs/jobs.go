// Package jobs runs long storage operations (parity sync, scrub, later
// rebuilds) in the background — docs/ko/design-snapraid-backend.md §6.3.
//
// Only one job runs at a time: a sync racing a disk replacement is exactly
// the kind of accident the design rules out.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

// State of a job.
type State string

const (
	Running   State = "running"
	Succeeded State = "succeeded"
	Failed    State = "failed"
	Cancelled State = "cancelled"
	// Refused: the operation's own safety check declined to run it
	// (e.g. the sync guard). Nothing was changed.
	Refused State = "refused"
)

// Job is one run of an operation.
type Job struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"`    // sync, scrub, ...
	Trigger   string           `json:"trigger"` // manual | schedule
	State     State            `json:"state"`
	Progress  storage.Progress `json:"progress"`
	Log       []string         `json:"log"` // last lines of output
	StartedAt time.Time        `json:"startedAt"`
	EndedAt   *time.Time       `json:"endedAt"`
	Error     string           `json:"error,omitempty"`
	Reasons   []string         `json:"reasons,omitempty"` // why it was refused
}

// Func is the work of a job. report updates progress; log records a line.
type Func func(ctx context.Context, report func(storage.Progress), log func(string)) error

var (
	ErrBusy       = errors.New("another job is running")
	ErrNotFound   = errors.New("no such job")
	ErrNotRunning = errors.New("job is not running")
)

const (
	maxLog     = 200
	maxHistory = 50
)

// unfinished lists the jobs a power cut must not make vanish: someone may
// think that all files arrived and erase the old disks.
var unfinished = map[string]bool{"copy-in": true}

// Manager runs jobs one at a time and keeps their history.
type Manager struct {
	persistPath string
	now         func() time.Time
	onFinish    func(Job)

	mu       sync.Mutex
	current  *Job
	cancel   context.CancelFunc
	history  []Job // newest first
	loaded   bool
	seq      int
	finished chan struct{} // closed when the current job ends (tests)
}

// NewManager keeps history in memory and, when persistPath's directory
// exists (the array is up), in that file. onFinish may be nil.
func NewManager(persistPath string, onFinish func(Job)) *Manager {
	return &Manager{persistPath: persistPath, now: time.Now, onFinish: onFinish}
}

// Start runs fn in the background, or returns ErrBusy.
func (m *Manager) Start(kind, trigger string, fn Func) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		return Job{}, fmt.Errorf("%w: %s %s", ErrBusy, m.current.Kind, m.current.ID)
	}
	m.seq++
	now := m.now()
	j := &Job{
		ID:        fmt.Sprintf("%s-%s-%d", kind, now.UTC().Format("20060102T150405"), m.seq),
		Kind:      kind,
		Trigger:   trigger,
		State:     Running,
		StartedAt: now,
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.current, m.cancel = j, cancel
	m.finished = make(chan struct{})
	if unfinished[kind] {
		m.persistLocked()
	}
	go m.run(ctx, j, fn, m.finished)
	return m.snapshot(j), nil
}

func (m *Manager) run(ctx context.Context, j *Job, fn Func, done chan struct{}) {
	defer close(done)
	report := func(p storage.Progress) {
		m.mu.Lock()
		j.Progress = p
		m.mu.Unlock()
	}
	logLine := func(s string) {
		m.mu.Lock()
		j.Log = append(j.Log, s)
		if len(j.Log) > maxLog {
			j.Log = j.Log[len(j.Log)-maxLog:]
		}
		m.mu.Unlock()
	}

	err := fn(ctx, report, logLine)

	m.mu.Lock()
	end := m.now()
	j.EndedAt = &end
	switch g, isGuard := storage.IsGuard(err); {
	case err == nil:
		j.State = Succeeded
		j.Progress.Percent = 100
	case isGuard:
		j.State, j.Reasons = Refused, g.Reasons
	case errors.Is(err, context.Canceled):
		j.State = Cancelled
	default:
		j.State, j.Error = Failed, err.Error()
	}
	finished := m.snapshot(j)
	m.history = append([]Job{finished}, m.history...)
	if len(m.history) > maxHistory {
		m.history = m.history[:maxHistory]
	}
	m.current, m.cancel = nil, nil
	m.persistLocked()
	m.mu.Unlock()

	slog.Info("job finished", "id", finished.ID, "state", finished.State, "error", finished.Error)
	if m.onFinish != nil {
		m.onFinish(finished)
	}
}

// Cancel stops the running job with the given id.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil || m.current.ID != id {
		for _, h := range m.history {
			if h.ID == id {
				return ErrNotRunning
			}
		}
		return ErrNotFound
	}
	m.cancel()
	return nil
}

// Current returns the running job, if any.
func (m *Manager) Current() (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil {
		return Job{}, false
	}
	return m.snapshot(m.current), true
}

// List returns the running job (if any) followed by history, newest first.
func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	out := make([]Job, 0, len(m.history)+1)
	if m.current != nil {
		out = append(out, m.snapshot(m.current))
	}
	for _, h := range m.history {
		out = append(out, h)
	}
	return out
}

// Get returns one job.
func (m *Manager) Get(id string) (Job, error) {
	for _, j := range m.List() {
		if j.ID == id {
			return j, nil
		}
	}
	return Job{}, ErrNotFound
}

// Wait blocks until the current job (if any) ends. For tests and shutdown.
func (m *Manager) Wait() {
	m.mu.Lock()
	ch := m.finished
	m.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

func (m *Manager) snapshot(j *Job) Job {
	c := *j
	c.Log = append([]string(nil), j.Log...)
	c.Reasons = append([]string(nil), j.Reasons...)
	return c
}

// loadLocked merges history saved by a previous boot, once the file is
// reachable (the pool mounts after the daemon starts).
func (m *Manager) loadLocked() {
	if m.loaded || m.persistPath == "" {
		return
	}
	data, err := os.ReadFile(m.persistPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && dirExists(filepath.Dir(m.persistPath)) {
			m.loaded = true // reachable, just empty
		}
		return
	}
	var saved []Job
	if err := json.Unmarshal(data, &saved); err != nil {
		slog.Warn("ignoring unreadable job history", "path", m.persistPath, "err", err)
		m.loaded = true
		return
	}
	cut := false
	seen := map[string]bool{}
	for _, h := range m.history {
		seen[h.ID] = true
	}
	for _, s := range saved {
		if !seen[s.ID] && (m.current == nil || m.current.ID != s.ID) {
			if s.State == Running {
				cut = true
				s.State, s.EndedAt = Failed, &s.StartedAt
				s.Error = "중간에 끊겼습니다 (전원이 꺼졌거나 다시 시작됨). 다시 실행하면 이어서 합니다. 끝나기 전에는 원본 디스크를 지우지 마세요"
				if m.onFinish != nil {
					go m.onFinish(s)
				}
			}
			m.history = append(m.history, s)
		}
	}
	if len(m.history) > maxHistory {
		m.history = m.history[:maxHistory]
	}
	m.loaded = true
	if cut {
		m.persistLocked() // told once
	}
}

func (m *Manager) persistLocked() {
	if m.persistPath == "" || !dirExists(filepath.Dir(m.persistPath)) {
		return // array not up: keep history in memory until it is
	}
	m.loadLocked()
	all := m.history
	if m.current != nil && unfinished[m.current.Kind] {
		all = append([]Job{m.snapshot(m.current)}, all...)
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return
	}
	if err := writeDurable(m.persistPath, data); err != nil {
		slog.Warn("save job history", "err", err)
	}
}

// writeDurable replaces path so that after a power loss either the old or
// the new content is on disk, never a stale or empty file: write a temp
// file, fsync it, rename, fsync the directory. (Found in the VM: without the
// fsyncs a hard reset right after a job lost its history entry.)
func writeDurable(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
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
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	_ = d.Sync() // may be a no-op on FUSE (mergerfs)
	// The history lives on the mergerfs pool. Directory fsync does not reach
	// the XFS disk underneath through FUSE, so the rename could still be lost
	// on power failure (seen in the VM). A global sync flushes the real
	// filesystems; it only runs when a job finishes.
	syscall.Sync()
	return nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
