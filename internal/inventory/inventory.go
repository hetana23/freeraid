// Package inventory describes the user-facing resources shown on the
// dashboard: shares, apps (containers), virtual machines, network interfaces
// and notifications.
//
// Each will get a real implementation (Samba/NFS, Docker, libvirt, netlink,
// an event log). Until then Mock provides sample data for UI development that
// matches DESIGN_GUIDE.md §4.
package inventory

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// ErrNotFound is returned when a named item does not exist.
var ErrNotFound = errors.New("not found")

// Share is a network share backed by the array or a pool.
type Share struct {
	Name      string `json:"name"`
	Comment   string `json:"comment"`
	UsedBytes uint64 `json:"usedBytes"`
	SMB       bool   `json:"smb"`
	NFS       bool   `json:"nfs"`
	UseCache  bool   `json:"useCache"`
}

// AppState is the container state.
type AppState string

const (
	AppRunning AppState = "running"
	AppStopped AppState = "stopped"
)

// App is a containerized application.
type App struct {
	Name            string   `json:"name"`
	Image           string   `json:"image"`
	WebURL          string   `json:"webUrl"` // empty if the app has no web UI
	State           AppState `json:"state"`
	CPUPercent      float64  `json:"cpuPercent"`
	MemBytes        uint64   `json:"memBytes"`
	UpdateAvailable bool     `json:"updateAvailable"`
}

// VMState is the virtual machine state.
type VMState string

const (
	VMRunning VMState = "running"
	VMStopped VMState = "stopped"
	VMPaused  VMState = "paused"
)

// VM is a virtual machine.
type VM struct {
	Name     string  `json:"name"`
	OS       string  `json:"os"`
	State    VMState `json:"state"`
	VCPUs    int     `json:"vcpus"`
	MemBytes uint64  `json:"memBytes"`
}

// NetInterface is a network interface with its current throughput.
type NetInterface struct {
	Name      string  `json:"name"`
	Up        bool    `json:"up"`
	SpeedMbps int     `json:"speedMbps"`
	RxBps     float64 `json:"rxBytesPerSec"`
	TxBps     float64 `json:"txBytesPerSec"`
}

// Level is a notification severity.
type Level string

const (
	LevelOK     Level = "ok"
	LevelWarn   Level = "warn"
	LevelDanger Level = "danger"
)

// Notification is a system event shown to the user.
type Notification struct {
	ID      string    `json:"id"`
	Level   Level     `json:"level"`
	Message string    `json:"message"`
	Time    time.Time `json:"time"`
}

// Provider lists and controls inventory items.
type Provider interface {
	Shares(ctx context.Context) ([]Share, error)
	Apps(ctx context.Context) ([]App, error)
	SetAppRunning(ctx context.Context, name string, running bool) error
	VMs(ctx context.Context) ([]VM, error)
	Interfaces(ctx context.Context) ([]NetInterface, error)
	Notifications(ctx context.Context) ([]Notification, error)
}

const (
	mb = 1_000_000.0
	gb = uint64(1_000_000_000)
)

// Mock is an in-memory Provider. App start/stop changes its state so the UI
// can be exercised end to end.
type Mock struct {
	mu      sync.Mutex
	apps    []App
	started time.Time
	now     func() time.Time
}

// NewMock returns sample data matching DESIGN_GUIDE.md §4.
func NewMock() *Mock {
	return &Mock{
		started: time.Now(),
		now:     time.Now,
		apps: []App{
			{Name: "Jellyfin", Image: "jellyfin/jellyfin", WebURL: ":8096", State: AppRunning, CPUPercent: 3.2, MemBytes: 612_000_000, UpdateAvailable: true},
			{Name: "Immich", Image: "ghcr.io/immich-app/immich-server", WebURL: ":2283", State: AppRunning, CPUPercent: 1.1, MemBytes: 1_480_000_000},
			{Name: "Nextcloud", Image: "nextcloud", WebURL: ":8443", State: AppRunning, CPUPercent: 0.4, MemBytes: 350_000_000},
			{Name: "Vaultwarden", Image: "vaultwarden/server", WebURL: ":8222", State: AppRunning, CPUPercent: 0.1, MemBytes: 42_000_000},
			{Name: "Home Assistant", Image: "homeassistant/home-assistant", WebURL: ":8123", State: AppStopped},
		},
	}
}

// Shares implements Provider.
func (m *Mock) Shares(context.Context) ([]Share, error) {
	return []Share{
		{Name: "media", Comment: "영화, TV", UsedBytes: 7_200 * gb, SMB: true, NFS: true},
		{Name: "photos", Comment: "Immich 라이브러리", UsedBytes: 1_900 * gb, SMB: true, UseCache: true},
		{Name: "backup", Comment: "PC 백업", UsedBytes: 1_100 * gb, SMB: true},
		{Name: "docs", Comment: "문서", UsedBytes: 120 * gb, SMB: true, UseCache: true},
		{Name: "appdata", Comment: "앱 설정", UsedBytes: 85 * gb, UseCache: true},
	}, nil
}

// Apps implements Provider.
func (m *Mock) Apps(context.Context) ([]App, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]App, len(m.apps))
	copy(out, m.apps)
	return out, nil
}

// SetAppRunning implements Provider.
func (m *Mock) SetAppRunning(_ context.Context, name string, running bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.apps {
		if m.apps[i].Name != name {
			continue
		}
		if running {
			m.apps[i].State = AppRunning
			if m.apps[i].MemBytes == 0 {
				m.apps[i].MemBytes = 180_000_000
			}
		} else {
			m.apps[i].State = AppStopped
			m.apps[i].CPUPercent, m.apps[i].MemBytes = 0, 0
		}
		return nil
	}
	return ErrNotFound
}

// VMs implements Provider.
func (m *Mock) VMs(context.Context) ([]VM, error) {
	return []VM{
		{Name: "win11", OS: "Windows 11", State: VMRunning, VCPUs: 4, MemBytes: 8 * gb},
		{Name: "ubuntu-test", OS: "Ubuntu 26.04", State: VMPaused, VCPUs: 2, MemBytes: 4 * gb},
	}, nil
}

// Interfaces implements Provider. Throughput wobbles gently around
// ↓12.4 MB/s ↑1.2 MB/s so a sparkline has something to draw.
func (m *Mock) Interfaces(context.Context) ([]NetInterface, error) {
	t := m.now().Sub(m.started).Seconds()
	wobble := func(base, period float64) float64 { return base * (1 + 0.15*math.Sin(t/period)) }
	return []NetInterface{
		{Name: "eth0", Up: true, SpeedMbps: 2500, RxBps: wobble(12.4*mb, 7), TxBps: wobble(1.2*mb, 11)},
	}, nil
}

// Notifications implements Provider. Times are relative to now so the UI
// shows "5분 전" and similar.
func (m *Mock) Notifications(context.Context) ([]Notification, error) {
	now := m.now()
	return []Notification{
		{ID: "n3", Level: LevelDanger, Message: "disk2 온도 56°C — 냉각 상태를 확인하세요", Time: now.Add(-5 * time.Minute)},
		{ID: "n2", Level: LevelWarn, Message: "Jellyfin 업데이트가 있습니다", Time: now.Add(-2 * time.Hour)},
		{ID: "n1", Level: LevelOK, Message: "백업 작업이 완료되었습니다", Time: now.Add(-26 * time.Hour)},
	}, nil
}
