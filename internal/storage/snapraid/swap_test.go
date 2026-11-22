package snapraid

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
)

// swapEnv: synced array (parity file on parity1) plus a 10 GiB new disk.
func swapEnv(t *testing.T) (*env, string, *[]string, []byte) {
	t.Helper()
	e := newEnv(t)
	cfgPath, calls := addEnv(t, e)
	l := e.b.lister.(*fakeLister)
	l.disks = append(l.disks, storage.Disk{Name: "sdg", Device: e.dev("sdg"), ID: "scsi-big", SizeBytes: 10 << 30})
	e.mountAll()
	e.mounts[swapMountDir] = mountInfo{FSType: "ext4"}
	parity := bytes.Repeat([]byte("parity!"), 3<<20) // 21 MB: several copy chunks
	mustWrite(t, filepath.Join(e.root, "mnt/parity1/snapraid.parity"), string(parity))
	mustWrite(t, filepath.Join(e.root, "mnt/parity1/.snapraid.content"), "content")
	if err := os.MkdirAll(filepath.Join(e.root, swapMountDir), 0o755); err != nil {
		t.Fatal(err)
	}
	return e, cfgPath, calls, parity
}

func swapParams(id string, reuse bool) []byte {
	r := "false"
	if reuse {
		r = "true"
	}
	return []byte(`{"slot":"parity1","id":"` + id + `","reuseOld":` + r + `}`)
}

func TestParitySwapReusingOldDisk(t *testing.T) {
	e, cfgPath, calls, parity := swapEnv(t)
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpParitySwap, swapParams("scsi-big", true))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 2 || p.Destroys[0].ID != "scsi-big" || p.Destroys[1].Slot != "disk4" {
		t.Fatalf("plan = %+v", p)
	}
	p.Params = swapParams("scsi-big", true)
	var reports []storage.Progress
	if err := e.b.ApplyOp(ctx, p, func(r storage.Progress) { reports = append(reports, r) }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(e.root, swapMountDir, "snapraid.parity"))
	if err != nil || !bytes.Equal(got, parity) {
		t.Fatalf("parity copy differs: %v (%d bytes)", err, len(got))
	}
	if c, _ := os.ReadFile(filepath.Join(e.root, swapMountDir, ".snapraid.content")); string(c) != "content" {
		t.Error("content copy on the parity disk must move too")
	}
	sawFull := false
	for _, r := range reports {
		sawFull = sawFull || (r.Percent == 100 && r.BytesDone == uint64(len(parity)+len("content")))
	}
	if !sawFull {
		t.Error("progress must reach 100%")
	}
	all := strings.Join(*calls, "\n")
	oldID := testConfig().Parity[0]
	for _, want := range []string{"-L FR-PARITY1 " + filepath.Join(e.b.byIDDir, "scsi-big"), "-L FR-DISK4 " + filepath.Join(e.b.byIDDir, oldID)} {
		if !strings.Contains(all, want) {
			t.Errorf("format commands miss %q:\n%s", want, all)
		}
	}
	run := strings.Join(e.run.calls, "\n")
	if !strings.Contains(run, "systemctl start mnt-parity\\x2dnew.mount") || !strings.Contains(run, "systemctl stop mnt-parity1.mount") {
		t.Errorf("mount commands:\n%s", run)
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil {
		t.Fatal(err)
	}
	sc := cfg.Storage.SnapRAID
	if sc.Parity[0] != "scsi-big" || len(sc.Data) != 4 || sc.Data[3].Slot != "disk4" || sc.Data[3].ID != oldID {
		t.Errorf("saved layout: %+v", sc)
	}
}

func TestParitySwapKeepingOldDisk(t *testing.T) {
	e, cfgPath, calls, _ := swapEnv(t)
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpParitySwap, swapParams("scsi-big", false))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 1 {
		t.Fatalf("only the new disk is erased: %+v", p.Destroys)
	}
	p.Params = swapParams("scsi-big", false)
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(*calls, "\n"), "FR-DISK") {
		t.Error("old parity disk must not be formatted")
	}
	cfg, _ := config.Load(cfgPath, false)
	if sc := cfg.Storage.SnapRAID; sc.Parity[0] != "scsi-big" || len(sc.Data) != 3 {
		t.Errorf("saved layout: %+v", sc)
	}
}

func TestParitySwapRefusals(t *testing.T) {
	cases := map[string]struct {
		params []byte
		setup  func(e *env)
		want   string
	}{
		"smaller disk": {swapParams("scsi-spare", false), nil, "작음"},
		"data slot":    {[]byte(`{"slot":"disk1","id":"scsi-big"}`), nil, "패리티 슬롯"},
		"not mounted":  {swapParams("scsi-big", false), func(e *env) { delete(e.mounts, "/mnt/disk2") }, "마운트"},
		"interrupted sync": {swapParams("scsi-big", false), func(e *env) {
			e.b.status = &Status{SyncInProgress: true}
		}, "중단된 동기화"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e, _, _, _ := swapEnv(t)
			if tc.setup != nil {
				tc.setup(e)
			}
			_, err := e.b.PlanOp(context.Background(), OpParitySwap, tc.params)
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, tc.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, tc.want)
			}
		})
	}
}

// A failed mount must stop the copy: writing into the unmounted directory
// would fill the RAM root and "succeed".
func TestParitySwapNeedsRealMount(t *testing.T) {
	e, cfgPath, _, _ := swapEnv(t)
	delete(e.mounts, swapMountDir)
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpParitySwap, swapParams("scsi-big", false))
	if err != nil {
		t.Fatal(err)
	}
	p.Params = swapParams("scsi-big", false)
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.root, swapMountDir, "snapraid.parity")); !os.IsNotExist(err) {
		t.Error("nothing may be copied")
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Error("config must stay untouched")
	}
}
