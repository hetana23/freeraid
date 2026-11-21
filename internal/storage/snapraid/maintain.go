package snapraid

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

// Schedule returns the configured maintenance schedule (defaults applied).
func (b *Backend) Schedule() (syncSpec, scrubSpec string, scrub storage.ScrubOptions) {
	s := b.cfg.Schedule
	return s.Sync, s.Scrub, storage.ScrubOptions{Percent: s.ScrubPercent, OlderThanDays: s.ScrubOlderThanDays}
}

// ready refuses maintenance unless every array disk is mounted: SnapRAID
// would otherwise fail midway or, worse, treat a missing disk as emptied.
func (b *Backend) ready() error {
	mounts, err := b.mounts()
	if err != nil {
		return err
	}
	var missing []string
	for _, d := range b.members() {
		if _, ok := mounts[d.Dir]; !ok {
			missing = append(missing, d.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("array is not fully mounted (missing: %s)", strings.Join(missing, ", "))
	}
	return nil
}

// Sync updates parity. Before syncing it runs `snapraid diff` and refuses —
// unless opts.Force — when SnapRAID raised a warning (e.g. every file on a
// disk vanished) or more files were deleted than the safety limit. Syncing
// in those situations would overwrite the parity needed to get files back.
func (b *Backend) Sync(ctx context.Context, opts storage.SyncOptions, report func(storage.Progress)) error {
	if err := b.ready(); err != nil {
		return err
	}
	b.refreshMu.Lock() // no status/diff run may overlap (SnapRAID locks the array)
	err := b.sync(ctx, opts, report)
	b.refreshMu.Unlock()
	b.refreshAfter(ctx, err)
	return err
}

func (b *Backend) sync(ctx context.Context, opts storage.SyncOptions, report func(storage.Progress)) error {
	report(storage.Progress{Indefinite: true, Message: "마지막 동기화 이후 변경 사항 확인 중", LogLine: "snapraid diff"})
	df, err := b.run(ctx, "snapraid", "-c", b.confPath, "diff")
	if err != nil {
		return err
	}
	if df.ExitCode != 0 && df.ExitCode != 2 {
		return fmt.Errorf("snapraid diff: exit %d: %s", df.ExitCode, lastLine(df.Output))
	}
	changes := ParseDiff(string(df.Output))

	var reasons []string
	reasons = append(reasons, changes.Warnings...)
	// Status warnings from the last refresh (e.g. a content file that may be
	// broken after a power loss) also deserve a human decision.
	b.mu.Lock()
	if b.status != nil {
		reasons = append(reasons, b.status.Warnings...)
	}
	b.mu.Unlock()
	if limit := b.cfg.Safety.MaxDeletedBeforeSync; changes.Removed > limit {
		reasons = append(reasons, fmt.Sprintf("마지막 동기화 이후 파일 %d개가 삭제됨 (한도 %d개)", changes.Removed, limit))
	}
	if len(reasons) > 0 && !opts.Force {
		return &storage.GuardError{Reasons: reasons}
	}

	args := []string{"-c", b.confPath}
	if len(changes.Warnings) > 0 && opts.Force {
		// SnapRAID itself refuses a sync after a disk's files all vanished
		// unless told explicitly; the user confirmed this in the UI.
		args = append(args, "--force-empty")
	}
	args = append(args, "sync")
	if changes.Pending() == 0 && len(changes.Warnings) == 0 {
		report(storage.Progress{Percent: 100, Message: "변경 사항 없음"})
	}
	return b.stream(ctx, "sync", args, report)
}

// Scrub verifies part of the array against parity.
func (b *Backend) Scrub(ctx context.Context, opts storage.ScrubOptions, report func(storage.Progress)) error {
	if err := b.ready(); err != nil {
		return err
	}
	if opts.Percent < 1 || opts.Percent > 100 {
		return fmt.Errorf("scrub percent must be 1–100, got %d", opts.Percent)
	}
	if opts.OlderThanDays < 0 {
		return errors.New("scrub age must not be negative")
	}
	b.refreshMu.Lock()
	err := b.stream(ctx, "scrub", []string{"-c", b.confPath,
		"-p", strconv.Itoa(opts.Percent), "-o", strconv.Itoa(opts.OlderThanDays), "scrub"}, report)
	b.refreshMu.Unlock()
	b.refreshAfter(ctx, err)
	return err
}

// stream runs snapraid, turning progress lines into reports. Other lines are
// returned through the error on failure so the job log explains what broke.
func (b *Backend) stream(ctx context.Context, what string, args []string, report func(storage.Progress)) error {
	start := b.now()
	var last string
	cur := storage.Progress{Indefinite: true}
	res, err := b.lineRun(ctx, func(line string) {
		if p, ok := ParseProgress(line); ok {
			cur = storage.Progress{Percent: p.Percent, BytesDone: p.MB * 1_000_000, BytesPerS: p.MBPerSec * 1_000_000, Message: strings.TrimSpace(line)}
			if p.HasETA {
				cur.ETA = time.Duration(p.ETASecond) * time.Second
			} else if cur.BytesPerS == 0 && p.Percent > 0 && p.Percent < 100 {
				// No speed from SnapRAID yet: estimate from elapsed time.
				el := b.now().Sub(start)
				cur.ETA = time.Duration(float64(el) * (100 - p.Percent) / p.Percent)
			}
			report(cur)
			return
		}
		t := strings.TrimSpace(line)
		if t == "" || strings.Contains(t, "|") { // skip the wait-time histogram
			return
		}
		last = t
		// Keep the last percentage; only the message changes.
		upd := cur
		upd.Message, upd.LogLine = t, t
		report(upd)
	}, "snapraid", args...)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("snapraid %s: exit %d: %s", what, res.ExitCode, last)
	}
	return nil
}

// refreshAfter updates status/diff after a sync or scrub, whatever the outcome.
func (b *Backend) refreshAfter(ctx context.Context, opErr error) {
	if errors.Is(opErr, context.Canceled) {
		ctx = context.WithoutCancel(ctx)
	}
	if err := b.Refresh(ctx); err != nil {
		slog.Warn("snapraid status after maintenance", "err", err)
	}
}
