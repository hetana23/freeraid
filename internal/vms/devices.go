package vms

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Passing real devices to a VM — docs/ko/design-vms.md §3. A PCI device is
// taken from its Linux driver and given to vfio-pci; the IOMMU keeps it
// inside the VM's memory. Devices the NAS itself needs are never offered.

// Device is something that can be given to a VM.
type Device struct {
	ID   string `json:"id"`   // PCI address, or USB vendor:product
	Kind string `json:"kind"` // gpu | audio | usb | network | storage | other
	Name string `json:"name"`
	// Group: PCI devices the hardware cannot separate go together.
	Group []string `json:"group,omitempty"`
	// Blocked says why it cannot be given away ("" if it can).
	Blocked string `json:"blocked,omitempty"`
	UsedBy  string `json:"usedBy,omitempty"` // a VM that has it
}

// Devices is GET /vms/devices.
type Devices struct {
	PCI []Device `json:"pci"`
	USB []Device `json:"usb"`
	// IOMMU is off: PCI devices cannot be passed on.
	IOMMU bool `json:"iommu"`
}

var (
	pciRE = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	usbRE = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)
)

func readSys(p ...string) string {
	b, _ := os.ReadFile(filepath.Join(p...))
	return strings.TrimSpace(string(b))
}

// kind names a PCI class; "" for bridges and other plumbing.
func kind(class string) string {
	switch c := strings.TrimPrefix(class, "0x"); {
	case strings.HasPrefix(c, "03"):
		return "gpu"
	case strings.HasPrefix(c, "0403"), strings.HasPrefix(c, "0401"):
		return "audio"
	case strings.HasPrefix(c, "0c03"):
		return "usb"
	case strings.HasPrefix(c, "02"):
		return "network"
	case strings.HasPrefix(c, "01"):
		return "storage"
	case strings.HasPrefix(c, "06"), strings.HasPrefix(c, "05"), strings.HasPrefix(c, "08"), strings.HasPrefix(c, "0c05"), strings.HasPrefix(c, "11"):
		return ""
	}
	return "other"
}

// hostUses says what the NAS does with the device at sysfs path dev: disks
// it needs or may need, or a network port in use. A disk counts unless it
// is neither mounted nor part of anything.
func (m *Manager) hostUses(dev string) string {
	real, err := filepath.EvalSymlinks(dev)
	if err != nil {
		return "확인할 수 없는 장치"
	}
	below := func(class string) []string {
		var out []string
		all, _ := filepath.Glob(filepath.Join(m.Sys, class, "*"))
		for _, p := range all {
			if r, err := filepath.EvalSymlinks(p); err == nil && strings.HasPrefix(r, real+"/") {
				out = append(out, filepath.Base(p))
			}
		}
		return out
	}
	for _, d := range below("block") {
		if m.DiskInUse == nil || m.DiskInUse(d) {
			return "NAS 디스크 " + d + " 가 연결돼 있음"
		}
	}
	for _, n := range below("class/net") {
		if readSys(m.Sys, "class/net", n, "operstate") == "up" {
			return "NAS 가 쓰는 랜 포트 " + n
		}
	}
	return ""
}

// Devices lists what a VM could get.
func (m *Manager) Devices() Devices {
	out := Devices{PCI: []Device{}, USB: []Device{}}
	owner := map[string]string{}
	for _, v := range m.all() {
		for _, d := range slices.Concat(v.PCI, v.USB) {
			owner[d] = v.Name
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(m.Sys, "bus/pci/devices/*"))
	for _, d := range dirs {
		k := kind(readSys(d, "class"))
		if k == "" {
			continue
		}
		id := filepath.Base(d)
		dev := Device{ID: id, Kind: k, Name: pciName(m.UdevDB, id, readSys(d, "vendor")+" "+readSys(d, "device")), UsedBy: owner[id]}
		group, _ := filepath.Glob(filepath.Join(d, "iommu_group/devices/*"))
		if len(group) == 0 {
			dev.Blocked = "IOMMU 가 꺼져 있음"
		} else {
			out.IOMMU = true
		}
		for _, g := range group {
			gk := kind(readSys(g, "class"))
			if gk == "" {
				continue // bridges stay with the host
			}
			if filepath.Base(g) != id {
				dev.Group = append(dev.Group, filepath.Base(g))
			}
			if why := m.hostUses(g); why != "" && dev.Blocked == "" {
				dev.Blocked = why
				if filepath.Base(g) != id {
					dev.Blocked = "같이 묶인 장치: " + why
				}
			}
		}
		out.PCI = append(out.PCI, dev)
	}
	dirs, _ = filepath.Glob(filepath.Join(m.Sys, "bus/usb/devices/*"))
	for _, d := range dirs {
		id := readSys(d, "idVendor") + ":" + readSys(d, "idProduct")
		if !usbRE.MatchString(id) || readSys(d, "bDeviceClass") == "09" { // an interface, or a hub
			continue
		}
		name := strings.TrimSpace(readSys(d, "manufacturer") + " " + readSys(d, "product"))
		if name == "" {
			name = id
		}
		out.USB = append(out.USB, Device{ID: id, Kind: "usb", Name: name, Blocked: m.hostUses(d), UsedBy: owner[id]})
	}
	return out
}

// pciName is the product name from udev's hardware database.
func pciName(db, id, fallback string) string {
	b, _ := os.ReadFile(filepath.Join(db, "+pci:"+id))
	var vendor, model string
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "E:ID_VENDOR_FROM_DATABASE="); ok {
			vendor = v
		}
		if v, ok := strings.CutPrefix(l, "E:ID_MODEL_FROM_DATABASE="); ok {
			model = v
		}
	}
	if model == "" {
		return fallback
	}
	return strings.TrimSpace(vendor + " " + model)
}

