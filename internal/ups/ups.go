// Package ups watches a UPS on USB and shuts the NAS down in time when the
// power fails — docs/ko/design-settings.md §8.
//
// Only a NUT driver runs (as its own unit, user nut). It is read through its
// local socket, so there is no UPS server and no network port.
package ups

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/sysexec"
)

const (
	unit           = "freeraid-ups"
	defaultMinutes = 5
	// WhenLow: shut down only when the battery is nearly empty.
	WhenLow = -1
	// lowRuntime is what an orderly stop needs (the array gets 3 minutes).
	lowRuntime = 4 * 60
	// lost: a UPS that goes silent during an outage may be switching off.
	lost = 30 * time.Second
)

// Status is GET /system/ups.
type Status struct {
	Present   bool   `json:"present"`
	Name      string `json:"name,omitempty"`
	OnBattery bool   `json:"onBattery"`
	Charge    int    `json:"charge"`     // percent, -1 unknown
	Runtime   int    `json:"runtimeSec"` // -1 unknown
	Load      int    `json:"load"`       // percent, -1 unknown
	Minutes   int    `json:"minutes"`
	Problem   string `json:"problem,omitempty"`
}

// RefusedError is a request that cannot be done as asked.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// Manager runs the driver and decides when to shut down.
type Manager struct {
	ConfigPath string
	Writable   bool
	Devices    string // sysfs USB devices
	Rules      string // NUT's udev rules: which driver for which device
	ConfDir    string
	StateDir   string
	// Test is a file that describes a simulated UPS (VM tests).
	Test     string
	Run      sysexec.Runner
	Notify   func(title, msg string)
	Shutdown func()

	mu      sync.Mutex
	minutes int
	st      Status
	dev     device
	started time.Time // last driver start
	// outage
	since, lastOK time.Time
	low           int
	down          bool
}

type device struct{ driver, vendor, product string }

// New returns a manager; minutes as saved (0: default).
func New(configPath string, writable bool, minutes int) *Manager {
	return &Manager{ConfigPath: configPath, Writable: writable, minutes: minutes,
		Devices: "/sys/bus/usb/devices", Rules: "/usr/lib/udev/rules.d/62-nut-usbups.rules",
		ConfDir: "/run/freeraid-ups-conf", StateDir: "/run/" + unit, Run: sysexec.Run}
}

func (m *Manager) after() int {
	if m.minutes == 0 {
		return defaultMinutes
	}
	return m.minutes
}

// Status reports the UPS.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Minutes = m.after()
	return s
}

// Save changes how long the NAS stays on during an outage.
func (m *Manager) Save(minutes int) error {
	if minutes != WhenLow && (minutes < 1 || minutes > 120) {
		return &RefusedError{"1~120분 또는 배터리가 부족할 때만 고를 수 있습니다"}
	}
	if !m.Writable {
		return &RefusedError{"설정이 부팅 USB에 저장되지 않는 상태라 바꿀 수 없습니다"}
	}
	cfg, err := config.Load(m.ConfigPath, false)
	if err != nil {
		return err
	}
	cfg.System.UPSMinutes = minutes
	if err := config.Save(m.ConfigPath, cfg); err != nil {
		return err
	}
	m.mu.Lock()
	m.minutes = minutes
	m.mu.Unlock()
	return nil
}

// Watch runs until ctx ends. The driver keeps running: a daemon restart
// must not lose the UPS.
func (m *Manager) Watch(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		m.tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) tick(ctx context.Context, now time.Time) {
	dev, found := m.find()
	var vars map[string]string
	err := errors.New("UPS 가 연결돼 있지 않습니다")
	if found {
		if vars, err = m.read(dev); err != nil {
			m.start(ctx, dev, now)
		}
	}
	m.mu.Lock()
	gone := !found && m.since.IsZero() && m.dev.driver != ""
	if gone {
		m.dev = device{}
	}
	m.mu.Unlock()
	if gone {
		_, _ = m.Run(ctx, "systemctl", "stop", unit+".service")
	}
	m.update(now, found, vars, err)
}

