package scripts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newManager(t *testing.T) *Manager {
	root := t.TempDir()
	m := New(filepath.Join(root, "scripts"), true)
	m.LogDir = filepath.Join(root, "run")
	return m
}

func wait(t *testing.T, m *Manager, name string) Script {
	t.Helper()
	for i := 0; i < 200; i++ {
		if s, _ := m.Get(name); !s.Running && s.LastExit != nil {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s did not end", name)
	return Script{}
}

func TestScripts(t *testing.T) {
	m := newManager(t)
	changes := 0
	m.OnChange = func() { changes++ }
	if err := m.Save("", Script{Name: "hello", Description: "인사", Schedule: "0 3 * * *", Text: "echo hi $OPENRAID_TRIGGER\r\nexit 3"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Script{
		{Name: "Bad Name", Text: "true"},
		{Name: "x", Schedule: "every day", Text: "true"},
		{Name: "y", Text: "  "},
		{Name: "hello", Text: "true"}, // taken
	} {
		if err := m.Save("", bad); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
	if got := m.Scheduled(); got["hello"] != "0 3 * * *" || changes != 1 {
		t.Errorf("scheduled %v, %d changes", got, changes)
	}
	if err := m.Run("hello", "사용자"); err != nil {
		t.Fatal(err)
	}
	s := wait(t, m, "hello")
	if *s.LastExit != 3 || s.LastBy != "사용자" || !strings.Contains(s.Text, "exit 3\n") || strings.Contains(s.Text, "\r") {
		t.Errorf("run: %+v", s)
	}
	if log, _ := m.Log("hello"); log != "hi 사용자\n" {
		t.Errorf("log %q", log)
	}
	// Stop ends it and what it started.
	if err := m.Save("hello", Script{Name: "slow", Schedule: "off", Text: "sleep 30 & sleep 30"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("hello"); err != ErrNotFound {
		t.Error("rename kept the old name")
	}
	m.Run("slow", "사용자")
	if err := m.Run("slow", "사용자"); err == nil {
		t.Error("started twice")
	}
	start := time.Now()
	if err := m.Stop("slow"); err != nil || time.Since(start) > 3*time.Second {
		t.Errorf("stop: %v after %v", err, time.Since(start))
	}
	if s := wait(t, m, "slow"); *s.LastExit != -1 {
		t.Errorf("stopped exit %d", *s.LastExit)
	}
	// Array events: start ones in the background, stop ones waited for.
	m.Save("", Script{Name: "before-stop", Schedule: ArrayStop, Text: "sleep 0.2; echo done"})
	m.Save("", Script{Name: "after-start", Schedule: ArrayStart, Text: "echo up"})
	m.OnArray(context.Background(), ArrayStop)
	if log, _ := m.Log("before-stop"); log != "done\n" {
		t.Errorf("array stop script not waited for: %q", log)
	}
	if s, _ := m.Get("after-start"); s.LastStart != "" {
		t.Error("start script ran at stop")
	}
	oldWait := StopWait // a package setting: put back for the next run (-count)
	t.Cleanup(func() { StopWait = oldWait })
	StopWait = 100 * time.Millisecond
	m.Save("before-stop", Script{Name: "before-stop", Schedule: ArrayStop, Text: "sleep 30"})
	m.OnArray(context.Background(), ArrayStop)
	if s := wait(t, m, "before-stop"); *s.LastExit != -1 {
		t.Error("slow stop script not stopped")
	}
	if err := m.Delete("after-start"); err != nil || len(m.Names()) != 2 {
		t.Errorf("delete: %v %v", err, m.Names())
	}
	// Read-only USB.
	m.Writable = false
	if err := m.Save("", Script{Name: "z", Text: "true"}); err == nil {
		t.Error("saved on a read-only USB")
	}
	if _, err := os.Stat(filepath.Join(m.Dir, "slow", "script")); err != nil {
		t.Error(err)
	}
}

func TestOutputCap(t *testing.T) {
	m := newManager(t)
	m.Save("", Script{Name: "loud", Text: "head -c 3000000 /dev/zero | tr '\\0' x"})
	m.Run("loud", "사용자")
	wait(t, m, "loud")
	log, _ := m.Log("loud")
	if len(log) > logCap+200 || !strings.Contains(log, "버렸습니다") {
		t.Errorf("log of %d bytes", len(log))
	}
}
