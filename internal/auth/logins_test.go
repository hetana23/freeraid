package auth

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoginsJoinWrongTriesAndTellOnce(t *testing.T) {
	told := 0
	path := filepath.Join(t.TempDir(), "logins.json")
	l := NewLogins(path)
	l.OnRepeated = func(x Login) { told++ }
	now := time.Now()
	for i := range 7 {
		l.Add(Login{Time: now.Add(time.Duration(i) * time.Second), Address: "10.0.0.9", Via: "web"})
	}
	l.Add(Login{Time: now, Address: "10.0.0.1", Via: "web", OK: true})
	l.Save()
	got := NewLogins(path).List()
	if told != 1 || len(got) != 2 || !got[0].OK || got[1].Count != 7 {
		t.Errorf("told %d, %+v", told, got)
	}
}
