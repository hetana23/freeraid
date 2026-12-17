package replica

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openraid/openraid/internal/sysexec"
)

type env struct {
	m      *Manager
	pool   string
	target string // what the fake mount shows
	mounts []string
	now    time.Time
	notes  []string
}

// newEnv: a pool with data/사진, and mount.cifs replaced by a bind of a
// local folder (rsync runs for real).
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{pool: filepath.Join(root, "pool"), target: filepath.Join(root, "target"),
		now: time.Date(2026, 12, 17, 3, 0, 0, 0, time.Local)}
	os.MkdirAll(filepath.Join(e.pool, "data/사진/2024"), 0o755)
	os.MkdirAll(e.target, 0o755)
	m := New(filepath.Join(root, "boot/backup-jobs"), true, e.pool)
	m.MountRoot = filepath.Join(root, "mnt")
	m.CredDir = filepath.Join(root, "run/cred")
	m.LogDir = filepath.Join(root, "run/log")
	m.Now = func() time.Time { return e.now }
	m.Notify = func(title, msg string) { e.notes = append(e.notes, title+": "+msg) }
	m.Run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		e.mounts = append(e.mounts, name+" "+strings.Join(args, " "))
		switch name {
		case "mount.cifs":
			cred := strings.TrimPrefix(strings.Split(args[3], ",")[1], "credentials=")
			b, _ := os.ReadFile(cred)
			if !strings.Contains(string(b), "password=secret\n") {
				return sysexec.Result{ExitCode: 32, Output: []byte("mount error(13): Permission denied")}, nil
			}
			os.Remove(args[1])
			return sysexec.Result{}, os.Symlink(e.target, args[1])
		case "umount":
			return sysexec.Result{}, os.Remove(args[0])
		}
		return sysexec.Result{}, nil
	}
	e.m = m
	return e
}

func (e *env) write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(filepath.Join(e.pool, p)), 0o755)
	if err := os.WriteFile(filepath.Join(e.pool, p), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *env) runJob(t *testing.T, name string) Job {
	t.Helper()
	if err := e.m.Start(name, "손으로"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 500 && e.m.running(name); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	j, _ := e.m.Get(name)
	return j
}

func read(p string) string { b, _ := os.ReadFile(p); return string(b) }

var job = Job{Name: "photos", Source: "data/사진", Host: "192.168.0.10", Share: "backup", Path: "openraid/사진",
	User: "kim", Password: "secret", Mode: Versions, KeepDays: 7, Schedule: "0 3 * * *"}

func TestVersionsKeepsChangedAndDeleted(t *testing.T) {
	e := newEnv(t)
	if err := e.m.Save("", job); err != nil {
		t.Fatal(err)
	}
	e.write(t, "data/사진/2024/a.jpg", "v1")
	e.write(t, "data/사진/b.jpg", "b")
	e.write(t, "data/사진/#recycle/old.jpg", "x")
	j := e.runJob(t, "photos")
	if j.Last == nil || !j.Last.OK || j.Last.Files != 2 {
		t.Fatalf("first run %+v", j.Last)
	}
	dst := filepath.Join(e.target, "openraid/사진")
	if read(filepath.Join(dst, "2024/a.jpg")) != "v1" || read(filepath.Join(dst, "b.jpg")) != "b" {
		t.Fatal("not copied")
	}
	if _, err := os.Stat(filepath.Join(dst, "#recycle")); err == nil {
		t.Error("recycle bin copied")
	}

	// change one, delete one: both old copies go to #versions/<time>.
	e.now = e.now.Add(24 * time.Hour)
	e.write(t, "data/사진/2024/a.jpg", "v2")
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(e.pool, "data/사진/2024/a.jpg"), later, later)
	os.Remove(filepath.Join(e.pool, "data/사진/b.jpg"))
	j = e.runJob(t, "photos")
	if !j.Last.OK {
		t.Fatalf("second run %+v", j.Last)
	}
	ver := filepath.Join(dst, VersionsDir, e.now.Format(stamp))
	if read(filepath.Join(dst, "2024/a.jpg")) != "v2" || read(filepath.Join(ver, "2024/a.jpg")) != "v1" || read(filepath.Join(ver, "b.jpg")) != "b" {
		t.Fatal("old versions not kept")
	}
	if _, err := os.Stat(filepath.Join(dst, "b.jpg")); err == nil {
		t.Error("deleted file still in the copy")
	}

	// 8 days later the version is older than keep_days and goes.
	e.now = e.now.Add(8 * 24 * time.Hour)
	j = e.runJob(t, "photos")
	if !j.Last.OK || j.Last.Pruned != 1 {
		t.Fatalf("prune %+v", j.Last)
	}
	if _, err := os.Stat(ver); err == nil {
		t.Error("old version kept")
	}
	if _, err := os.Stat(filepath.Join(e.m.MountRoot, "photos")); err == nil {
		t.Error("still mounted")
	}
	if es, _ := os.ReadDir(e.m.CredDir); len(es) != 0 {
		t.Error("credentials left behind")
	}
}

