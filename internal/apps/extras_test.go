package apps

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Unraid's per-app extras: start order and delay, pause, health, the web
// page's address, CPU and memory limits.
func TestAppExtras(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	db := "services:\n  db:\n    image: postgres\n    restart: unless-stopped\n"
	web := `services:
  web:
    image: traefik/whoami
    cpuset: "0-1"
    mem_limit: "512m"
    ports:
      - "8081:80"
    restart: unless-stopped
x-openraid:
  webui: "http://[IP]:[PORT:80]/admin"
  after: ["zdb"]
  delay: 0
`
	// zdb first: aweb names it in x-openraid.after, which must exist (a map
	// here made the order random and the test flaky).
	for _, in := range []Input{{Name: "zdb", Compose: db}, {Name: "aweb", Compose: web}} {
		if err := e.m.Create(ctx, in, true); err != nil {
			t.Fatal(in.Name, err)
		}
	}
	// zdb before aweb, though the names say otherwise.
	if got := e.m.startOrder([]string{"aweb", "zdb"}); strings.Join(got, " ") != "zdb aweb" {
		t.Errorf("order: %v", got)
	}
	// The form reads all of it back.
	forms, err := ReadForm("web", web)
	if err != nil || forms[0].Cpuset != "0-1" || forms[0].MemLimit != "512m" || forms[0].WebUI != "http://[IP]:[PORT:80]/admin" || forms[0].After[0] != "zdb" {
		t.Fatalf("form: %+v %v", forms, err)
	}
	// A wrong web address or delay is refused.
	for _, bad := range []string{strings.Replace(web, "[IP]", "nas", 1), strings.Replace(web, "delay: 0", "delay: 9999", 1)} {
		if r := analyze(bad); len(r.Errors) == 0 {
			t.Errorf("accepted:\n%s", bad)
		}
	}
	// The list: the web page at the published port with the path, paused,
	// health.
	e.eng.up = true
	c := Container{ID: "w", Names: []string{"/aweb-web-1"}, State: "paused", Status: "Up 2 minutes (Paused)",
		Labels: map[string]string{"com.docker.compose.project": "aweb", "com.docker.compose.service": "web"}}
	c.Ports = append(c.Ports, struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	}{80, 8081, "tcp"})
	d := Container{ID: "d", Names: []string{"/zdb-db-1"}, State: "running", Status: "Up 2 minutes (unhealthy)",
		Labels: map[string]string{"com.docker.compose.project": "zdb", "com.docker.compose.service": "db"}}
	e.eng.containers = []Container{c, d}
	list, _ := e.m.List(ctx)
	for _, a := range list {
		switch a.Name {
		case "aweb":
			if a.WebPort != 8081 || a.WebPath != "/admin" || a.State != "paused" {
				t.Errorf("aweb: %+v", a)
			}
		case "zdb":
			if a.Health != "unhealthy" || a.State != "running" {
				t.Errorf("zdb: %+v", a)
			}
		}
	}
	e.calls = nil
	if err := e.m.SetPaused(ctx, "aweb", false); err != nil || !strings.Contains(e.joined(), " unpause") {
		t.Errorf("resume: %v %v", err, e.calls)
	}
	if err := e.m.SetPaused(ctx, "nope", true); err != ErrNotFound {
		t.Errorf("missing app: %v", err)
	}
}

// Relative bind folders are made before compose, owned like shared files,
// so apps running as an ordinary user can write there.
func TestBindFoldersMadeForTheApp(t *testing.T) {
	e := newEnv(t)
	var owned []string
	e.m.Chown = func(p string) error { owned = append(owned, filepath.Base(p)); return nil }
	ad := filepath.Join(e.paths.AppData, "qb")
	os.MkdirAll(filepath.Join(ad, "config"), 0o700) // already there: left alone
	compose := `services:
  qb:
    image: qbittorrent
    volumes:
      - ./config:/config
      - ./work/incomplete:/incomplete
      - ./app.conf:/app.conf
      - ../escape:/x
      - cache:/cache
      - /mnt/user/data/downloads:/downloads
`
	if err := e.m.Create(context.Background(), Input{Name: "qb", Compose: compose}, true); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"work", "work/incomplete"} {
		if fi, err := os.Stat(filepath.Join(ad, d)); err != nil || fi.Mode().Perm() != 0o775 {
			t.Errorf("%s: %v", d, err)
		}
	}
	if fi, _ := os.Stat(filepath.Join(ad, "config")); fi.Mode().Perm() != 0o700 {
		t.Error("an existing folder changed")
	}
	for _, p := range []string{"app.conf", "../escape", "cache"} {
		if _, err := os.Stat(filepath.Join(ad, p)); err == nil {
			t.Errorf("%s made", p)
		}
	}
	if strings.Join(owned, ",") != "work,incomplete" {
		t.Errorf("owned %v", owned)
	}
}

// Apps made before the rename keep x-freeraid in their compose file: its
// ports, web page and start order still count, in the form too.
func TestLegacyComposeExtension(t *testing.T) {
	text := `services:
  web:
    image: x
    network_mode: host
    restart: unless-stopped
x-freeraid:
  ports: [8030]
  webui: http://[IP]:[PORT:8030]/
  delay: 5
`
	r := analyze(text)
	if r.WebUI != "http://[IP]:[PORT:8030]/" || r.Delay != 5 || len(r.Errors) != 0 {
		t.Errorf("report %+v", r)
	}
	forms, err := ReadForm("", text)
	if err != nil || forms[0].Delay != 5 || strings.Join(forms[0].HostPorts, ",") != "8030" {
		t.Fatalf("form %+v %v", forms, err)
	}
}
