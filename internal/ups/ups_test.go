package ups

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
)

func newEnv(t *testing.T) (*Manager, chan string) {
	cfg := filepath.Join(t.TempDir(), "freeraid.yaml")
	if err := config.Save(cfg, config.Default()); err != nil {
		t.Fatal(err)
	}
	m, off := New(cfg, true, 0), make(chan string, 9)
	m.Shutdown = func() { off <- "off" }
	return m, off
}

func isOff(off chan string) bool {
	select {
	case <-off:
		return true
	case <-time.After(50 * time.Millisecond):
		return false
	}
}

func TestDecisions(t *testing.T) {
	v := func(s, runtime string) map[string]string {
		return map[string]string{"ups.status": s, "battery.runtime": runtime}
	}
	gone := errors.New("silent")
	type step struct {
		at   time.Duration
		vars map[string]string
	}
	for name, c := range map[string]struct {
		minutes int
		steps   []step
		off     bool
	}{
		"short outage":           {0, []step{{0, v("OB", "1800")}, {4 * time.Minute, v("OB", "1500")}, {5 * time.Minute, v("OL CHRG", "1500")}, {9 * time.Minute, v("OL", "")}}, false},
		"five minutes":           {0, []step{{0, v("OB", "1800")}, {5 * time.Minute, v("OB", "1500")}}, true},
		"only when low":          {WhenLow, []step{{0, v("OB", "1800")}, {time.Hour, v("OB", "900")}}, false},
		"one odd reading":        {WhenLow, []step{{0, v("OB LB", "")}, {5 * time.Second, v("OB", "900")}, {10 * time.Second, v("OB LB", "")}}, false},
		"low battery":            {WhenLow, []step{{0, v("OB", "900")}, {5 * time.Second, v("OB", "200")}, {10 * time.Second, v("OB", "190")}}, true},
		"silent during outage":   {WhenLow, []step{{0, v("OB", "900")}, {40 * time.Second, nil}}, true},
		"unplugged, power on":    {0, []step{{0, v("OL", "")}, {time.Hour, nil}}, false},
		"low battery on mains":   {0, []step{{0, v("OL LB", "60")}, {5 * time.Second, v("OL LB", "60")}}, false},
		"battery test, no panic": {0, []step{{0, v("OB CAL", "60")}, {time.Hour, v("OB CAL", "60")}}, false},
	} {
		m, off := newEnv(t)
		m.minutes = c.minutes
		t0 := time.Now()
		for _, s := range c.steps {
			var err error
			if s.vars == nil {
				err = gone
			}
			m.update(t0.Add(s.at), true, s.vars, err)
		}
		if got := isOff(off); got != c.off {
			t.Errorf("%s: shut down %v", name, got)
		}
	}
}

func TestFindAndRead(t *testing.T) {
	m, _ := newEnv(t)
	d := t.TempDir()
	m.Rules, m.Devices, m.StateDir = filepath.Join(d, "rules"), filepath.Join(d, "usb"), d
	os.WriteFile(m.Rules, []byte("# Vendor\n#  A thing  - nutdrv_qx\nATTR{idVendor}==\"0001\", ATTR{idProduct}==\"0000\", MODE=\"664\"\n#  e.g. ?  - usbhid-ups\nATTR{idVendor}==\"051d\", ATTR{idProduct}==\"0002\", MODE=\"664\"\n"), 0o644)
	if _, ok := m.find(); ok {
		t.Error("no device yet")
	}
	os.MkdirAll(filepath.Join(m.Devices, "1-2"), 0o755)
	os.WriteFile(filepath.Join(m.Devices, "1-2/idVendor"), []byte("051d\n"), 0o644)
	os.WriteFile(filepath.Join(m.Devices, "1-2/idProduct"), []byte("0002\n"), 0o644)
	dev, ok := m.find()
	if !ok || dev.driver != "usbhid-ups" {
		t.Fatalf("%+v", dev)
	}
	l, err := net.Listen("unix", filepath.Join(d, "usbhid-ups-ups"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, _ := l.Accept()
		bufio.NewReader(c).ReadString('\n')
		c.Write([]byte("SETINFO device.mfr \"APC\"\nSETINFO device.model \"Back-UPS 700\"\nSETINFO ups.status \"OL\"\nSETINFO battery.charge \"100\"\nDATAOK\nDUMPDONE\n"))
		c.Close()
	}()
	m.tick(context.Background(), time.Now())
	if s := m.Status(); s.Name != "APC Back-UPS 700" || s.Charge != 100 || s.Runtime != -1 || s.OnBattery || s.Minutes != 5 {
		t.Errorf("%+v", s)
	}
}

func TestSave(t *testing.T) {
	m, _ := newEnv(t)
	if m.Save(0) == nil || m.Save(500) == nil {
		t.Error("out of range")
	}
	if err := m.Save(WhenLow); err != nil {
		t.Fatal(err)
	}
	if c, _ := config.Load(m.ConfigPath, false); c.System.UPSMinutes != WhenLow {
		t.Error("not saved")
	}
}
