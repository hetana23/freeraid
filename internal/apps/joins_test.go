package apps

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// The VPN app on the real NAS, comment line included.
const gluetunApp = `services:
  gluetun:
    container_name: gluetun
    image: qmcgaw/gluetun
    restart: unless-stopped
    cap_add:
      - NET_ADMIN
    ports:
      - 8888:8888
      #- 8020:8080
    environment:
      - HTTPPROXY=on
networks: {}
`

const qbitApp = `services:
  qbittorrent:
    image: "lscr.io/linuxserver/qbittorrent:latest"
    network_mode: "container:gluetun"
    environment:
      - "WEBUI_PORT=8080"
    restart: unless-stopped
x-openraid:
  ports: ["8080"]
`

func TestAddPorts(t *testing.T) {
	got, err := addPorts(gluetunApp, "gluetun", []string{"8080:8080", "6881:6881/udp"})
	if err != nil {
		t.Fatal(err)
	}
	want := "    ports:\n      - 8888:8888\n      - \"8080:8080\"\n      - \"6881:6881/udp\"\n      #- 8020:8080\n    environment:"
	if !strings.Contains(got, want) {
		t.Errorf("got:\n%s", got)
	}
	if r := analyze(got); len(r.Errors) > 0 || fmt.Sprint(r.Ports) != "[6881 8080 8888]" {
		t.Errorf("ports after: %v %v", r.Ports, r.Errors)
	}
	// No ports key yet: one is added at the end of the service.
	got, err = addPorts("services:\n  vpn:\n    image: x\n    restart: unless-stopped\n\n  other:\n    image: y\n", "vpn", []string{"8080:8080"})
	if err != nil || !strings.Contains(got, "  vpn:\n    image: x\n    restart: unless-stopped\n    ports:\n      - \"8080:8080\"\n\n  other:") {
		t.Errorf("new key: %v\n%s", err, got)
	}
	if _, err := addPorts("services:\n  vpn:\n    image: x\n    ports: [\"1:1\"]\n", "vpn", []string{"8080:8080"}); err == nil {
		t.Error("a flow list must be refused")
	}
	if _, err := addPorts(gluetunApp, "nope", []string{"8080:8080"}); err == nil {
		t.Error("unknown service")
	}
}

func TestJoinAnotherAppsContainer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Not there yet: refused.
	r, _ := e.m.Check(ctx, Input{Name: "qbittorrent", Compose: qbitApp}, false)
	if len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "gluetun") {
		t.Fatalf("join a missing container: %v", r.Errors)
	}
	if err := e.m.Create(ctx, Input{Name: "gluetun", Compose: gluetunApp}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Create(ctx, Input{Name: "qbittorrent", Compose: qbitApp}, true); err != nil {
		t.Fatal(err)
	}
	if got := e.m.joins("qbittorrent"); len(got) != 1 || got[0] != "gluetun" {
		t.Errorf("joins: %v", got)
	}
	// Started after the VPN, whatever the names' order.
	if got := strings.Join(e.m.startOrder([]string{"qbittorrent", "gluetun"}), " "); got != "gluetun qbittorrent" {
		t.Errorf("order: %s", got)
	}
	// The VPN is recreated: the app that goes through it follows.
	e.calls = nil
	if err := e.m.Restart(ctx, "gluetun"); err != nil {
		t.Fatal(err)
	}
	if all := e.joined(); !strings.Contains(all, "-p qbittorrent") || !strings.Contains(all, "up -d --force-recreate") {
		t.Errorf("not reconnected:\n%s", all)
	}
	// Ports on the app itself are refused; they go on the VPN.
	bad := strings.Replace(qbitApp, "    restart:", "    ports:\n      - \"8080:8080\"\n    restart:", 1)
	if r, _ := e.m.Check(ctx, Input{Name: "qbittorrent", Compose: bad}, true); len(r.Errors) == 0 {
		t.Error("ports on a joined container")
	}
	// Opening its port on the VPN app: added there, and the VPN recreated.
	e.calls = nil
	if err := e.m.OpenPorts(ctx, "gluetun", []string{"8080:8080"}); err != nil {
		t.Fatal(err)
	}
	in, _ := e.m.Get("gluetun")
	if !strings.Contains(in.Compose, "- 8888:8888\n      - \"8080:8080\"\n      #- 8020:8080") || !strings.Contains(e.joined(), "-p gluetun") {
		t.Errorf("open ports:\n%s\n%s", in.Compose, e.joined())
	}
	if err := e.m.OpenPorts(ctx, "gluetun", []string{"8080:8080"}); err != nil {
		t.Error("already open must be fine:", err)
	}
	// The list shows the app's web page on the VPN's port.
	e.eng.up = true
	e.eng.containers = []Container{
		{ID: "g", Names: []string{"/gluetun"}, State: "running", Labels: map[string]string{"com.docker.compose.project": "gluetun", "com.docker.compose.service": "gluetun"}},
		{ID: "q", Names: []string{"/qbittorrent-qbittorrent-1"}, State: "running", Labels: map[string]string{"com.docker.compose.project": "qbittorrent", "com.docker.compose.service": "qbittorrent"}},
	}
	e.eng.containers[0].Ports = append(e.eng.containers[0].Ports, struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	}{8080, 8080, "tcp"}, struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	}{8888, 8888, "tcp"})
	list, err := e.m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Name == "qbittorrent" && (a.WebPort != 8080 || len(a.Via) != 1 || len(a.Links) != 1) {
			t.Errorf("qbittorrent: %+v", a)
		}
		if a.Name == "gluetun" && strings.Join(a.Containers, ",") != "gluetun" {
			t.Errorf("gluetun containers: %v", a.Containers)
		}
	}
}
