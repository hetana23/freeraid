package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Plan is a preview of a storage operation — docs/ko/design-snapraid-backend.md §6.1.
// Nothing changes until the plan is applied; applying re-checks the disk
// state (Fingerprint) and, if any disk is in Destroys, needs the user's
// explicit acknowledgement that its data will be erased.
type Plan struct {
	ID       string    `json:"id"`
	Op       string    `json:"op"`
	Title    string    `json:"title"`
	Steps    []Step    `json:"steps"`
	Warnings []string  `json:"warnings"`
	Destroys []DiskRef `json:"destroys"` // disks whose data will be erased
	// Confirm is what the user must tick when nothing is erased but files are
	// still at risk ("": nothing).
	Confirm     string    `json:"confirm,omitempty"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	// Params are the op's parameters, kept so Apply runs exactly what was previewed.
	Params json.RawMessage `json:"params,omitempty"`
}

// Step is one line of the preview.
type Step struct {
	Title       string `json:"title"`
	Destructive bool   `json:"destructive"`
}

// DiskRef identifies a disk in a plan.
type DiskRef struct {
	Slot      string `json:"slot"` // disk2, parity1, or "" for an unassigned disk
	ID        string `json:"id"`
	Device    string `json:"device"`
	Model     string `json:"model"`
	Serial    string `json:"serial"`
	SizeBytes uint64 `json:"sizeBytes"`
	Contents  string `json:"contents,omitempty"` // what would be lost (filled by the API)
}

// Planner is implemented by backends that support planned operations.
type Planner interface {
	// PlanOp builds a plan without changing anything. ID, timestamps and
	// expiry are filled in by the caller.
	PlanOp(ctx context.Context, op string, params json.RawMessage) (Plan, error)
	// Fingerprint summarizes the disk state a plan depends on.
	Fingerprint(ctx context.Context) (string, error)
	// ApplyOp performs a previously previewed plan.
	ApplyOp(ctx context.Context, p Plan, report func(Progress)) error
}

var (
	// ErrUnknownOp: the backend does not offer this operation.
	ErrUnknownOp = errors.New("unknown operation")
	// ErrStale: the disks changed since the plan was made; plan again.
	ErrStale = errors.New("disk state changed since the plan was made")
)

// RefusedError means an operation cannot be planned in the current state
// (e.g. stopping the array while a sync runs). Nothing was changed.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// RAIDSource is a set of disks from another Linux NAS (a Synology SHR or
// Basic volume, a plain mdadm array) that the migration assistant can
// assemble read-only and copy from — docs/ko/design-migration.md §4.
type RAIDSource struct {
	Host    string      `json:"host"`    // NAS host name from the md superblocks (e.g. DiskStation)
	Disks   []string    `json:"disks"`   // kernel names of the disks involved
	Arrays  []RAIDArray `json:"arrays"`  // data arrays (system/swap arrays are left out)
	Problem string      `json:"problem"` // why it cannot be copied now ("" = ready)
}

// RAIDArray is one md array of a RAIDSource.
type RAIDArray struct {
	UUID    string   `json:"uuid"`
	Name    string   `json:"name"`    // e.g. DiskStation:2
	Level   string   `json:"level"`   // raid1, raid5, ...
	Devices int      `json:"devices"` // members the array was built with
	Present int      `json:"present"` // members connected now
	Members []string `json:"members"` // partition names, e.g. sdg5
	// When the array was last written to (Unix time).
	LastUsed int64 `json:"lastUsed"`
}

// ImportSourceLister is implemented by backends that can copy files in from
// foreign RAID disks.
type ImportSourceLister interface {
	RAIDSources(ctx context.Context) ([]RAIDSource, error)
}
