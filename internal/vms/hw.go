package vms

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The VM's virtual hardware in detail (docs/ko/design-vms.md §6): what the
// form offers past the basics. Every field has a default that matches what
// a VM got before the field existed.

// Disk is a disk beyond the first: an image in the VM's folder, or a whole
// disk of the PC (by its /dev/disk/by-id name).
type Disk struct {
	File   string `yaml:"file,omitempty" json:"file"` // disk2.raw — chosen by the server
	SizeGB int    `yaml:"size_gb,omitempty" json:"sizeGB"`
	Bus    string `yaml:"bus,omitempty" json:"bus"`       // virtio | scsi | sata | usb
	Format string `yaml:"format,omitempty" json:"format"` // raw | qcow2
	Device string `yaml:"device,omitempty" json:"device"` // ata-…, nvme-…: a whole disk
}

// NIC is a network card beyond the first.
type NIC struct {
	Network string `yaml:"network,omitempty" json:"network"` // "" (behind the NAS) or a LAN bridge
	Model   string `yaml:"model,omitempty" json:"model"`
	MAC     string `yaml:"mac" json:"mac"`
}

var (
	macRE    = regexp.MustCompile(`^[0-9a-f][02468ace](:[0-9a-f]{2}){5}$`) // unicast
	byIDRE   = regexp.MustCompile(`^[A-Za-z0-9._:+-]{1,200}$`)
	shareRE  = regexp.MustCompile(`^[^/\\,\x00-\x1f.][^/\\,\x00-\x1f]{0,35}$`) // a virtiofs tag is 36 bytes at most
	busses   = []string{"virtio", "scsi", "sata", "usb"}
	nicKinds = map[string]string{"virtio": "virtio-net-pci", "virtio-net": "virtio-net-pci", "e1000e": "e1000e", "e1000": "e1000", "rtl8139": "rtl8139", "vmxnet3": "vmxnet3"}
	// QXL needs QEMU's SPICE modules, not in the image (and VNC gains nothing from it).
	videos = map[string]string{"virtio": "virtio-vga", "vga": "VGA", "vmware": "vmware-svga", "cirrus": "cirrus-vga", "none": ""}
)

// Where virtiofsd is in Debian and elsewhere.
var virtiofsdPaths = []string{"/usr/libexec/virtiofsd", "/usr/lib/qemu/virtiofsd", "/usr/bin/virtiofsd"}

func virtiofsd() string {
	for _, p := range virtiofsdPaths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (v VM) windows() bool { return v.OS == "windows" }

func orDefault(b *bool, d bool) bool {
	if b == nil {
		return d
	}
	return *b
}

func (v VM) i440fx() bool     { return v.Machine == "i440fx" }
func (v VM) uefi() bool       { return v.Firmware != "bios" }
func (v VM) secureBoot() bool { return v.uefi() && !v.i440fx() && orDefault(v.SecureBoot, v.windows()) }
func (v VM) tpm() bool        { return orDefault(v.TPM, v.windows()) }
func (v VM) hyperV() bool     { return orDefault(v.HyperV, v.windows()) }

func (v VM) diskBus() string {
	if v.DiskBus != "" {
		return v.DiskBus
	}
	if v.Virtio {
		return "virtio"
	}
	return "sata"
}

func (v VM) netModel() string {
	if v.NetModel != "" {
		return v.NetModel
	}
	if v.Virtio {
		return "virtio"
	}
	return "e1000e"
}

func (v VM) video() string {
	switch {
	case v.Video != "":
		return v.Video
	case v.windows():
		return "vga"
	}
	return "virtio"
}

// primary is the first disk's file.
func (v VM) primary() string {
	if v.DiskFormat == "qcow2" {
		return "disk.qcow2"
	}
	return "disk.raw"
}

// nics are all network cards, the first one first.
func (v VM) nics() []NIC {
	return append([]NIC{{Network: v.Network, Model: v.netModel(), MAC: v.MAC}}, v.NICs...)
}

// tapOf is the host side of network card i.
func tapOf(name string, i int) string {
	if i == 0 {
		return tap(name)
	}
	return tap(fmt.Sprintf("%s/%d", name, i))
}

func newMAC() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2])
}

// files are the VM's files in its folder (snapshots and copies take them).
func (v VM) files() []string {
	out := []string{v.primary()}
	for _, d := range v.Disks {
		if d.File != "" {
			out = append(out, d.File)
		}
	}
	return append(out, "vars.fd", "tpm")
}