// withGroups adds the devices that cannot be separated from the chosen ones.
func withGroups(chosen []string, all []Device) []string {
	var out []string
	for _, d := range all {
		if slices.Contains(chosen, d.ID) || slices.ContainsFunc(d.Group, func(g string) bool { return slices.Contains(chosen, g) }) {
			out = append(out, d.ID)
		}
	}
	return out
}

// checkDevices refuses devices the NAS uses, that are gone, or that another
// VM has. Called again at every start: things get plugged and moved.
func (m *Manager) checkDevices(v *VM) error {
	if len(v.PCI)+len(v.USB) == 0 {
		return nil
	}
	have := m.Devices()
	v.PCI = withGroups(v.PCI, have.PCI)
	for _, x := range []struct {
		ids []string
		all []Device
	}{{v.PCI, have.PCI}, {v.USB, have.USB}} {
		for _, id := range x.ids {
			i := slices.IndexFunc(x.all, func(d Device) bool { return d.ID == id })
			switch {
			case i < 0:
				return refuse("장치 %s 가 연결돼 있지 않습니다 — 연결하거나 VM 설정에서 빼세요", id)
			case x.all[i].Blocked != "":
				return refuse("%s 는 VM 에 줄 수 없습니다: %s", x.all[i].Name, x.all[i].Blocked)
			case x.all[i].UsedBy != "" && x.all[i].UsedBy != v.Name:
				return refuse("%s 는 VM %s 가 쓰고 있습니다", x.all[i].Name, x.all[i].UsedBy)
			}
		}
	}
	return nil
}

func (m *Manager) write(value string, p ...string) error {
	f, err := os.OpenFile(filepath.Join(append([]string{m.Sys}, p...)...), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(value)
	return err
}

// attach hands the VM's devices over, right before it starts.
func (m *Manager) attach(ctx context.Context, v VM) error {
	if len(v.PCI) > 0 {
		if r, err := m.Run(ctx, "modprobe", "vfio-pci"); err != nil || r.ExitCode != 0 {
			return fmt.Errorf("vfio-pci: %v %s", err, r.Output)
		}
	}
	for _, id := range v.PCI {
		dev := filepath.Join("bus/pci/devices", id)
		if err := m.write("vfio-pci\n", dev, "driver_override"); err != nil {
			return err
		}
		if drv, _ := os.Readlink(filepath.Join(m.Sys, dev, "driver")); filepath.Base(drv) != "vfio-pci" {
			if drv != "" {
				if err := m.write(id, dev, "driver/unbind"); err != nil {
					return err
				}
			}
			if err := m.write(id, "bus/pci/drivers_probe"); err != nil {
				return err
			}
		}
		g, err := os.Readlink(filepath.Join(m.Sys, dev, "iommu_group"))
		if err != nil {
			return err
		}
		node := filepath.Join(m.Dev, "vfio", filepath.Base(g))
		waitFor(node)
		if err := m.own(node); err != nil {
			return err
		}
	}
	if len(v.USB) > 0 {
		// By rule, not chown: replugging makes a new device node.
		var b strings.Builder
		for _, id := range v.USB {
			vend, prod, _ := strings.Cut(id, ":")
			fmt.Fprintf(&b, "SUBSYSTEM==\"usb\", ENV{DEVTYPE}==\"usb_device\", ATTR{idVendor}==\"%s\", ATTR{idProduct}==\"%s\", GROUP=\"kvm\", MODE=\"0660\"\n", vend, prod)
		}
		rule := filepath.Join(m.UdevRules, "90-openraid-vm-"+v.Name+".rules")
		if err := os.MkdirAll(m.UdevRules, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(rule, []byte(b.String()), 0o644); err != nil {
			return err
		}
		for _, a := range [][]string{{"control", "--reload"}, {"trigger", "--settle", "--subsystem-match=usb"}} {
			if r, err := m.Run(ctx, "udevadm", a...); err != nil || r.ExitCode != 0 {
				return fmt.Errorf("udevadm: %v %s", err, r.Output)
			}
		}
	}
	return nil
}

// release gives PCI devices back to their Linux drivers.
func (m *Manager) release(pci []string) {
	for _, id := range pci {
		dev := filepath.Join("bus/pci/devices", id)
		if drv, _ := os.Readlink(filepath.Join(m.Sys, dev, "driver")); filepath.Base(drv) != "vfio-pci" {
			continue
		}
		_ = m.write("\n", dev, "driver_override")
		_ = m.write(id, dev, "driver/unbind")
		time.Sleep(100 * time.Millisecond)
		_ = m.write(id, "bus/pci/drivers_probe")
	}
}

// deviceArgs connects them. Every PCI device gets a port of its own, as on
// a real mainboard (GPU drivers expect that).
func deviceArgs(v VM) []string {
	var a []string
	for i, id := range v.PCI {
		if v.i440fx() { // plain PCI: no ports to add
			a = append(a, "-device", "vfio-pci,host="+id)
			continue
		}
		a = append(a, "-device", fmt.Sprintf("pcie-root-port,id=rp%d,chassis=%d,slot=%d", i, i+1, i+1),
			"-device", fmt.Sprintf("vfio-pci,host=%s,bus=rp%d", id, i))
	}
	for _, id := range v.USB {
		vend, prod, _ := strings.Cut(id, ":")
		a = append(a, "-device", "usb-host,vendorid=0x"+vend+",productid=0x"+prod)
	}
	return a
}
