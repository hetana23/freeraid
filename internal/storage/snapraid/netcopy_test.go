package snapraid

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openraid/openraid/internal/storage"
	"github.com/openraid/openraid/internal/sysexec"
)

func TestNetCopy(t *testing.T) {
	e := newEnv(t)
	addEnv(t, e)
	e.mountAll()
	mnt := "/mnt/import/net-192_168_0_10_photo_2024"
	e.mounts[mnt] = mountInfo{FSType: "cifs"}
	var unit, cred string
	var rsyncArgs []string
	e.b.lineRun = func(_ context.Context, _ func(string), name string, args ...string) (sysexec.Result, error) {
		if !slices.Contains(args, "--dry-run") {
			rsyncArgs = args
			b, _ := os.ReadFile(filepath.Join(e.b.unitDir, MountUnitName(mnt)))
			unit = string(b)
			es, _ := os.ReadDir(filepath.Join(e.root, "run/openraid/netcopy"))
			for _, x := range es {
				c, _ := os.ReadFile(filepath.Join(e.root, "run/openraid/netcopy", x.Name()))
				fi, _ := x.Info()
				cred = string(c) + fi.Mode().String()
			}
		}
		return sysexec.Result{}, nil
	}
	tok := RememberLogin("kim", "s3cret pw")
	params, _ := json.Marshal(NetCopyParams{Host: "192.168.0.10", Share: "photo 2024", Login: tok, User: "kim"})
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpNetCopyIn, params)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Title, `\\192.168.0.10\photo 2024`) || !strings.Contains(p.Title, "/mnt/user/imported-photo 2024") || strings.Contains(string(params), "s3cret") {
		t.Fatalf("plan %+v", p)
	}
	p.Params = params
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"What=//192.168.0.10/photo 2024\n", "Type=cifs", "Options=ro,credentials=/run/openraid/netcopy/cred-"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit misses %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "s3cret") || cred != "username=kim\npassword=s3cret pw\n-rw-------" {
		t.Errorf("credentials: %q / unit:\n%s", cred, unit)
	}
	if es, _ := os.ReadDir(filepath.Join(e.root, "run/openraid/netcopy")); len(es) != 0 {
		t.Error("credentials file left behind")
	}
	if !slices.Contains(rsyncArgs, "--exclude=@eaDir") || rsyncArgs[len(rsyncArgs)-1] != "/mnt/user/imported-photo 2024/" {
		t.Errorf("rsync %q", rsyncArgs)
	}
	var r *storage.RefusedError
	for _, bad := range []NetCopyParams{{Host: "a b", Share: "x"}, {Host: "nas", Share: "a/b"}, {Host: "nas", Share: "x", Login: "gone"}} {
		b, _ := json.Marshal(bad)
		if _, err := e.b.PlanOp(ctx, OpNetCopyIn, b); !errors.As(err, &r) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestNetShares(t *testing.T) {
	e := newEnv(t)
	e.run.out = map[string]sysexec.Result{}
	e.b.run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		if args[len(args)-2] != "-A" {
			t.Errorf("password on the command line: %q", args)
		}
		return sysexec.Result{Output: []byte("Disk|photo|\nDisk|home|Home\nIPC|IPC$|IPC Service\nDisk|admin$|\n")}, nil
	}
	got, err := e.b.NetShares(context.Background(), "nas.local", "kim", "pw")
	if err != nil || strings.Join(got, ",") != "photo,home" {
		t.Errorf("%v %v", got, err)
	}
	e.b.run = func(context.Context, string, ...string) (sysexec.Result, error) {
		return sysexec.Result{ExitCode: 1, Output: []byte("session setup failed: NT_STATUS_LOGON_FAILURE")}, nil
	}
	if _, err := e.b.NetShares(context.Background(), "nas.local", "kim", "bad"); err == nil || !strings.Contains(err.Error(), "비밀번호") {
		t.Errorf("logon failure: %v", err)
	}
}
