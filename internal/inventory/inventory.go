// Package inventory describes the user-facing resources shown on the
// dashboard: shares, apps (containers) and virtual machines.
//
// Each will get a real implementation (Samba/NFS, Docker, libvirt). Until
// then Mock provides realistic sample data for UI development.
package inventory

import "context"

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

// Provider lists inventory items.
type Provider interface {
	Shares(ctx context.Context) ([]Share, error)
	Apps(ctx context.Context) ([]App, error)
	VMs(ctx context.Context) ([]VM, error)
}

const gb = uint64(1_000_000_000)

// Mock returns fixed sample data.
type Mock struct{}

// Shares implements Provider.
func (Mock) Shares(context.Context) ([]Share, error) {
	return []Share{
		{Name: "media", Comment: "영화, TV", UsedBytes: 7_200 * gb, SMB: true, NFS: true},
		{Name: "photos", Comment: "Immich 라이브러리", UsedBytes: 1_900 * gb, SMB: true, UseCache: true},
		{Name: "backup", Comment: "PC 백업", UsedBytes: 1_100 * gb, SMB: true},
		{Name: "docs", Comment: "문서", UsedBytes: 120 * gb, SMB: true, UseCache: true},
		{Name: "appdata", Comment: "앱 설정", UsedBytes: 85 * gb, UseCache: true},
	}, nil
}

// Apps implements Provider.
func (Mock) Apps(context.Context) ([]App, error) {
	return []App{
		{Name: "Jellyfin", Image: "jellyfin/jellyfin", WebURL: ":8096", State: AppRunning, CPUPercent: 3.2, MemBytes: 612_000_000, UpdateAvailable: true},
		{Name: "Immich", Image: "ghcr.io/immich-app/immich-server", WebURL: ":2283", State: AppRunning, CPUPercent: 1.1, MemBytes: 1_480_000_000},
		{Name: "Nextcloud", Image: "nextcloud", WebURL: ":8443", State: AppRunning, CPUPercent: 0.4, MemBytes: 350_000_000},
		{Name: "Vaultwarden", Image: "vaultwarden/server", WebURL: ":8222", State: AppRunning, CPUPercent: 0.0, MemBytes: 42_000_000},
		{Name: "Home Assistant", Image: "homeassistant/home-assistant", WebURL: ":8123", State: AppStopped},
	}, nil
}

// VMs implements Provider.
func (Mock) VMs(context.Context) ([]VM, error) {
	return []VM{
		{Name: "win11", OS: "Windows 11", State: VMRunning, VCPUs: 4, MemBytes: 8 * gb},
		{Name: "ubuntu-test", OS: "Ubuntu 26.04", State: VMStopped, VCPUs: 2, MemBytes: 4 * gb},
	}, nil
}
