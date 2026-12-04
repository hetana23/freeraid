package snapraid

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// Damage must be reported whether rsync sees it or the kernel hides it, and
// what could be read is kept under another name.
func TestCopyReportsDamagedFiles(t *testing.T) {
	for _, hidden := range []bool{true, false} {
		e := copyEnv(t, "btrfs")
		const src, dest = "/mnt/import/x", "/mnt/user/y"
		write := func(p string) {
			p = e.b.root + p
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("film"), 0o644); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, time.Unix(1e9, 0), time.Unix(1e9, 0))
		}
		write(src + "/video/영화 2.mkv")
		copied := false
		e.b.run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
			out := ""
			switch s := name + " " + strings.Join(args, " "); {
			case strings.HasPrefix(s, "btrfs device stats"):
				out = "[/dev/dm-0].read_io_errs    0\n[/dev/dm-0].corruption_errs  4\n"
				if copied {
					out = strings.Replace(out, "4", "5", 1)
				}
			case name == "journalctl" && hidden:
				out = "BTRFS warning (device dm-0 state E): csum failed root 257 ino 258 off 8388608 csum 0x1 expected csum 0x2 mirror 1\n"
			case strings.Contains(s, "subvolid-resolve 257 "+src):
				out = "video\n"
			case strings.Contains(s, "inode-resolve 258 "+src+"/video"):
				out = src + "/video/영화 2.mkv\n"
			}
			return sysexec.Result{Output: []byte(out)}, nil
		}
		e.b.lineRun = func(_ context.Context, line func(string), _ string, args ...string) (sysexec.Result, error) {
			if args[0] == "--dry-run" {
				if _, err := os.Stat(e.b.root + dest + "/video/영화 2.mkv"); err != nil {
					line("missing video/영화 2.mkv")
				}
				return sysexec.Result{}, nil
			}
			copied = true
			if hidden {
				write(dest + "/video/영화 2.mkv")
				return sysexec.Result{}, nil
			}
			write(dest + "/video/" + partialDir + "/영화 2.mkv")
			line(`rsync: [sender] read errors mapping "` + src + `/video/영화 2.mkv": Input/output error (5)`)
			return sysexec.Result{ExitCode: 23}, nil
		}
		err := e.b.rsyncInto(context.Background(), nil, src, dest, nil, func(storage.Progress) {})
		if err == nil || !strings.Contains(err.Error(), "손상된 파일 1개") || !strings.Contains(err.Error(), "video/영화 2.mkv") {
			t.Errorf("hidden %v: %v", hidden, err)
		}
		if _, err := os.Stat(e.b.root + dest + "/video/영화 2.손상.mkv"); err != nil {
			t.Errorf("hidden %v: %v", hidden, err)
		}
	}
}

func TestClearTempOnlyRemovesUnfinishedCopies(t *testing.T) {
	b := &Backend{root: t.TempDir()}
	for p, mode := range map[string]os.FileMode{
		"/s/v/film.mkv": 0o644, "/s/v/.mine.txt.abcdef": 0o600, "/s/v/mine.txt": 0o644,
		"/d/v/.film.mkv.Ab12Cd": 0o600, "/d/v/.mine.txt.abcdef": 0o600, "/d/v/.film.mkv.backup": 0o664, "/d/v/.other.Ab12Cd": 0o600,
	} {
		_ = os.MkdirAll(filepath.Dir(b.root+p), 0o755)
		if err := os.WriteFile(b.root+p, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	b.clearTemp("/s", "/d")
	left, _ := filepath.Glob(b.root + "/d/v/.*")
	if len(left) != 3 || strings.Contains(strings.Join(left, " "), "film.mkv.Ab12Cd") {
		t.Errorf("left: %q", left)
	}
}
