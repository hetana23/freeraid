package sysconf

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/sysexec"
)

func newManager(t *testing.T) (*Manager, *[]string, *string, *int) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"etc", "usr/share/zoneinfo/Asia"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	// Real zone data from the build host so LoadLocationFromTZData works.
	for _, tz := range []string{"UTC", "Asia/Seoul"} {
		b, err := os.ReadFile("/usr/share/zoneinfo/" + tz)
		if err != nil {
			t.Skip("no zoneinfo on this machine")
		}
		os.WriteFile(filepath.Join(root, "usr/share/zoneinfo", tz), b, 0o644)
	}
	cfgPath := filepath.Join(root, "freeraid.yaml")
	if err := config.Save(cfgPath, config.Default()); err != nil {
		t.Fatal(err)
	}
	m := New(config.Default(), cfgPath, true)
	m.Root = root
	var calls []string
	m.Run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return sysexec.Result{Output: []byte("yes\n")}, nil
	}
	host := ""
	m.SetHost = func(n string) error { host = n; return nil }
	restarts := 0
	m.OnTimezone = func() { restarts++ }
	t.Cleanup(func() { time.Local = time.UTC })
	return m, &calls, &host, &restarts
}

func TestApplyDefaults(t *testing.T) {
	m, calls, host, _ := newManager(t)
	if err := m.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if *host != "freeraid" || time.Local.String() != "UTC" {
		t.Errorf("host=%q loc=%s", *host, time.Local)
	}
	if l, _ := os.Readlink(filepath.Join(m.Root, "etc/localtime")); l != "/usr/share/zoneinfo/UTC" {
		t.Errorf("localtime -> %q", l)
	}
	if (*calls)[len(*calls)-1] != "systemctl restart systemd-timesyncd.service" {
		t.Errorf("calls %v", *calls)
	}
}

func TestSet(t *testing.T) {
	m, calls, host, restarts := newManager(t)
	ctx := context.Background()
	renamed := ""
	m.OnHostname = func(_ context.Context, n string) { renamed = n }
	var r *RefusedError
	for _, bad := range []Settings{{Hostname: "-bad"}, {Hostname: "has space"}, {Timezone: "Mars/Olympus"}, {Timezone: "../etc/passwd"}, {NTPServers: []string{"a b"}}} {
		if err := m.Set(ctx, bad); !errors.As(err, &r) {
			t.Errorf("%+v accepted: %v", bad, err)
		}
	}
	if err := m.Set(ctx, Settings{Hostname: "MyNAS", Timezone: "Asia/Seoul", NTPServers: []string{"time.example.kr"}}); err != nil {
		t.Fatal(err)
	}
	if *host != "mynas" || renamed != "mynas" || time.Local.String() != "Asia/Seoul" || *restarts != 1 {
		t.Errorf("host=%q renamed=%q loc=%s restarts=%d", *host, renamed, time.Local, *restarts)
	}
	conf, _ := os.ReadFile(filepath.Join(m.Root, "etc/systemd/timesyncd.conf.d/freeraid.conf"))
	if !strings.Contains(string(conf), "NTP=time.example.kr") {
		t.Errorf("timesyncd drop-in: %q", conf)
	}
	saved, _ := config.Load(m.ConfigPath, false)
	if saved.System.Hostname != "mynas" || saved.System.Timezone != "Asia/Seoul" {
		t.Errorf("saved %+v", saved.System)
	}
	st := m.Status(ctx)
	if !st.NTPSynced || st.Hostname != "mynas" {
		t.Errorf("status %+v (calls %v)", st, *calls)
	}
	// Same time zone again: no restart.
	if err := m.Set(ctx, Settings{Hostname: "mynas", Timezone: "Asia/Seoul", NTPServers: []string{"time.example.kr"}}); err != nil || *restarts != 1 {
		t.Errorf("unchanged zone must not restart: %v %d", err, *restarts)
	}
}