// sataPorts: q35 has six SATA ports, i440fx two IDE channels of two.
func (v VM) sataPorts() int {
	if v.i440fx() {
		return 4
	}
	return 6
}

// cds are the CD images: the installer, then the drivers.
func (v VM) cds(isos string) []string {
	var out []string
	if v.ISO != "" {
		out = append(out, filepath.Join(isos, v.ISO))
	}
	switch v.DriverISO {
	case "none":
	case "":
		if drv := virtioISO(isos); v.windows() && v.Virtio && drv != "" && !strings.Contains(drv, ",") {
			out = append(out, drv)
		}
	default:
		out = append(out, filepath.Join(isos, v.DriverISO))
	}
	return out
}

// checkDetail checks the detailed settings (after check: name, sizes).
func (m *Manager) checkDetail(v *VM, p Paths) error {
	one := func(val, what string, ok ...string) error {
		if val != "" && !slices.Contains(ok, val) {
			return refuse("%s 을(를) 다시 고르세요", what)
		}
		return nil
	}
	if err := firstErr(
		one(v.CPUMode, "CPU 모드", "host", "emulated"),
		one(v.Machine, "머신 종류", "q35", "i440fx"),
		one(v.Firmware, "BIOS", "uefi", "bios"),
		one(v.USBController, "USB 컨트롤러", "xhci", "ehci", "nec"),
		one(v.Video, "화면 장치", keys(videos)...),
		one(v.Sound, "소리 장치", "ich9", "ac97", "none"),
		one(v.DiskBus, "디스크 연결 방식", busses...),
		one(v.DiskFormat, "디스크 형식", "raw", "qcow2"),
		one(v.ISOBus, "ISO 연결 방식", "sata", "usb"),
		one(v.BootFrom, "부팅 순서", "disk", "cd"),
		one(v.NetModel, "네트워크 카드 종류", keys(nicKinds)...),
	); err != nil {
		return err
	}
	if len(v.Description) > 200 || strings.ContainsAny(v.Description, "\n\r") {
		return refuse("설명은 한 줄 200자까지입니다")
	}
	if len(v.Template) > 40 {
		return refuse("템플릿 이름이 너무 깁니다")
	}
	if orDefault(v.SecureBoot, false) && (!v.uefi() || v.i440fx()) {
		return refuse("보안 부팅은 UEFI 와 Q35 에서만 됩니다")
	}
	// CPUs by hand: one host thread per vCPU.
	if len(v.Pin) > 0 {
		seen := map[int]bool{}
		for _, c := range v.Pin {
			if c < 0 || c >= m.CPUs || seen[c] {
				return refuse("고른 CPU 를 다시 확인하세요")
			}
			seen[c] = true
		}
		v.CPUs = len(v.Pin)
	}
	if v.DriverISO != "" && v.DriverISO != "none" {
		if !isoRE.MatchString(v.DriverISO) {
			return refuse("드라이버 ISO 를 다시 고르세요")
		}
		if _, err := os.Stat(filepath.Join(p.ISOs, v.DriverISO)); err != nil {
			return refuse("ISO 파일 %s 가 없습니다", v.DriverISO)
		}
	}
	// Network cards.
	if len(v.NICs) > 3 {
		return refuse("네트워크 카드는 4개까지입니다")
	}
	v.MAC = strings.ToLower(strings.TrimSpace(v.MAC))
	if v.MAC != "" && !macRE.MatchString(v.MAC) {
		return refuse("MAC 주소 형식이 올바르지 않습니다 (예: 52:54:00:12:34:56)")
	}
	for i := range v.NICs {
		n := &v.NICs[i]
		n.MAC = strings.ToLower(strings.TrimSpace(n.MAC))
		if n.MAC == "" {
			n.MAC = newMAC()
		}
		if err := one(n.Model, "네트워크 카드 종류", keys(nicKinds)...); err != nil {
			return err
		}
		if n.Model == "" {
			n.Model = v.netModel()
		}
		if !macRE.MatchString(n.MAC) {
			return refuse("MAC 주소 형식이 올바르지 않습니다 (예: 52:54:00:12:34:56)")
		}
		if n.Network != "" && !lanRE.MatchString(n.Network) {
			return refuse("네트워크를 다시 고르세요")
		}
	}
	macs := map[string]bool{}
	for _, n := range v.nics() {
		if n.MAC != "" && macs[n.MAC] {
			return refuse("네트워크 카드마다 MAC 주소가 달라야 합니다")
		}
		macs[n.MAC] = true
	}
	// Disks.
	if len(v.Disks) > 8 {
		return refuse("디스크는 추가로 8개까지입니다")
	}
	sata := 0
	if v.diskBus() == "sata" {
		sata++
	}
	for i := range v.Disks {
		d := &v.Disks[i]
		if err := firstErr(one(d.Bus, "디스크 연결 방식", busses...), one(d.Format, "디스크 형식", "raw", "qcow2")); err != nil {
			return err
		}
		if d.Bus == "" {
			d.Bus = v.diskBus()
		}
		if d.Bus == "sata" {
			sata++
		}
		switch {
		case d.Device != "":
			if !byIDRE.MatchString(d.Device) || strings.Contains(d.Device, "-part") {
				return refuse("디스크를 다시 고르세요")
			}
			d.SizeGB, d.Format, d.File = 0, "", ""
		case d.SizeGB < 1 || d.SizeGB > 64<<10:
			return refuse("추가 디스크는 1GB 이상이어야 합니다")
		}
	}
	if v.ISOBus != "usb" {
		sata += len(v.cds(p.ISOs))
	}
	if sata > v.sataPorts() {
		return refuse("SATA 로 연결한 디스크·CD 가 %d개라 자리(%d개)가 모자랍니다 — 일부를 VirtIO 나 SCSI 로 바꾸세요", sata, v.sataPorts())
	}
	// Shared folders.
	if len(v.Shares) > 0 {
		if m.SharesRoot == "" {
			return refuse("공유 폴더를 VM 에 연결할 수 없는 상태입니다")
		}
		if len(v.Shares) > 8 {
			return refuse("공유 폴더는 8개까지입니다")
		}
		for _, s := range v.Shares {
			if !shareRE.MatchString(s) {
				return refuse("공유 폴더 이름 %q 는 VM 에 연결할 수 없습니다 (쉼표 없이 36자까지)", s)
			}
		}
	}
	return nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// checkDisks checks the whole disks given to v: present, not used by the
// NAS or by another VM. They return their /dev names.
func (m *Manager) checkDisks(v VM) error {
	for _, d := range v.Disks {
		if d.Device == "" {
			continue
		}
		dev, err := filepath.EvalSymlinks(filepath.Join(m.Dev, "disk/by-id", d.Device))
		if err != nil {
			return refuse("디스크 %s 가 연결돼 있지 않습니다 — 연결하거나 VM 설정에서 빼세요", d.Device)
		}
		if m.DiskInUse == nil || m.DiskInUse(filepath.Base(dev)) {
			return refuse("디스크 %s 는 NAS 가 쓰고 있어 VM 에 줄 수 없습니다", d.Device)
		}
		for _, o := range m.all() {
			if o.Name != v.Name && slices.ContainsFunc(o.Disks, func(x Disk) bool { return x.Device == d.Device }) {
				return refuse("디스크 %s 는 VM %s 에 연결돼 있습니다", d.Device, o.Name)
			}
		}
	}
	return nil
}

// checkShares checks the shared folders exist.
func (m *Manager) checkShares(v VM) error {
	for _, s := range v.Shares {
		if fi, err := os.Stat(filepath.Join(m.SharesRoot, s)); err != nil || !fi.IsDir() {
			return refuse("공유 폴더 %s 가 없습니다 (어레이가 시작됐는지 확인하세요)", s)
		}
	}
	return nil
}

// ShareNames lists the NAS shares a VM can be given.
func (m *Manager) ShareNames() []string {
	out := []string{}
	if m.SharesRoot == "" {
		return out
	}
	es, _ := os.ReadDir(m.SharesRoot)
	for _, e := range es {
		// Synology's own folders (@eaDir, @appstore, #recycle …) are not shares.
		if e.IsDir() && shareRE.MatchString(e.Name()) && !strings.HasPrefix(e.Name(), "@") && !strings.HasPrefix(e.Name(), "#") {
			out = append(out, e.Name())
		}
	}
	return out
}

// HostDisk is a whole disk of the PC a VM could be given.
type HostDisk struct {
	ID      string `json:"id"`  // by-id name
	Dev     string `json:"dev"` // sdb
	SizeGB  int    `json:"sizeGB"`
	Blocked string `json:"blocked,omitempty"`
	UsedBy  string `json:"usedBy,omitempty"`
}

// HostDisks lists the PC's whole disks, one name each (ata-, nvme-, usb-
// before the others), saying which cannot go to a VM.
func (m *Manager) HostDisks() []HostDisk {
	links, _ := filepath.Glob(filepath.Join(m.Dev, "disk/by-id/*"))
	slices.SortFunc(links, func(a, b string) int { return rank(a) - rank(b) })
	seen := map[string]bool{}
	used := map[string]string{}
	for _, o := range m.all() {
		for _, d := range o.Disks {
			if d.Device != "" {
				used[d.Device] = o.Name
			}
		}
	}
	out := []HostDisk{}
	for _, l := range links {
		id := filepath.Base(l)
		if strings.Contains(id, "-part") || !byIDRE.MatchString(id) {
			continue
		}
		dev, err := filepath.EvalSymlinks(l)
		if b := filepath.Base(dev); strings.HasPrefix(b, "dm-") || strings.HasPrefix(b, "md") || strings.HasPrefix(b, "loop") {
			continue // made by the NAS from real disks (encryption, RAID): not a disk of its own
		}
		if err != nil || seen[dev] {
			continue
		}
		seen[dev] = true
		name := filepath.Base(dev)
		h := HostDisk{ID: id, Dev: name, UsedBy: used[id]}
		if b, err := os.ReadFile(filepath.Join(m.Sys, "class/block", name, "size")); err == nil {
			var sectors int64
			fmt.Sscan(strings.TrimSpace(string(b)), &sectors)
			h.SizeGB = int(sectors * 512 / 1e9)
		}
		if m.DiskInUse == nil || m.DiskInUse(name) {
			h.Blocked = "NAS 가 쓰는 디스크"
		}
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b HostDisk) int { return strings.Compare(a.Dev, b.Dev) })
	return out
}

