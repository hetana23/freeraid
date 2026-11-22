// Package arrayconf commits a changed array layout: it writes the storage
// section to the boot USB's freeraid.yaml (safely, keeping a .bak) and asks
// the daemon to restart so the new layout is mounted. Used by import,
// create and add-disk.
package arrayconf

import (
	"fmt"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
)

// Options wires layout changes to the running daemon.
type Options struct {
	ConfigPath string        // the boot USB's freeraid.yaml
	Writable   bool          // false when running on the built-in config (no USB)
	Base       config.Config // current config; only storage is replaced
	Restart    func()        // ask the daemon to restart into the new layout
	// RestartDelay lets the job finish and be seen before the restart (default 3 s).
	RestartDelay time.Duration
}

// NotWritable is the refusal shown when the boot USB cannot be written.
const NotWritable = "부팅 USB의 설정을 쓸 수 없어 변경을 저장할 수 없습니다 (내장 설정으로 동작 중)"

// Save writes sc as the array layout without restarting (for changes the
// running backend applies itself, e.g. clearing a finished rebuild).
func (o Options) Save(sc config.SnapRAIDConfig, report func(storage.Progress)) error {
	// Start from the file as it is now, not the config read at boot: other
	// sections (shares, users) may have changed since.
	cfg, err := config.Load(o.ConfigPath, false)
	if err != nil {
		cfg = o.Base
	}
	cfg.Storage = config.StorageConfig{Backend: "snapraid", SnapRAID: &sc}
	report(storage.Progress{Indefinite: true, Message: "부팅 USB에 설정 저장", LogLine: "save " + o.ConfigPath})
	if err := config.Save(o.ConfigPath, cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

// Commit saves sc as the array layout and schedules the restart.
func (o Options) Commit(sc config.SnapRAIDConfig, report func(storage.Progress)) error {
	if err := o.Save(sc, report); err != nil {
		return err
	}
	report(storage.Progress{Indefinite: true, Message: "freeraidd 재시작 예약", LogLine: "restart into the new array layout"})
	if o.Restart != nil {
		delay := o.RestartDelay
		if delay == 0 {
			delay = 3 * time.Second
		}
		go func(restart func()) {
			time.Sleep(delay)
			restart()
		}(o.Restart)
	}
	return nil
}
