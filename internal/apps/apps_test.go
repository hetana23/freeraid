package apps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/sysexec"
)

type fakeEngine struct {
	up         bool
	containers []Container
}

func (f *fakeEngine) Ping(context.Context) error {
	if !f.up {
		return errors.New("no socket")
	}
	return nil
}

func (f *fakeEngine) Containers(context.Context) ([]Container, error) { return f.containers, nil }

type env struct {
	m     *Manager
	eng   *fakeEngine
	calls []string
	paths Paths
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{eng: &fakeEngine{}}
	e.paths = Paths{DataRoot: filepath.Join(root, "mnt/cache/system/docker"), AppData: filepath.Join(root, "mnt/cache/appdata")}
	m := New(filepath.Join(root, "boot/config/apps"), true, func() (Paths, error) { return e.paths, nil }, e.eng)
	m.DaemonJSON = filepath.Join(root, "etc/docker/daemon.json")
	m.EnvDir = filepath.Join(root, "run/apps")
	m.Async = func(f func()) { f() }
	m.Run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		e.calls = append(e.calls, name+" "+strings.Join(args, " "))
		if name == "systemctl" && (args[0] == "start" || args[0] == "restart") {
			e.eng.up = true
		}
		if name == "systemctl" && args[0] == "stop" {
			e.eng.up = false
		}
		return sysexec.Result{}, nil
	}
	e.m = m
	return e
}

const whoami = `services:
  web:
    image: traefik/whoami
    ports:
      - "8081:80"
    volumes:
      - ./data:/data
      - /mnt/user/media:/media:ro
`

func (e *env) joined() string { return strings.Join(e.calls, "\n") }

func TestCreateStartsEngineAndApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.m.Create(ctx, Input{Name: "whoami", Compose: whoami, Env: "FOO=1\n"}, false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(e.m.Dir, "whoami/compose.yaml")); err != nil || string(b) != whoami {
		t.Errorf("compose.yaml not saved: %v", err)
	}
	var dj map[string]any
	b, _ := os.ReadFile(e.m.DaemonJSON)
	if json.Unmarshal(b, &dj) != nil || dj["data-root"] != e.paths.DataRoot || dj["live-restore"] != nil {
		t.Errorf("daemon.json: %s", b)
	}
	all := e.joined()
	if !strings.Contains(all, "systemctl start docker.service") {
		t.Errorf("engine not started:\n%s", all)
	}
	// Project directory = appdata (relative paths never land on the USB);
	// the generated env first, the user's .env after it.
	want := "docker-compose -p whoami --project-directory " + filepath.Join(e.paths.AppData, "whoami") +
		" -f " + filepath.Join(e.m.Dir, "whoami/compose.yaml") + " --env-file " + filepath.Join(e.m.EnvDir, "whoami.env") +
		" --env-file " + filepath.Join(e.m.Dir, "whoami/.env") + " up -d --remove-orphans"
	if !slices.Contains(e.calls, want) {
		t.Errorf("compose up missing, want\n%s\ngot\n%s", want, all)
	}
	gen, _ := os.ReadFile(filepath.Join(e.m.EnvDir, "whoami.env"))
	if !strings.Contains(string(gen), "APPDATA="+filepath.Join(e.paths.AppData, "whoami")) || !strings.Contains(string(gen), "PUID=65534") {
		t.Errorf("generated env: %s", gen)
	}
	if fi, err := os.Stat(filepath.Join(e.paths.AppData, "whoami")); err != nil || fi.Mode().Perm() != 0o775 {
		t.Errorf("appdata folder: %v", err)
	}
}

func TestListFromContainers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Create(ctx, Input{Name: "whoami", Compose: whoami}, false)
	c := Container{Image: "traefik/whoami", State: "running", Labels: map[string]string{"com.docker.compose.project": "whoami", "com.docker.compose.service": "web"}}
	c.Ports = append(c.Ports, struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	}{80, 8081, "tcp"})
	e.eng.containers = []Container{c}
	l, err := e.m.List(ctx)
	if err != nil || len(l) != 1 {
		t.Fatalf("list: %v %+v", err, l)
	}
	if a := l[0]; a.State != "running" || a.WebPort != 8081 || a.Image != "traefik/whoami" || a.Services != 1 {
		t.Errorf("app = %+v", a)
	}
	// Engine down: the app is listed as stopped, image from compose.yaml.
	e.eng.up = false
	l, _ = e.m.List(ctx)
	if l[0].State != "stopped" || l[0].Image != "traefik/whoami" {
		t.Errorf("app = %+v", l[0])
	}
}