func rank(link string) int {
	for i, p := range []string{"nvme-", "ata-", "usb-", "scsi-"} {
		if strings.HasPrefix(filepath.Base(link), p) && !strings.HasPrefix(filepath.Base(link), "nvme-eui") {
			return i
		}
	}
	return 9
}

// makeDisks creates the image files of disks that have none yet.
func (m *Manager) makeDisks(ctx context.Context, v *VM, dir string) error {
	for i := range v.Disks {
		d := &v.Disks[i]
		if d.Device != "" || d.File != "" {
			continue
		}
		ext := "raw"
		if d.Format == "qcow2" {
			ext = "qcow2"
		}
		for n := 2; ; n++ {
			f := fmt.Sprintf("disk%d.%s", n, ext)
			_, e1 := os.Stat(filepath.Join(dir, fmt.Sprintf("disk%d.raw", n)))
			_, e2 := os.Stat(filepath.Join(dir, fmt.Sprintf("disk%d.qcow2", n)))
			taken := slices.ContainsFunc(v.Disks, func(x Disk) bool { return strings.HasPrefix(x.File, fmt.Sprintf("disk%d.", n)) })
			if e1 != nil && e2 != nil && !taken {
				d.File = f
				break
			}
		}
		if err := m.makeImage(ctx, filepath.Join(dir, d.File), d.SizeGB); err != nil {
			return err
		}
	}
	return nil
}