// update takes one reading (vars nil: none) and acts on it.
func (m *Manager) update(now time.Time, found bool, vars map[string]string, err error) {
	var title, msg string
	m.mu.Lock()
	ok := err == nil
	if ok {
		m.lastOK = now
		m.st = parse(vars)
	} else {
		m.st.Present = found
		m.st.Problem = ""
		if found && now.Sub(m.lastOK) > lost {
			m.st.Problem = "UPS 가 응답하지 않습니다 — USB 케이블을 확인하세요"
		}
		if !found {
			m.st = Status{Charge: -1, Runtime: -1, Load: -1}
		}
	}
	why := ""
	switch {
	case ok && !m.st.OnBattery:
		if !m.since.IsZero() {
			title, msg = "전원 복구", "UPS 에 전기가 다시 들어왔습니다."
		}
		m.since, m.low = time.Time{}, 0
	case ok:
		if m.since.IsZero() {
			m.since = now
			title = "정전: UPS 배터리로 동작 중"
			msg = fmt.Sprintf("%d분 뒤에도 전기가 들어오지 않으면 안전하게 종료합니다.", m.after())
			if m.after() == WhenLow {
				msg = "배터리가 부족해지면 안전하게 종료합니다."
			}
		}
		// Twice in a row: one odd reading must not turn the NAS off.
		if low(vars, m.st) {
			m.low++
		} else {
			m.low = 0
		}
		if m.low >= 2 {
			why = "UPS 배터리가 얼마 남지 않았습니다"
		}
	case !m.since.IsZero() && now.Sub(m.lastOK) > lost:
		why = "정전 중에 UPS 와 연결이 끊겼습니다"
	}
	if why == "" && !m.since.IsZero() && m.after() != WhenLow && now.Sub(m.since) >= time.Duration(m.after())*time.Minute {
		why = fmt.Sprintf("정전이 %d분 넘게 계속됩니다", m.after())
	}
	off := why != "" && !m.down
	if off {
		m.down = true
		title, msg = "정전으로 종료합니다", why+". 앱과 디스크를 안전하게 멈추고 끕니다."
	}
	m.mu.Unlock()
	if title != "" {
		slog.Warn("ups", "event", title, "detail", msg)
		if m.Notify != nil {
			m.Notify(title, msg)
		}
	}
	if off && m.Shutdown != nil {
		go m.Shutdown()
	}
}

func has(vars map[string]string, flag string) bool {
	return slices.Contains(strings.Fields(vars["ups.status"]), flag)
}

func low(vars map[string]string, s Status) bool {
	return has(vars, "LB") || has(vars, "FSD") || (s.Runtime > 0 && s.Runtime < lowRuntime)
}

func parse(vars map[string]string) Status {
	num := func(k string) int {
		f, err := strconv.ParseFloat(vars[k], 64)
		if err != nil {
			return -1
		}
		return int(f)
	}
	name := strings.TrimSpace(vars["device.mfr"] + " " + vars["device.model"])
	if name == "" {
		name = strings.TrimSpace(vars["ups.mfr"] + " " + vars["ups.model"])
	}
	return Status{Present: true, Name: name, Charge: num("battery.charge"), Runtime: num("battery.runtime"), Load: num("ups.load"),
		// A battery test also runs on battery; that is not an outage.
		OnBattery: has(vars, "OB") && !has(vars, "CAL")}
}

var ruleRE = regexp.MustCompile(`^ATTR\{idVendor\}=="([0-9a-f]{4})", ATTR\{idProduct\}=="([0-9a-f]{4})"`)

