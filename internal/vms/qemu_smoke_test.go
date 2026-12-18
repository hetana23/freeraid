package vms

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestQEMUSmoke starts the real QEMU of this machine (KVM needed) with the
// command lines of several hardware choices, for a few seconds each: QEMU
// refuses a wrong option at once. Run with OPENRAID_QEMU_SMOKE=<dir on a
// disk that allows direct I/O> (not tmpfs). The network cards become user
// networking and TPM / shared folders are left out (they need swtpm and
// virtiofsd); the VM test in the image covers those.
// OPENRAID_QEMU_TCG=1 runs without KVM.
func TestQEMUSmoke(t *testing.T) {
	base := os.Getenv("OPENRAID_QEMU_SMOKE")
	if base == "" {
		t.Skip("OPENRAID_QEMU_SMOKE not set")
	}
	if _, err := exec.LookPath("qemu-system-x86_64"); err != nil {
		t.Skip("no qemu")
	}
	f := false
	cases := map[string]VM{
		"linux-default":   {OS: "linux", Virtio: true},
		"windows-default": {OS: "windows", TPM: &f},
		"bios-i440fx-ehci": {OS: "linux", Virtio: true, Machine: "i440fx", Firmware: "bios", USBController: "ehci", Video: "vga",
			Disks: []Disk{{File: "disk2.raw", SizeGB: 1, Bus: "sata"}, {File: "disk3.qcow2", SizeGB: 1, Bus: "scsi", Format: "qcow2"}}},
		"q35-all-busses": {OS: "linux", Virtio: true, DiskBus: "scsi", DiskFormat: "qcow2", USBController: "nec", Video: "vmware", Sound: "ich9", BootFrom: "cd", ISOBus: "usb", ISO: "x.iso",
			Disks: []Disk{{File: "disk2.raw", SizeGB: 1, Bus: "usb"}, {File: "disk3.raw", SizeGB: 1, Bus: "virtio"}, {File: "disk4.raw", SizeGB: 1, Bus: "sata"}},
			NICs:  []NIC{{Model: "e1000", MAC: "52:54:00:00:00:02"}, {Model: "rtl8139", MAC: "52:54:00:00:00:03"}, {Model: "vmxnet3", MAC: "52:54:00:00:00:04"}}},
		"emulated-cpu-ac97": {OS: "windows", CPUMode: "emulated", HyperV: &f, TPM: &f, Sound: "ac97", Video: "virtio", DiskBus: "sata", NetModel: "e1000e", ISO: "x.iso", DriverISO: "y.iso"},
		"bios-sata-cds":     {OS: "linux", Firmware: "bios", DiskBus: "sata", ISO: "x.iso", DriverISO: "y.iso", Video: "cirrus"},
	}
	m := &Manager{RunDir: filepath.Join(base, "run"), Dev: "/dev"}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			v.Name, v.CPUs, v.MemoryMB, v.DiskGB = "smoke", 1, 256, 1
			if v.MAC == "" {
				v.MAC = "52:54:00:00:00:01"
			}
			p := Paths{Domains: filepath.Join(base, name), ISOs: filepath.Join(base, name, "isos")}
			dir := filepath.Join(p.Domains, v.Name)
			os.RemoveAll(p.Domains)
			os.MkdirAll(p.ISOs, 0o755)
			os.MkdirAll(m.run(v.Name), 0o755)
			os.MkdirAll(dir, 0o755)
			for _, f := range []string{"x.iso", "y.iso"} {
				os.WriteFile(filepath.Join(p.ISOs, f), make([]byte, 1<<20), 0o644)
			}
			for _, f := range append([]string{v.primary()}, diskFiles(v)...) {
				if strings.HasSuffix(f, ".qcow2") {
					if out, err := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", filepath.Join(dir, f), "1G").CombinedOutput(); err != nil {
						t.Fatal(string(out))
					}
				} else if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil || os.Truncate(filepath.Join(dir, f), 1<<30) != nil {
					t.Fatal(err)
				}
			}
			if v.uefi() {
				src := ovmf + "OVMF_VARS_4M.fd"
				if v.secureBoot() {
					src = ovmf + "OVMF_VARS_4M.ms.fd"
				}
				b, err := os.ReadFile(src)
				if err != nil {
					t.Skip("no OVMF")
				}
				os.WriteFile(filepath.Join(dir, "vars.fd"), b, 0o644)
			}
			args := m.args(v, p)
			for i, a := range args {
				// Without KVM here (WSL): the software CPU.
				if os.Getenv("OPENRAID_QEMU_TCG") != "" {
					a = strings.Replace(a, "accel=kvm", "accel=tcg", 1)
					if i > 0 && args[i-1] == "-cpu" && strings.HasPrefix(a, "host") {
						a = "max" + strings.TrimPrefix(a, "host")
					}
					args[i] = a
				}
				if strings.HasPrefix(a, "tap,") {
					id, _, _ := strings.Cut(strings.TrimPrefix(a, "tap,"), ",")
					args[i] = "user," + id
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "qemu-system-x86_64", args...).CombinedOutput()
			if ctx.Err() == nil { // it ended by itself: refused
				t.Fatalf("qemu ended: %v\n%s\nargs: %q", err, out, args)
			}
		})
	}
}

func diskFiles(v VM) []string {
	var out []string
	for _, d := range v.Disks {
		out = append(out, d.File)
	}
	return out
}