// makeImage creates an empty disk image: a sparse raw file, or qcow2.
func (m *Manager) makeImage(ctx context.Context, path string, gb int) error {
	if !strings.HasSuffix(path, ".qcow2") {
		return m.makeDisk(path, gb)
	}
	r, err := m.Run(ctx, "qemu-img", "create", "-q", "-f", "qcow2", "-o", "lazy_refcounts=on", path, fmt.Sprintf("%dG", gb))
	if err == nil && r.ExitCode != 0 {
		err = fmt.Errorf("qemu-img: %s", strings.TrimSpace(string(r.Output)))
	}
	if err != nil {
		return err
	}
	return m.own(path)
}

// growImage makes a disk image bigger (never smaller).
func (m *Manager) growImage(ctx context.Context, path string, gb int) error {
	if !strings.HasSuffix(path, ".qcow2") {
		return os.Truncate(path, int64(gb)<<30)
	}
	r, err := m.Run(ctx, "qemu-img", "resize", "-q", "-f", "qcow2", path, fmt.Sprintf("%dG", gb))
	if err == nil && r.ExitCode != 0 {
		err = fmt.Errorf("qemu-img: %s", strings.TrimSpace(string(r.Output)))
	}
	return err
}

// mergeDisks keeps what cannot change in disks that existed (their file,
// format, size floor, whole disk) and returns an error for a shrink.
func mergeDisks(old, new []Disk) ([]Disk, error) {
	for i := range new {
		n := &new[i]
		if n.File == "" {
			continue
		}
		j := slices.IndexFunc(old, func(o Disk) bool { return o.File == n.File })
		if j < 0 {
			n.File = "" // unknown: a new disk
			continue
		}
		n.Format, n.Device = old[j].Format, ""
		if n.SizeGB < old[j].SizeGB {
			return nil, refuse("디스크 %s 는 줄일 수 없습니다 (지금 %dGB)", n.File, old[j].SizeGB)
		}
	}
	return new, nil
}

