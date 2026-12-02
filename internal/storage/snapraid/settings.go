package snapraid

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
)

// Settings implements storage.SettingsStore.
func (b *Backend) Settings() storage.Settings {
	sc := b.editable()
	d := sc.WithDefaults()
	return storage.Settings{
		Sync: d.Schedule.Sync, Scrub: d.Schedule.Scrub,
		ScrubPercent: d.Schedule.ScrubPercent, ScrubOlderThanDays: d.Schedule.ScrubOlderThanDays,
		MaxDeleted: d.Safety.MaxDeletedBeforeSync, Autostart: d.AutostartEnabled(),
		CreatePolicy: d.Pool.CreatePolicy, MinFree: d.Pool.MinFree, Filesystem: d.Filesystem,
		SpindownMinutes: d.Spindown(),
	}
}

// SaveSettings implements storage.SettingsStore: a value equal to the
// default is stored as "unset" so a later default change applies.
func (b *Backend) SaveSettings(s storage.Settings) error {
	if b.layoutOpt == nil || !b.layoutOpt.Writable {
		return &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	def := config.SnapRAIDConfig{}.WithDefaults()
	str := func(v, d string) string {
		if v == d {
			return ""
		}
		return v
	}
	num := func(v, d int) int {
		if v == d {
			return 0
		}
		return v
	}
	sc := b.editable()
	sc.Schedule.Sync = str(s.Sync, def.Schedule.Sync)
	sc.Schedule.Scrub = str(s.Scrub, def.Schedule.Scrub)
	sc.Schedule.ScrubPercent = num(s.ScrubPercent, def.Schedule.ScrubPercent)
	sc.Schedule.ScrubOlderThanDays = num(s.ScrubOlderThanDays, def.Schedule.ScrubOlderThanDays)
	sc.Safety.MaxDeletedBeforeSync = num(s.MaxDeleted, def.Safety.MaxDeletedBeforeSync)
	sc.Pool.CreatePolicy = str(s.CreatePolicy, def.Pool.CreatePolicy)
	sc.Pool.MinFree = str(s.MinFree, def.Pool.MinFree)
	sc.Filesystem = str(s.Filesystem, def.Filesystem)
	sc.Autostart = nil
	if !s.Autostart {
		f := false
		sc.Autostart = &f
	}
	sc.SpindownMinutes = nil
	if s.SpindownMinutes != config.DefaultSpindown {
		m := s.SpindownMinutes
		sc.SpindownMinutes = &m
	}
	if s.ScrubPercent < 1 {
		return &storage.RefusedError{Reason: "검사 비율은 1~100% 입니다"}
	}
	if s.MaxDeleted < 1 {
		return &storage.RefusedError{Reason: "안전장치 한도는 1 이상이어야 합니다"}
	}
	if s.ScrubOlderThanDays < 1 {
		return &storage.RefusedError{Reason: "검사 대상 일수는 1 이상이어야 합니다"}
	}
	if err := sc.Validate(); err != nil {
		return &storage.RefusedError{Reason: err.Error()}
	}
	return b.layoutOpt.Commit(sc, func(storage.Progress) {})
}

// hdparmStandby converts minutes to hdparm -S's encoding: 1–240 are units
// of 5 s (up to 20 min), 241–251 units of 30 min (up to 5.5 h); 0 = off.
func hdparmStandby(minutes int) int {
	switch {
	case minutes <= 0:
		return 0
	case minutes <= 20:
		return minutes * 12
	default:
		n := 240 + (minutes+29)/30
		return min(n, 251)
	}
}

// applySpindown sets the idle timer on the array's HDDs (SSDs have no
// spindle; USB bridges may ignore it, which only means no standby).
func (b *Backend) applySpindown(ctx context.Context, found []storage.Disk) {
	val := strconv.Itoa(hdparmStandby(b.cfg.Spindown()))
	byDev := map[string]storage.Disk{}
	for _, d := range found {
		byDev[d.Device] = d
	}
	for _, m := range b.members() {
		dev := b.resolve(m.ID)
		d, ok := byDev[dev]
		if !ok || !d.Rotational || dev == "" {
			continue
		}
		r, err := b.run(ctx, "hdparm", "-S", val, dev)
		if err != nil || r.ExitCode != 0 {
			slog.Warn("spin down timer", "disk", m.Name, "err", fmt.Sprint(err, " ", string(r.Output)))
		}
	}
}
