// Package storage defines the storage backend abstraction.
//
// Every array implementation (mock, SnapRAID+mergerfs, NonRAID, ...) satisfies
// Backend, so the API and UI never depend on a specific parity technology.
package storage

import "context"

// DiskRole is what a disk is used for.
type DiskRole string

const (
	RoleParity     DiskRole = "parity"
	RoleData       DiskRole = "data"
	RoleCache      DiskRole = "cache"
	RoleUnassigned DiskRole = "unassigned"
)

// DiskState is the runtime state of a disk.
type DiskState string

const (
	DiskActive  DiskState = "active"  // spinning / in use
	DiskStandby DiskState = "standby" // spun down
	DiskMissing DiskState = "missing" // assigned but not present
	DiskFailed  DiskState = "failed"  // disabled due to errors
)

// Disk describes one physical device.
type Disk struct {
	ID        string    `json:"id"`     // stable identifier (e.g. by-id path)
	Name      string    `json:"name"`   // slot name: parity, disk1, cache ...
	Device    string    `json:"device"` // kernel device, e.g. /dev/sdb
	Model     string    `json:"model"`
	Serial    string    `json:"serial"`
	SizeBytes uint64    `json:"sizeBytes"`
	UsedBytes uint64    `json:"usedBytes"`
	Role      DiskRole  `json:"role"`
	State     DiskState `json:"state"`
	TempC     *int      `json:"tempC"` // nil when unknown or spun down
	// SMARTKnown is false when SMART could not be read (no smartctl, no
	// permission, unsupported device); SMARTOK is meaningless then.
	SMARTKnown bool     `json:"smartKnown"`
	SMARTOK    bool     `json:"smartOk"`
	Warnings   []string `json:"warnings"`
	Rotational bool     `json:"rotational"` // HDD (true) or SSD/NVMe (false)
	Transport  string   `json:"transport"`  // sata, nvme, usb, ... (empty if unknown)
	// System marks the disk holding the running OS; it must never be
	// assigned to the array.
	System bool `json:"system"`
}

// ArrayState is the overall state of the protected array.
type ArrayState string

const (
	ArrayStopped  ArrayState = "stopped"
	ArrayStarted  ArrayState = "started"
	ArrayDegraded ArrayState = "degraded"
	ArraySyncing  ArrayState = "syncing"
)

// ParityMode tells how parity is maintained.
type ParityMode string

const (
	ParityRealtime ParityMode = "realtime" // e.g. NonRAID
	ParitySnapshot ParityMode = "snapshot" // e.g. SnapRAID (scheduled sync)
	ParityNone     ParityMode = "none"
)

// ArrayStatus summarizes the array.
type ArrayStatus struct {
	State       ArrayState `json:"state"`
	ParityMode  ParityMode `json:"parityMode"`
	Protected   bool       `json:"protected"`
	SizeBytes   uint64     `json:"sizeBytes"` // usable capacity (data disks)
	UsedBytes   uint64     `json:"usedBytes"`
	ParityDisks int        `json:"parityDisks"`
	DataDisks   int        `json:"dataDisks"`
	// ParityCheck is the last or current parity check; nil if none has run.
	ParityCheck *ParityCheck `json:"parityCheck"`
}

// ParityCheck reports a parity check (scrub) run.
type ParityCheck struct {
	Running          bool    `json:"running"`
	ProgressPct      float64 `json:"progressPct"`
	SpeedBytesPerSec uint64  `json:"speedBytesPerSec"`
	ETASeconds       int64   `json:"etaSeconds"`
	Errors           int     `json:"errors"`
}

// Backend is implemented by every storage technology.
type Backend interface {
	// Name identifies the backend, e.g. "mock" or "snapraid".
	Name() string
	Disks(ctx context.Context) ([]Disk, error)
	Array(ctx context.Context) (ArrayStatus, error)
}

// Summarize derives capacity and protection numbers from a disk list.
// Backends can use it so the math lives in one place.
func Summarize(disks []Disk, state ArrayState, mode ParityMode) ArrayStatus {
	s := ArrayStatus{State: state, ParityMode: mode}
	for _, d := range disks {
		switch d.Role {
		case RoleData:
			s.DataDisks++
			s.SizeBytes += d.SizeBytes
			s.UsedBytes += d.UsedBytes
		case RoleParity:
			s.ParityDisks++
		}
	}
	s.Protected = s.ParityDisks > 0 && mode != ParityNone &&
		(state == ArrayStarted || state == ArraySyncing)
	return s
}
