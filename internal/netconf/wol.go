package netconf

import (
	"fmt"
	"log/slog"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/freeraid/freeraid/internal/config"
)

// Wake-on-LAN: a network port keeps listening while the machine is off and
// turns it on for a "magic packet". Drivers forget the setting at boot.

const (
	ethtoolGWOL = 5
	ethtoolSWOL = 6
	wakeMagic   = 1 << 5
)

type wolInfo struct {
	cmd, supported, opts uint32
	_                    [6]byte
}

func wol(iface string, w *wolInfo) error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var req struct {
		name [unix.IFNAMSIZ]byte
		data unsafe.Pointer
		_    [16]byte
	}
	copy(req.name[:unix.IFNAMSIZ-1], iface)
	req.data = unsafe.Pointer(w)
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.SIOCETHTOOL, uintptr(unsafe.Pointer(&req))); e != 0 {
		return e
	}
	return nil
}

// wakeSupported reports whether a port can wake the machine.
func wakeSupported(iface string) bool {
	w := wolInfo{cmd: ethtoolGWOL}
	return wol(iface, &w) == nil && w.supported&wakeMagic != 0
}

func setWake(iface string, on bool) error {
	w := wolInfo{cmd: ethtoolSWOL}
	if on {
		w.opts = wakeMagic
	}
	return wol(iface, &w)
}

// Wake is GET /system/wake.
type Wake struct {
	Enabled bool     `json:"enabled"`
	MACs    []string `json:"macs"` // ports that can wake the machine
}

// Wake reports the setting and the addresses to send the packet to.
func (m *Manager) Wake() Wake {
	m.mu.Lock()
	out := Wake{Enabled: m.wakeOn, MACs: []string{}}
	m.mu.Unlock()
	for _, l := range m.Links() {
		if m.WakeSupported(l.Name) {
			out.MACs = append(out.MACs, l.MAC)
		}
	}
	return out
}

// ApplyWake sets the ports as saved (at start).
func (m *Manager) ApplyWake(on bool) {
	m.mu.Lock()
	m.wakeOn = on
	m.mu.Unlock()
	for _, l := range m.Links() {
		if m.WakeSupported(l.Name) {
			if err := m.SetWake(l.Name, on); err != nil {
				slog.Warn("wake-on-lan", "port", l.Name, "err", err)
			}
		}
	}
}

// SaveWake changes the setting.
func (m *Manager) SaveWake(on bool) error {
	if !m.Writable {
		return &RefusedError{Reason: "설정이 부팅 USB에 저장되지 않는 상태라 바꿀 수 없습니다"}
	}
	cfg, err := config.Load(m.ConfigPath, false)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	cfg.System.WakeOnLAN = on
	if err := config.Save(m.ConfigPath, cfg); err != nil {
		return err
	}
	m.ApplyWake(on)
	return nil
}
