package shares

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
)

func TestRecycleBin(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	if err := m.CreateShare(ctx, config.Share{Name: "docs", Access: config.AccessPublic, Recycle: true, RecycleDays: 7}); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateShare(ctx, config.Share{Name: "plain", Access: config.AccessPublic}); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(m.SmbConf)
	docs, plain, _ := strings.Cut(string(conf)[strings.Index(string(conf), "[docs]"):], "[plain]")
	if !strings.Contains(docs, "recycle:repository = #recycle") || !strings.Contains(docs, "vfs objects = catia fruit streams_xattr recycle") || strings.Contains(plain, "recycle") {
		t.Fatalf("smb.conf:\n%s", conf)
	}
	if l := m.List(); !l[0].Recycle || l[0].RecycleDays != 7 || l[1].RecycleDays != config.DefaultRecycleDays {
		t.Errorf("list: %+v", l)
	}
	// Files in the bin: emptied when their ctime is older than 7 days.
	bin := filepath.Join(m.Root, "mnt/user/docs/#recycle")
	os.MkdirAll(filepath.Join(bin, "a/b"), 0o755)
	os.WriteFile(filepath.Join(bin, "a/b/old.txt"), []byte("12345"), 0o644)
	os.WriteFile(filepath.Join(bin, "new.txt"), []byte("x"), 0o644)
	m.Now = func() time.Time { return time.Now().Add(3 * 24 * time.Hour) }
	if freed, err := m.CleanRecycle(ctx); err != nil || freed != 0 {
		t.Fatalf("3 days later: %d %v", freed, err)
	}
	m.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if freed, err := m.CleanRecycle(ctx); err != nil || freed != 6 {
		t.Fatalf("8 days later: %d %v", freed, err)
	}
	if _, err := os.Stat(filepath.Join(bin, "a")); !os.IsNotExist(err) {
		t.Error("empty folders stay")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Error("the bin itself went")
	}
	// Empty now.
	m.Now = time.Now
	os.WriteFile(filepath.Join(bin, "x"), []byte("abc"), 0o644)
	if freed, err := m.EmptyRecycle(ctx, "docs"); err != nil || freed != 3 {
		t.Errorf("empty: %d %v", freed, err)
	}
	if _, err := m.EmptyRecycle(ctx, "nope"); err != ErrNotFound {
		t.Errorf("missing share: %v", err)
	}
	// The shares outside the pool are not walked.
	if freed, _ := m.EmptyRecycle(ctx, "plain"); freed != 0 {
		t.Error("plain")
	}
}

func TestTimeMachine(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	if err := m.CreateShare(ctx, config.Share{Name: "mac", Access: config.AccessPublic, TimeMachine: true, TimeMachineGB: 500}); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(m.SmbConf)
	if !strings.Contains(string(conf), "fruit:time machine = yes\n\tfruit:time machine max size = 500G") {
		t.Errorf("smb.conf:\n%s", conf)
	}
	ad, err := os.ReadFile(m.AdiskFile)
	if err != nil || !strings.Contains(string(ad), "dk0=adVN=mac,adVF=0x82") || !strings.Contains(string(ad), "_adisk._tcp") {
		t.Errorf("adisk %v:\n%s", err, ad)
	}
	if l := m.List(); !l[0].TimeMachine || l[0].TimeMachineGB != 500 {
		t.Errorf("list %+v", l[0])
	}
	if err := m.UpdateShare(ctx, "mac", config.Share{Name: "mac", Access: config.AccessPublic}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.AdiskFile); !os.IsNotExist(err) {
		t.Error("announcement stays without Time Machine shares")
	}
}

func TestShareUsage(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	m.CreateShare(ctx, config.Share{Name: "docs", Access: config.AccessPublic})
	os.WriteFile(filepath.Join(m.Root, "mnt/user/docs/a"), make([]byte, 10000), 0o644)
	if l := m.List(); l[0].UsageAt != "" {
		t.Error("measured before measuring")
	}
	if err := m.MeasureUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if l := m.List(); l[0].UsedBytes < 10000 || l[0].UsageAt == "" {
		t.Errorf("usage %+v", l[0])
	}
}

func TestNFS(t *testing.T) {
	m, f := newManager(t)
	m.ExportsFile = filepath.Join(m.Root, "etc/exports.d/freeraid.exports")
	ctx := context.Background()
	if err := m.CreateShare(ctx, config.Share{Name: "media", Access: config.AccessPublic, NFS: "ro"}); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateShare(ctx, config.Share{Name: "work", Access: config.AccessPublic, NFS: "rw", NFSHosts: []string{"192.168.0.30"}}); err != nil {
		t.Fatal(err)
	}
	ex, _ := os.ReadFile(m.ExportsFile)
	lines := strings.Split(strings.TrimSpace(string(ex)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "/mnt/user/media\" 10.0.0.0/8(ro,") || strings.Count(lines[1], "(ro,") != 3 ||
		!strings.Contains(lines[2], "/mnt/user/work\" 192.168.0.30(rw,") || !strings.Contains(lines[2], "all_squash") || !strings.Contains(lines[2], ",fsid=") {
		t.Errorf("exports:\n%s", ex)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "systemctl start nfs-server.service\nexportfs -ra") || m.NFSServing() != 2 {
		t.Errorf("calls %v", f.calls)
	}
	if err := m.CreateShare(ctx, config.Share{Name: "bad", Access: config.AccessPublic, NFS: "rw", NFSHosts: []string{"everyone"}}); err == nil {
		t.Error("bad host accepted")
	}
	f.calls = nil
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if ex, _ := os.ReadFile(m.ExportsFile); strings.Contains(string(ex), "/mnt") || !strings.Contains(strings.Join(f.calls, "\n"), "systemctl stop nfs-server.service") {
		t.Errorf("stop: %v\n%s", f.calls, ex)
	}
}

func TestPlacement(t *testing.T) {
	m, _ := newManager(t)
	ctx := context.Background()
	disks := filepath.Join(m.Root, "mnt")
	for _, d := range []string{"disk1", "disk2", "disk3"} {
		os.MkdirAll(filepath.Join(disks, d), 0o755)
	}
	m.DataDisks = func() ([]string, map[string]string) {
		return []string{"disk1", "disk2", "disk3"}, map[string]string{
			"disk1": filepath.Join(disks, "disk1"), "disk2": filepath.Join(disks, "disk2"), "disk3": filepath.Join(disks, "disk3")}
	}
	// disk1 has the folder with a file, disk3 an empty one.
	os.MkdirAll(filepath.Join(disks, "disk1/movies"), 0o755)
	os.WriteFile(filepath.Join(disks, "disk1/movies/a.mkv"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(disks, "disk3/movies"), 0o755)
	if err := m.CreateShare(ctx, config.Share{Name: "movies", Access: config.AccessPublic, Disks: []string{"disk2"}}); err != nil {
		t.Fatal(err)
	}
	for d, want := range map[string]bool{"disk1": true, "disk2": true, "disk3": false} {
		if _, err := os.Stat(filepath.Join(disks, d, "movies")); (err == nil) != want {
			t.Errorf("%s: folder %v, want %v", d, err == nil, want)
		}
	}
	if l := m.List(); strings.Join(l[0].DisksOn, ",") != "disk1,disk2" || strings.Join(l[0].Disks, ",") != "disk2" {
		t.Errorf("list %+v", l[0])
	}
	if err := m.CreateShare(ctx, config.Share{Name: "x", Access: config.AccessPublic, Disks: []string{"parity1"}}); err == nil {
		t.Error("bad disk accepted")
	}
}