func TestCheck(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Create(ctx, Input{Name: "whoami", Compose: whoami}, false)
	cases := map[string]struct {
		compose string
		errs    []string
		warns   []string
	}{
		"reserved port":   {"services:\n  a:\n    image: x\n    ports: [\"445:445\"]\n", []string{"SMB"}, nil},
		"other app port":  {"services:\n  a:\n    image: x\n    ports: [\"127.0.0.1:8081:80/tcp\"]\n", []string{"whoami"}, nil},
		"long form port":  {"services:\n  a:\n    image: x\n    ports: [{target: 80, published: 443}]\n", []string{"관리 화면"}, nil},
		"build":           {"services:\n  a:\n    build: .\n", []string{"build"}, nil},
		"no services":     {"version: '3'\n", []string{"services"}, nil},
		"bad yaml":        {"services: [\n", []string{"YAML"}, nil},
		"privileged":      {"services:\n  a:\n    image: x\n    privileged: true\n", nil, []string{"privileged"}},
		"docker socket":   {"services:\n  a:\n    image: x\n    volumes: [\"/var/run/docker.sock:/var/run/docker.sock\"]\n", nil, []string{"Docker 소켓"}},
		"host path":       {"services:\n  a:\n    image: x\n    volumes: [{type: bind, source: /etc, target: /h}]\n", nil, []string{"/etc"}},
		"host network":    {"services:\n  a:\n    image: x\n    network_mode: host\n", nil, []string{"host"}},
		"fine":            {"services:\n  a:\n    image: x\n    ports: [\"8090:80\", 9000]\n    volumes: [\"./cfg:/cfg\", \"data:/data\", \"/mnt/cache/appdata/a:/x\"]\n", nil, nil},
		"dup in one file": {"services:\n  a:\n    image: x\n    ports: [\"8090:80\"]\n  b:\n    image: y\n    ports: [\"8090:81\"]\n", []string{"같이"}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r, err := e.m.Check(ctx, Input{Name: "new", Compose: tc.compose}, false)
			if err != nil {
				t.Fatal(err)
			}
			if !matches(r.Errors, tc.errs) || !matches(r.Warnings, tc.warns) {
				t.Errorf("errors %q warnings %q, want %q / %q", r.Errors, r.Warnings, tc.errs, tc.warns)
			}
		})
	}
	if _, err := e.m.Check(ctx, Input{Name: "Bad Name", Compose: whoami}, false); err == nil {
		t.Error("bad name must be refused")
	}
	if _, err := e.m.Check(ctx, Input{Name: "whoami", Compose: whoami}, false); err == nil {
		t.Error("an existing app must be refused")
	}
}

func matches(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			return false
		}
	}
	return true
}

func TestWarningsNeedAcknowledgement(t *testing.T) {
	e := newEnv(t)
	in := Input{Name: "p", Compose: "services:\n  a:\n    image: x\n    privileged: true\n"}
	var r *RefusedError
	if err := e.m.Create(context.Background(), in, false); !errors.As(err, &r) {
		t.Fatalf("err = %v", err)
	}
	if e.m.exists("p") {
		t.Error("nothing may be saved before the acknowledgement")
	}
	if err := e.m.Create(context.Background(), in, true); err != nil {
		t.Fatal(err)
	}
}

func TestStartStopFollowArray(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// No apps: the engine stays off.
	if err := e.m.Start(ctx); err != nil || len(e.calls) != 0 {
		t.Fatalf("no apps must not start the engine: %v %v", err, e.calls)
	}
	e.m.Create(ctx, Input{Name: "a", Compose: whoami}, false)
	e.m.Create(ctx, Input{Name: "b", Compose: strings.ReplaceAll(whoami, "8081", "8082")}, false)
	e.m.SetRunning(ctx, "b", false) // user stopped b
	e.calls = nil
	if err := e.m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	all := e.joined()
	if !strings.Contains(all, "-p a ") || !strings.HasSuffix(e.calls[0], " stop") ||
		e.calls[len(e.calls)-1] != "systemctl stop docker.socket docker.service containerd.service" {
		t.Errorf("stop:\n%s", all)
	}
	e.calls = nil
	if err := e.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	all = e.joined()
	if !strings.Contains(all, "-p a ") || strings.Contains(all, "-p b ") {
		t.Errorf("start must skip the app the user stopped:\n%s", all)
	}
}

func TestStorageNotReady(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Create(ctx, Input{Name: "a", Compose: whoami}, false)
	e.m.Stop(ctx)
	e.m.Locate = func() (Paths, error) { return Paths{}, errors.New("캐시가 연결되지 않았습니다") }
	e.calls = nil
	if err := e.m.Start(ctx); err == nil || !strings.Contains(e.m.Problem(), "캐시") {
		t.Errorf("err %v problem %q", err, e.m.Problem())
	}
	if strings.Contains(e.joined(), "systemctl start") {
		t.Error("the engine must not start without its storage")
	}
}

func TestDeleteKeepsDataByDefaultAndStopsIdleEngine(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Create(ctx, Input{Name: "a", Compose: whoami}, false)
	keep := filepath.Join(e.paths.AppData, "a", "db.sqlite")
	os.WriteFile(keep, []byte("x"), 0o644)
	if err := e.m.Delete(ctx, "a", false); err != nil {
		t.Fatal(err)
	}
	if e.m.exists("a") {
		t.Error("app files must be gone from the USB")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("appdata must stay unless asked")
	}
	all := e.joined()
	if !strings.Contains(all, " down --remove-orphans") || !strings.HasSuffix(all, "systemctl stop docker.socket docker.service containerd.service") {
		t.Errorf("calls:\n%s", all)
	}
	e.m.Create(ctx, Input{Name: "b", Compose: whoami}, false)
	os.WriteFile(filepath.Join(e.paths.AppData, "b", "x"), nil, 0o644)
	e.m.Delete(ctx, "b", true)
	if _, err := os.Stat(filepath.Join(e.paths.AppData, "b")); !os.IsNotExist(err) {
		t.Error("removeData must delete the app's folder")
	}
}

func TestNotWritable(t *testing.T) {
	e := newEnv(t)
	e.m.Writable = false
	var r *RefusedError
	if err := e.m.Create(context.Background(), Input{Name: "a", Compose: whoami}, false); !errors.As(err, &r) {
		t.Errorf("err = %v", err)
	}
}

func TestLogsStripEscapes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.Create(ctx, Input{Name: "a", Compose: whoami}, false)
	e.m.Run = func(context.Context, string, ...string) (sysexec.Result, error) {
		return sysexec.Result{Output: []byte("\x1b[2Kweb-1  | started\n")}, nil
	}
	if got, err := e.m.Logs(ctx, "a", 10); err != nil || got != "web-1  | started\n" {
		t.Errorf("logs %q %v", got, err)
	}
}