// diskRule lets QEMU (nobody, group kvm) open the whole disks of v, by a
// udev rule that lasts until the next boot.
func (m *Manager) diskRule(ctx context.Context, v VM) error {
	var b strings.Builder
	for _, d := range v.Disks {
		if d.Device != "" {
			fmt.Fprintf(&b, "SUBSYSTEM==\"block\", ENV{DEVTYPE}==\"disk\", SYMLINK==\"disk/by-id/%s\", GROUP=\"kvm\", MODE=\"0660\"\n", d.Device)
		}
	}
	rule := filepath.Join(m.UdevRules, "90-openraid-vmdisk-"+v.Name+".rules")
	if b.Len() == 0 {
		_ = os.Remove(rule)
		return nil
	}
	if err := os.MkdirAll(m.UdevRules, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(rule, []byte(b.String()), 0o644); err != nil {
		return err
	}
	for _, a := range [][]string{{"control", "--reload"}, {"trigger", "--settle", "--subsystem-match=block", "--property-match=DEVTYPE=disk"}} {
		if r, err := m.Run(ctx, "udevadm", a...); err != nil || r.ExitCode != 0 {
			return fmt.Errorf("udevadm: %v %s", err, r.Output)
		}
	}
	return nil
}

// startShares runs one virtiofsd per shared folder, as nobody:users like
// the SMB shares; each ends when the VM lets go of it.
func (m *Manager) startShares(ctx context.Context, v VM) error {
	if len(v.Shares) == 0 {
		return nil
	}
	bin := virtiofsd()
	if bin == "" {
		return refuse("이 이미지에는 virtiofsd 가 없어 공유 폴더를 연결할 수 없습니다")
	}
	for i, s := range v.Shares {
		u := fmt.Sprintf("openraid-vmfs-%s-%d.service", v.Name, i)
		_, _ = m.Run(ctx, "systemctl", "stop", u) // one left from a start that failed
		sock := filepath.Join(m.run(v.Name), fmt.Sprintf("fs%d.sock", i))
		if err := m.spawn(ctx, u, bin, "--socket-path="+sock, "--shared-dir="+filepath.Join(m.SharesRoot, s),
			"--sandbox=none", "--cache=auto", "--inode-file-handles=never", "--announce-submounts"); err != nil {
			return err
		}
		waitFor(sock)
	}
	return nil
}

// Options is what the form can offer on this PC.
type Options struct {
	Cores    [][]int    `json:"cores"`  // physical cores as their hardware threads
	Pinned   []int      `json:"pinned"` // threads running VMs hold now
	Shares   []string   `json:"shares"`
	Disks    []HostDisk `json:"disks"`
	Virtiofs bool       `json:"virtiofs"` // shared folders can work
}

// Options lists the CPUs, shares and whole disks.
func (m *Manager) Options(ctx context.Context) Options {
	o := Options{Cores: cores(m.Sys), Pinned: []int{}, Shares: m.ShareNames(), Disks: m.HostDisks(), Virtiofs: virtiofsd() != ""}
	if o.Cores == nil {
		o.Cores = [][]int{}
	}
	for _, v := range m.all() {
		if m.state(ctx, v.Name) != "stopped" {
			b, _ := os.ReadFile(filepath.Join(m.run(v.Name), "cpus"))
			o.Pinned = append(o.Pinned, parseList(strings.TrimSpace(string(b)))...)
		}
	}
	return o
}

// Command is the QEMU command line the VM starts with (to read; the form
// is how it changes).
func (m *Manager) Command(name string) ([]string, error) {
	v, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	p, err := m.Locate()
	if err != nil {
		return nil, refuse("%s", err)
	}
	return append([]string{"qemu-system-x86_64"}, m.args(v, p)...), nil
}