func TestMirrorAndWrongPassword(t *testing.T) {
	e := newEnv(t)
	j := job
	j.Mode, j.Path, j.Password = Mirror, "", "wrong"
	if err := e.m.Save("", j); err != nil {
		t.Fatal(err)
	}
	e.write(t, "data/사진/a.jpg", "a")
	got := e.runJob(t, "photos")
	if got.Last.OK || !strings.Contains(got.Last.Error, "비밀번호") || len(e.notes) != 1 {
		t.Fatalf("wrong password: %+v %v", got.Last, e.notes)
	}
	// a new password; empty keeps it.
	j.Password = "secret"
	if err := e.m.Save("photos", j); err != nil {
		t.Fatal(err)
	}
	j.Password = ""
	j.Description = "가족 사진"
	if err := e.m.Save("photos", j); err != nil {
		t.Fatal(err)
	}
	got = e.runJob(t, "photos")
	if !got.Last.OK || read(filepath.Join(e.target, "a.jpg")) != "a" {
		t.Fatalf("mirror %+v", got.Last)
	}
	if _, err := os.Stat(filepath.Join(e.target, VersionsDir)); err == nil {
		t.Error("mirror kept versions")
	}
	if got.Password != "" || !got.HasPassword {
		t.Error("password shown")
	}
	if s := e.m.Scheduled(); s["photos"] != "0 3 * * *" {
		t.Errorf("scheduled %v", s)
	}
}

func TestRefused(t *testing.T) {
	e := newEnv(t)
	for _, bad := range []func(*Job){
		func(j *Job) { j.Source = "../etc" },
		func(j *Job) { j.Source = "" },
		func(j *Job) { j.Host = "a b" },
		func(j *Job) { j.Share = "x/y" },
		func(j *Job) { j.Path = "a/../../b" },
		func(j *Job) { j.Mode = "copy" },
		func(j *Job) { j.Schedule = "daily" },
		func(j *Job) { j.Name = "Photos" },
	} {
		j := job
		bad(&j)
		if err := e.m.Save("", j); err == nil {
			t.Errorf("accepted %+v", j)
		}
	}
	if err := e.m.Save("", job); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Save("", job); err == nil {
		t.Error("duplicate accepted")
	}
	e.m.PoolUp = func() bool { return false }
	if err := e.m.Start("photos", "x"); err == nil {
		t.Error("ran without the array")
	}
}

func TestParseProgress(t *testing.T) {
	p, ok := parseProgress("  1,234,567,890  42%  110.52MB/s    0:01:02 (xfr#3, to-chk=10/20)")
	if !ok || p != "42% · 1.1 GB 복사 · 110.52MB/s" {
		t.Errorf("%q %v", p, ok)
	}
}

// A pull: the other NAS's folder into a new pool folder, owned like shared
// files, with old versions kept on this side; mounted read-only.
func TestPullIntoNewFolder(t *testing.T) {
	e := newEnv(t)
	var owned []string
	e.m.Chown = func(p string) error { owned = append(owned, filepath.Base(p)); return nil }
	src := filepath.Join(e.target, "photo")
	os.MkdirAll(filepath.Join(src, "2024"), 0o755)
	os.WriteFile(filepath.Join(src, "2024/a.jpg"), []byte("v1"), 0o644)
	os.WriteFile(filepath.Join(src, "b.jpg"), []byte("b"), 0o644)
	j := job
	j.Direction, j.Source, j.Path = Pull, "backup/synology/photo", "photo"
	if err := e.m.Save("", j); err != nil {
		t.Fatal(err)
	}
	got := e.runJob(t, "photos")
	if !got.Last.OK || got.Last.Files != 2 {
		t.Fatalf("pull %+v", got.Last)
	}
	local := filepath.Join(e.pool, "backup/synology/photo")
	if read(filepath.Join(local, "2024/a.jpg")) != "v1" || read(filepath.Join(local, Marker)) != "photos\n" {
		t.Fatal("not pulled")
	}
	if fi, _ := os.Stat(filepath.Join(local, "b.jpg")); fi.Mode().Perm() != 0o664 {
		t.Errorf("mode %v", fi.Mode())
	}
	if strings.Join(owned, ",") != "backup,synology,photo,"+Marker {
		t.Errorf("owned %v", owned)
	}
	if !strings.Contains(e.mounts[0], " -o ro,") {
		t.Errorf("mounted %s", e.mounts[0])
	}
	// a deletion over there: kept here in #versions.
	os.Remove(filepath.Join(src, "b.jpg"))
	e.now = e.now.Add(time.Hour)
	got = e.runJob(t, "photos")
	if !got.Last.OK || read(filepath.Join(local, VersionsDir, e.now.Format(stamp), "b.jpg")) != "b" {
		t.Fatalf("version %+v", got.Last)
	}
	// the source looks empty (a mount problem?): nothing here is deleted.
	os.RemoveAll(src)
	os.MkdirAll(src, 0o755)
	got = e.runJob(t, "photos")
	if got.Last.OK || !strings.Contains(got.Last.Error, "비어 있습니다") || read(filepath.Join(local, "2024/a.jpg")) != "v1" {
		t.Fatalf("empty source %+v", got.Last)
	}
}

// A pull never fills a pool folder that has other files in it.
func TestPullRefusesFolderWithFiles(t *testing.T) {
	e := newEnv(t)
	e.write(t, "data/사진/mine.jpg", "mine") // the user's own files
	os.MkdirAll(filepath.Join(e.target, "photo"), 0o755)
	os.WriteFile(filepath.Join(e.target, "photo/x.jpg"), []byte("x"), 0o644)
	j := job
	j.Direction, j.Path, j.Mode = Pull, "photo", Mirror
	if err := e.m.Save("", j); err != nil {
		t.Fatal(err)
	}
	got := e.runJob(t, "photos")
	if got.Last.OK || !strings.Contains(got.Last.Error, "이미 다른 파일") || read(filepath.Join(e.pool, "data/사진/mine.jpg")) != "mine" {
		t.Fatalf("%+v", got.Last)
	}
	if len(e.mounts) != 0 {
		t.Error("mounted before refusing")
	}
}
