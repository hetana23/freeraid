package storage

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Progress is reported by long-running maintenance operations.
type Progress struct {
	Percent    float64       `json:"percent"`
	BytesPerS  uint64        `json:"bytesPerSec"`
	ETA        time.Duration `json:"etaNs"`
	BytesDone  uint64        `json:"bytesDone"`
	Message    string        `json:"message"` // last human-readable status line
	Indefinite bool          `json:"indefinite"`
	// LogLine, when set, is a line worth keeping in the job log (not a
	// progress redraw). Not sent to clients as progress.
	LogLine string `json:"-"`
}

// SyncOptions controls a parity sync.
type SyncOptions struct {
	// Force runs the sync even when the guard refused it (mass deletion,
	// a disk whose files all vanished). Only set after the user confirmed.
	Force bool
}

// ScrubOptions controls a parity scrub (verification).
type ScrubOptions struct {
	Percent       int // share of the array to check, 1–100
	OlderThanDays int // only blocks not checked for this many days
}

// Maintainer is implemented by backends with snapshot parity (SnapRAID).
// Operations block until done; callers run them as jobs.
type Maintainer interface {
	Sync(ctx context.Context, opts SyncOptions, report func(Progress)) error
	Scrub(ctx context.Context, opts ScrubOptions, report func(Progress)) error
}

// GuardError means a sync was refused before it started because it could
// destroy the ability to recover files (design-snapraid-backend.md §6.3).
type GuardError struct {
	Reasons []string
}

func (e *GuardError) Error() string {
	return "sync refused: " + strings.Join(e.Reasons, "; ")
}

// IsGuard reports whether err is a refused sync and returns the reasons.
func IsGuard(err error) (*GuardError, bool) {
	var g *GuardError
	ok := errors.As(err, &g)
	return g, ok
}
