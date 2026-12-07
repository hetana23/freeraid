package vms

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Bridge is the VMs' own network: they reach the LAN and the internet
// through the NAS (NAT), addresses come from systemd-networkd.
const (
	Bridge     = "vmbr0"
	bridgeAddr = "10.213.77.1/24"
)

// OVMF files in the image.
const ovmf = "/usr/share/OVMF/"

// firmware gives a VM its own UEFI variables on first start. Windows gets
// Secure Boot with Microsoft's keys.
func (m *Manager) firmware(v VM, dir string) error {
	dst := filepath.Join(dir, "vars.fd")
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	src := ovmf + "OVMF_VARS_4M.fd"
	if v.OS == "windows" {
		src = ovmf + "OVMF_VARS_4M.ms.fd"
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, b, 0o660); err != nil {
		return err
	}
	return m.own(dst)
}

// tap is the VM's network interface on the host (15 characters at most).
func tap(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return fmt.Sprintf("vm%08x", h.Sum32())
}

// network makes sure the bridge exists and adds the VM's port to it.
func (m *Manager) network(ctx context.Context, v VM) error {
	const dir = "/run/systemd/network"
	bridge := Bridge
	if v.Network != "" {
		bridge = v.Network
		if _, err := os.Stat("/sys/class/net/" + bridge); err != nil {
			return refuse("VM 이 쓰던 랜 연결이 꺼져 있습니다 — 설정 › 네트워크에서 켜거나 VM 의 네트워크를 바꾸세요")
		}
	} else if _, err := os.Stat("/sys/class/net/" + Bridge); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		for f, c := range map[string]string{
			"30-" + Bridge + ".netdev": "[NetDev]\nName=" + Bridge + "\nKind=bridge\n",
			"30-" + Bridge + ".network": "[Match]\nName=" + Bridge + "\n\n[Network]\nAddress=" + bridgeAddr +
				"\nDHCPServer=yes\nIPMasquerade=ipv4\nConfigureWithoutCarrier=yes\nLinkLocalAddressing=no\nIPv6AcceptRA=no\n\n[Link]\nRequiredForOnline=no\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte(c), 0o644); err != nil {
				return err
			}
		}
		if r, err := m.Run(ctx, "networkctl", "reload"); err != nil || r.ExitCode != 0 {
			return fmt.Errorf("VM network: %v %s", err, r.Output)
		}
		waitFor("/sys/class/net/" + Bridge)
	}
	t := tap(v.Name)
	if _, err := os.Stat("/sys/class/net/" + t); err != nil {
		if r, err := m.Run(ctx, "ip", "tuntap", "add", "dev", t, "mode", "tap", "user", "nobody"); err != nil || r.ExitCode != 0 {
			return fmt.Errorf("VM network port: %v %s", err, r.Output)
		}
	}
	if r, err := m.Run(ctx, "ip", "link", "set", t, "master", bridge, "up"); err != nil || r.ExitCode != 0 {
		return fmt.Errorf("VM network port: %v %s", err, r.Output)
	}
	return nil
}

