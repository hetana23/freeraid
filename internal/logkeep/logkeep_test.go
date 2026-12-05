package logkeep

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/auth"
	"github.com/freeraid/freeraid/internal/sysexec"
)

func TestKeeper(t *testing.T) {
	dir := t.TempDir()
	out := `{"__CURSOR":"c1","__REALTIME_TIMESTAMP":"1796396976322000","PRIORITY":"4","SYSLOG_IDENTIFIER":"kernel","MESSAGE":"slow disk"}
{"__CURSOR":"c2","__REALTIME_TIMESTAMP":"1796396977322000","PRIORITY":"6","SYSLOG_IDENTIFIER":"sshd-session","MESSAGE":"Accepted publickey for root from 192.168.0.5 port 5 ssh2: ED25519"}
{"__CURSOR":"c3","__REALTIME_TIMESTAMP":"1796396978322000","PRIORITY":"6","SYSLOG_IDENTIFIER":"sshd-session","MESSAGE":"Failed password for invalid user a b from 192.168.0.6 port 5 ssh2"}
`
	var after string
	k := &Keeper{Path: filepath.Join(dir, "system", "system.log"), RunFile: filepath.Join(dir, "cursor"), Logins: auth.NewLogins(""),
		Run: func(_ context.Context, _ string, args ...string) (sysexec.Result, error) {
			after = strings.Join(args, " ")
			return sysexec.Result{Output: []byte(out)}, nil
		}}
	ctx := context.Background()
	k.Read(ctx)
	l := k.Logins.List()
	if len(l) != 2 || l[0].OK || l[0].Address != "192.168.0.6" || !l[1].OK || l[1].Address != "192.168.0.5" {
		t.Errorf("sign-ins: %+v", l)
	}
	k.Save(true) // the array is not up: nothing may be lost or written
	if _, err := os.Stat(filepath.Dir(k.Path)); err == nil || !strings.Contains(k.Tail(10), "slow disk") {
		t.Error("without the array the lines must wait in memory")
	}
	_ = os.Mkdir(filepath.Dir(k.Path), 0o755)
	k.saved = k.saved.AddDate(3000, 0, 0)
	k.Save(false)
	if _, err := os.Stat(k.Path); err == nil {
		t.Error("a mere warning must not wake the disks")
	}
	out = `{"__CURSOR":"c4","__REALTIME_TIMESTAMP":"1796396979322000","PRIORITY":"3","SYSLOG_IDENTIFIER":"kernel","MESSAGE":[73,47,79]}`
	k.Read(ctx)
	if !strings.Contains(after, "--after-cursor=c3") {
		t.Errorf("read again: %s", after)
	}
	k.Save(false)
	b, _ := os.ReadFile(k.Path)
	if s := string(b); !strings.Contains(s, "경고 kernel: slow disk") || !strings.Contains(s, "오류 kernel: I/O") || strings.Contains(s, "Accepted") {
		t.Errorf("saved: %s", s)
	}
}
