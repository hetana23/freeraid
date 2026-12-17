package apps

import (
	"context"
	"strings"
	"testing"

	"github.com/openraid/openraid/internal/config"
)

const lanApp = `services:
  home:
    image: "ghcr.io/home-assistant/home-assistant:stable"
    networks:
      lan:
        ipv4_address: "192.168.0.241"
    restart: unless-stopped
networks:
  lan:
    external: true
x-openraid:
  ports: ["8123"]
`

const sharedApp = `services:
  proxy:
    image: "jc21/nginx-proxy-manager"
    networks:
      - "default"
      - "openraid"
    ports:
      - "8181:81"
    restart: unless-stopped
networks:
  openraid:
    external: true
`

func TestLANNetwork(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Not set up: refused with what to do.
	r, _ := e.m.Check(ctx, Input{Name: "home", Compose: lanApp}, false)
	if len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "Docker 설정") {
		t.Fatalf("LAN off: %v", r.Errors)
	}
	lan := &config.AppsLAN{Parent: "eno1", Subnet: "192.168.0.0/24", Gateway: "192.168.0.1", Range: "192.168.0.240/28"}
	e.m.cfg.LAN = lan
	r, _ = e.m.Check(ctx, Input{Name: "home", Compose: lanApp}, false)
	if len(r.Errors) > 0 || len(r.Warnings) == 0 || len(r.Ports) > 0 {
		t.Fatalf("LAN app: %+v", r)
	}
	if err := e.m.Create(ctx, Input{Name: "home", Compose: lanApp}, true); err != nil {
		t.Fatal(err)
	}
	// The networks exist after the engine started: shared bridge and macvlan.
	var drivers []string
	for _, n := range e.eng.networks {
		drivers = append(drivers, n.Name+"="+n.Driver)
	}
	if got := strings.Join(drivers, " "); got != "openraid=bridge lan=macvlan" || e.eng.networks[1].Options["parent"] != "eno1" ||
		e.eng.networks[1].IPAM.Config[0].IPRange != "192.168.0.240/28" {
		t.Errorf("networks: %s %+v", got, e.eng.networks)
	}
	// The same address for another app, or one outside the range: refused.
	r, _ = e.m.Check(ctx, Input{Name: "other", Compose: lanApp}, false)
	if len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "home") {
		t.Errorf("taken address: %v", r.Errors)
	}
	r, _ = e.m.Check(ctx, Input{Name: "other", Compose: strings.Replace(lanApp, ".241", ".20", 1)}, false)
	if len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "범위") {
		t.Errorf("outside the range: %v", r.Errors)
	}
	if got := e.m.LANTaken(); len(got) != 1 || got[0] != "192.168.0.241" {
		t.Errorf("taken: %v", got)
	}
	// Ports mean nothing at an address of its own.
	bad := strings.Replace(lanApp, "    restart:", "    ports:\n      - \"8123:8123\"\n    restart:", 1)
	if r := analyze(bad); len(r.Errors) == 0 {
		t.Error("ports on a LAN-only service")
	}
	// The list: the web page at the app's own address.
	e.eng.up = true
	c := Container{ID: "h", Names: []string{"/home-home-1"}, State: "running", Labels: map[string]string{"com.docker.compose.project": "home", "com.docker.compose.service": "home"}}
	c.NetworkSettings.Networks = map[string]struct {
		IPAddress string `json:"IPAddress"`
	}{"lan": {IPAddress: "192.168.0.241"}}
	e.eng.containers = []Container{c}
	list, _ := e.m.List(ctx)
	if len(list) != 1 || list[0].Address != "192.168.0.241" || list[0].WebPort != 8123 {
		t.Errorf("list: %+v", list)
	}
	// Changing the range while an app uses it: not done, and said so.
	e.eng.networks[1].Containers = map[string]any{"h": nil}
	e.m.cfg.LAN = &config.AppsLAN{Parent: "eno1", Subnet: "192.168.0.0/24", Gateway: "192.168.0.1", Range: "192.168.0.224/28"}
	if err := e.m.ensureNetworks(ctx); err == nil || e.eng.networks[1].IPAM.Config[0].IPRange != "192.168.0.240/28" {
		t.Errorf("changed under its apps: %v", err)
	}
	// Free again: changed.
	e.eng.networks[1].Containers = nil
	if err := e.m.ensureNetworks(ctx); err != nil || e.eng.networks[len(e.eng.networks)-1].IPAM.Config[0].IPRange != "192.168.0.224/28" {
		t.Errorf("not changed: %v %+v", err, e.eng.networks)
	}
}

func TestNetworksInTheForm(t *testing.T) {
	forms, err := ReadForm("home", lanApp)
	if err != nil || !forms[0].LAN || forms[0].LANIP != "192.168.0.241" || len(forms[0].HostPorts) != 1 {
		t.Fatalf("LAN app: %+v %v", forms, err)
	}
	forms, err = ReadForm("proxy", sharedApp)
	if err != nil || !forms[0].Shared || forms[0].LAN {
		t.Fatalf("shared app: %+v %v", forms, err)
	}
	for _, bad := range []string{
		strings.Replace(sharedApp, "openraid", "mynet", -1),
		strings.Replace(lanApp, "    external: true", "    driver: macvlan", 1),
		strings.Replace(lanApp, `ipv4_address: "192.168.0.241"`, "aliases: [x]", 1),
	} {
		if _, err := ReadForm("", bad); err == nil {
			t.Errorf("the form must refuse:\n%s", bad)
		}
	}
}

func TestLANSettingsValidate(t *testing.T) {
	ok := config.AppsLAN{Parent: "eno1", Subnet: "192.168.0.0/24", Gateway: "192.168.0.1", Range: "192.168.0.240/28"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []config.AppsLAN{
		{Parent: "eno1; rm", Subnet: ok.Subnet, Gateway: ok.Gateway, Range: ok.Range},
		{Parent: "eno1", Subnet: "192.168.0.1/24", Gateway: ok.Gateway, Range: ok.Range},
		{Parent: "eno1", Subnet: ok.Subnet, Gateway: "10.0.0.1", Range: ok.Range},
		{Parent: "eno1", Subnet: ok.Subnet, Gateway: ok.Gateway, Range: "10.0.0.0/28"},
		{Parent: "eno1", Subnet: ok.Subnet, Gateway: ok.Gateway, Range: "192.168.0.0/28"},
	} {
		if bad.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