// args is the QEMU command line. File names cannot contain a comma
// (checked), so no option value can smuggle in another option.
func (m *Manager) args(v VM, p Paths) []string {
	dir, rd := filepath.Join(p.Domains, v.Name), m.run(v.Name)
	cpu, code, rtc := "host", "OVMF_CODE_4M.fd", "base=utc"
	machine := "q35,accel=kvm,vmport=off"
	if v.OS == "windows" {
		// Hyper-V hints: Windows idles and keeps time much better with them.
		cpu = "host,hv_relaxed,hv_vapic,hv_spinlocks=0x1fff,hv_vpindex,hv_runtime,hv_synic,hv_stimer,hv_time,hv_frequencies"
		code, rtc, machine = "OVMF_CODE_4M.secboot.fd", "base=localtime", machine+",smm=on"
	}
	a := []string{
		"-name", v.Name, "-nodefaults", "-no-user-config",
		"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny",
		"-machine", machine, "-cpu", cpu,
		"-smp", fmt.Sprintf("%d,sockets=1,cores=%d,threads=1", v.CPUs, v.CPUs),
		"-m", strconv.Itoa(v.MemoryMB), "-rtc", rtc,
		"-drive", "if=pflash,unit=0,format=raw,readonly=on,file=" + ovmf + code,
		"-drive", "if=pflash,unit=1,format=raw,file=" + filepath.Join(dir, "vars.fd"),
		// Direct I/O in its own thread; deleted space goes back to the SSD.
		"-object", "iothread,id=io0",
		"-blockdev", "driver=raw,node-name=disk0,discard=unmap,detect-zeroes=unmap,cache.direct=on,file.driver=file,file.aio=native,file.filename=" + filepath.Join(dir, "disk.raw"),
		"-device", "qemu-xhci", "-device", "usb-tablet",
		"-vnc", "unix:" + filepath.Join(rd, "vnc.sock"),
		"-qmp", "unix:" + filepath.Join(rd, "qmp.sock") + ",server=on,wait=off",
	}
	if v.Performance { // memory ready at start and never swapped
		a = append(a, "-overcommit", "mem-lock=on")
	}
	if v.OS == "windows" {
		a = append(a, "-global", "driver=cfi.pflash01,property=secure,value=on",
			"-chardev", "socket,id=tpm,path="+filepath.Join(rd, "tpm.sock"), "-tpmdev", "emulator,id=tpm0,chardev=tpm", "-device", "tpm-crb,tpmdev=tpm0",
			"-device", "VGA")
	} else {
		a = append(a, "-device", "virtio-vga", "-device", "virtio-rng-pci")
	}
	// q35's SATA controller has six ports (ide.0-5) of one device each:
	// QEMU does not pick a free one by itself.
	port := 0
	sata := func() string { port++; return fmt.Sprintf("ide.%d", port-1) }
	nic := "e1000e"
	if v.Virtio {
		nic = "virtio-net-pci"
		a = append(a, "-device", "virtio-blk-pci,drive=disk0,iothread=io0,bootindex=1")
	} else {
		a = append(a, "-device", "ide-hd,drive=disk0,bus="+sata()+",bootindex=1")
	}
	net := "tap,id=net0,script=no,downscript=no,ifname=" + tap(v.Name)
	if v.Virtio {
		net += ",vhost=on"
	}
	a = append(a, "-netdev", net, "-device", nic+",netdev=net0,mac="+v.MAC)
	a = append(a, deviceArgs(v)...)
	cd := func(i int, path string) {
		a = append(a, "-drive", fmt.Sprintf("if=none,id=cd%d,media=cdrom,readonly=on,format=raw,file=%s", i, path),
			"-device", fmt.Sprintf("ide-cd,drive=cd%d,bus=%s,bootindex=%d", i, sata(), i+2))
	}
	if v.ISO != "" { // after the disk: an installed system starts, an empty disk is skipped
		cd(0, filepath.Join(p.ISOs, v.ISO))
	}
	if drv := virtioISO(p.ISOs); v.OS == "windows" && v.Virtio && drv != "" && !strings.Contains(drv, ",") {
		cd(1, drv)
	}
	return a
}

// qmp runs one command on a VM's control socket.
func qmp(ctx context.Context, socket, command string) (map[string]any, error) {
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(c)
	if _, err := r.ReadBytes('\n'); err != nil { // greeting
		return nil, err
	}
	var out map[string]any
	for _, cmd := range []string{"qmp_capabilities", command} {
		if _, err := fmt.Fprintf(c, "{\"execute\":%q}\n", cmd); err != nil {
			return nil, err
		}
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				if command == "quit" && errors.Is(err, io.EOF) {
					return nil, nil
				}
				return nil, err
			}
			var m struct {
				Return any
				Error  *struct{ Desc string }
				Event  string
			}
			if err := json.Unmarshal(line, &m); err != nil {
				return nil, err
			}
			if m.Error != nil {
				return nil, errors.New(m.Error.Desc)
			}
			if m.Event == "" {
				if l, ok := m.Return.([]any); ok {
					out = map[string]any{"list": l}
				} else {
					out, _ = m.Return.(map[string]any)
				}
				break
			}
		}
	}
	return out, nil
}

func memAvailable() uint64 {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemAvailable:" {
			kb, _ := strconv.ParseUint(f[1], 10, 64)
			return kb << 10
		}
	}
	return 0
}

func numCPU() int { return runtime.NumCPU() }

// noCOW turns copy-on-write off for new files in dir (btrfs; elsewhere the
// flag is refused, which is fine).
func noCOW(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close()
	const fsNoCOW = 0x00800000
	if fl, err := unix.IoctlGetInt(int(f.Fd()), unix.FS_IOC_GETFLAGS); err == nil {
		_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, fl|fsNoCOW)
	}
}