// find looks for a connected UPS in NUT's device table.
func (m *Manager) find() (device, bool) {
	if m.Test != "" {
		_, err := os.Stat(m.Test)
		return device{driver: "dummy-ups"}, err == nil
	}
	have := map[string]bool{}
	dirs, _ := filepath.Glob(filepath.Join(m.Devices, "*", "idVendor"))
	for _, p := range dirs {
		v, _ := os.ReadFile(p)
		d, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "idProduct"))
		have[strings.TrimSpace(string(v))+":"+strings.TrimSpace(string(d))] = true
	}
	f, err := os.Open(m.Rules)
	if err != nil {
		return device{}, false
	}
	defer f.Close()
	driver := ""
	for sc := bufio.NewScanner(f); sc.Scan(); {
		if l := sc.Text(); strings.HasPrefix(l, "#") {
			if i := strings.LastIndex(l, " - "); i >= 0 { // "#  model  - driver"
				driver = strings.TrimSpace(l[i+3:])
			}
		} else if r := ruleRE.FindStringSubmatch(l); r != nil && have[r[1]+":"+r[2]] && driver != "" {
			return device{driver, r[1], r[2]}, true
		}
	}
	return device{}, false
}

// start (re)starts the driver, at most once a minute.
func (m *Manager) start(ctx context.Context, d device, now time.Time) {
	m.mu.Lock()
	wait := m.dev == d && now.Sub(m.started) < time.Minute
	if !wait {
		m.dev, m.started = d, now
	}
	m.mu.Unlock()
	if wait {
		return
	}
	conf := fmt.Sprintf("[ups]\n\tdriver = %s\n\tport = auto\n\tvendorid = %s\n\tproductid = %s\n", d.driver, d.vendor, d.product)
	if m.Test != "" {
		conf = fmt.Sprintf("[ups]\n\tdriver = dummy-ups\n\tport = %s\n", m.Test)
	}
	err := os.MkdirAll(m.ConfDir, 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(m.ConfDir, "ups.conf"), []byte(conf), 0o644)
	}
	if err == nil {
		_, _ = m.Run(ctx, "systemctl", "stop", unit+".service")
		var r sysexec.Result
		r, err = m.Run(ctx, "systemd-run", "--quiet", "--collect", "--unit="+unit, "-p", "User=nut", "-p", "Group=nut",
			"-p", "RuntimeDirectory="+unit, "-p", "LogFilterPatterns=~send_to_all|sock_connect", "-p", "Restart=always", "-p", "RestartSec=10", "-p", "NoNewPrivileges=yes", "-p", "ProtectSystem=strict",
			"--setenv=NUT_CONFPATH="+m.ConfDir, "--setenv=NUT_STATEPATH="+m.StateDir, "--", "/usr/lib/nut/"+d.driver, "-a", "ups", "-F")
		if err == nil && r.ExitCode != 0 {
			err = errors.New(strings.TrimSpace(string(r.Output)))
		}
	}
	if err != nil {
		slog.Warn("ups driver", "driver", d.driver, "err", err)
		return
	}
	slog.Info("ups driver started", "driver", d.driver)
}

// read asks the driver for everything it knows.
func (m *Manager) read(d device) (map[string]string, error) {
	c, err := net.DialTimeout("unix", filepath.Join(m.StateDir, d.driver+"-ups"), 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("NOBROADCAST\nDUMPALL\n")); err != nil {
		return nil, err
	}
	vars, stale := map[string]string{}, false
	for sc := bufio.NewScanner(c); sc.Scan(); {
		switch f := strings.SplitN(sc.Text(), " ", 3); {
		case f[0] == "SETINFO" && len(f) == 3:
			vars[f[1]] = strings.Trim(f[2], `"`)
		case f[0] == "DATASTALE":
			stale = true
		case f[0] == "DUMPDONE":
			if stale || vars["ups.status"] == "" {
				return nil, errors.New("no current data")
			}
			return vars, nil
		}
	}
	return nil, errors.New("driver closed the connection")
}
