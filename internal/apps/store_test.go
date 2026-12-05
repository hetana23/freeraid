package apps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
)

func TestFormOf(t *testing.T) {
	f, _ := ReadForm("web", "services:\n  web:\n    image: \"nginx\"\n    environment:\n      - \"A=1\"\n    ports:\n      - \"8081:80\"\n    restart: unless-stopped\n")
	if len(f) != 1 || f[0].Image != "nginx" || f[0].Ports[0] != "8081:80" || f[0].Env[0] != "A=1" {
		t.Fatalf("form = %+v", f)
	}
	// A VPN in front: the app's own service first, whatever the file's order.
	two := "services:\n  vpn:\n    image: gluetun\n    ports:\n      - \"8080:8080\"\n    restart: unless-stopped\n  qb:\n    image: qb\n    network_mode: \"service:vpn\"\n    depends_on:\n      - vpn\n    restart: unless-stopped\n"
	if f, err := ReadForm("qb", two); err != nil || len(f) != 2 || f[0].Name != "qb" || f[0].Network != "service:vpn" || f[1].Ports[0] != "8080:8080" {
		t.Fatalf("two: %+v %v", f, err)
	}
	for why, text := range map[string]string{
		"other service name": "services:\n  db:\n    image: x\n    restart: unless-stopped\n",
		"unknown key":        "services:\n  web:\n    image: x\n    command: run\n    restart: unless-stopped\n",
		"comment":            "# mine\nservices:\n  web:\n    image: x\n    restart: unless-stopped\n",
		"other one restarts": "services:\n  web:\n    image: x\n    restart: unless-stopped\n  db:\n    image: y\n",
		"through nothing":    "services:\n  web:\n    image: x\n    network_mode: service:vpn\n    restart: unless-stopped\n",
		"ports when through": "services:\n  web:\n    image: x\n    network_mode: service:db\n    ports: [\"1:1\"]\n    restart: unless-stopped\n  db:\n    image: y\n    restart: unless-stopped\n",
		"named volumes":      "services:\n  web:\n    image: x\n    restart: unless-stopped\nvolumes:\n  a:\n",
	} {
		if f, err := ReadForm("web", text); f != nil || err == nil {
			t.Errorf("%s: would lose something in the form", why)
		}
	}
}

func TestSubFoldersStayInside(t *testing.T) {
	old := UserRoot
	defer func() { UserRoot = old }()
	UserRoot = filepath.Join(t.TempDir(), "user")
	os.MkdirAll(filepath.Join(UserRoot, "media", "movies"), 0o755)
	os.MkdirAll(filepath.Join(UserRoot, ".hidden"), 0o755)
	os.Symlink("/etc", filepath.Join(UserRoot, "out"))
	if l, err := SubFolders(""); err != nil || !slices.Equal(l, []string{"media"}) {
		t.Errorf("shares: %v %v", l, err)
	}
	if l, err := SubFolders("media"); err != nil || !slices.Equal(l, []string{"movies"}) {
		t.Errorf("media: %v %v", l, err)
	}
	for _, d := range []string{"..", "../..", "/etc", "out", "media/../../.."} {
		if l, err := SubFolders(d); err == nil {
			t.Errorf("%s: left the shares: %v", d, l)
		}
	}
}

func TestDockerOff(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.SetConfig(config.AppsConfig{}, filepath.Join(t.TempDir(), "freeraid.yaml"))
	e.m.Create(ctx, Input{Name: "a", Compose: whoami}, false)
	e.m.mu.Lock()
	e.m.cfg.Disabled = true
	e.m.mu.Unlock()
	e.m.Stop(ctx)
	e.calls = nil
	if err := e.m.Start(ctx); err != nil || len(e.calls) != 0 {
		t.Errorf("off: nothing may start: %v %v", err, e.calls)
	}
	e.m.SetRunning(ctx, "a", true)
	if l, _ := e.m.List(ctx); !strings.Contains(l[0].Error, "꺼져") {
		t.Errorf("app error: %q", l[0].Error)
	}
	if len(e.m.Exposed()) != 0 {
		t.Error("nothing is reachable while Docker is off")
	}
}

func TestPruneWaitsForOperations(t *testing.T) {
	e := newEnv(t)
	e.eng.up = true
	e.m.begin("a", "update")
	var r *RefusedError
	if err := e.m.Prune(context.Background()); !errors.As(err, &r) || e.eng.pruned {
		t.Errorf("an update needs the old image: %v", err)
	}
	e.m.end("a", nil)
	if err := e.m.Prune(context.Background()); err != nil || !e.eng.pruned {
		t.Errorf("prune: %v", err)
	}
}

func TestStoreKeepsTheOldList(t *testing.T) {
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !up {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"data":{"repositories":{"linuxserver":[{"name":"a","config":{"ports":[]}},{"name":"old","deprecated":true}]}}}`))
	}))
	defer srv.Close()
	old := StoreURL
	defer func() { StoreURL = old; store.apps = nil }()
	StoreURL = srv.URL
	l, err := Store(context.Background())
	if err != nil || len(l) != 1 || string(l[0].Config) != `{"ports":[]}` {
		t.Fatalf("%+v %v", l, err)
	}
	up, store.at = false, store.at.AddDate(0, 0, -2)
	if l, err := Store(context.Background()); err != nil || len(l) != 1 {
		t.Errorf("no internet: %v %v", l, err)
	}
}
