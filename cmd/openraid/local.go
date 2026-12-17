package main

// Local commands: they work on this machine's files directly, without the
// API, so they still help when openraidd or the network is the problem.
//
//	openraid network render     write the networkd files from the boot USB (boot)
//	openraid console            setup and recovery menu on the monitor (tty1)
//	openraid console <action>   reset-network | firewall-off | reset-ports

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/openraid/openraid/internal/config"
	"github.com/openraid/openraid/internal/netconf"
	"github.com/openraid/openraid/internal/sysexec"
)

const usbConfig = "/boot/config/openraid.yaml"

// networkRender is run by openraid-net.service before systemd-networkd.
// A missing or broken USB config leaves only the image's DHCP default.
func networkRender(cfgPath string) error {
	dir := filepath.Dir(cfgPath)
	restoreSettings(dir, eraseSettings(dir))
	cfgPath, _ = config.Resolve(cfgPath) // a stick from before the rename: freeraid.yaml
	cfg, err := config.Load(cfgPath, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, "openraid: network settings not read, using DHCP:", err)
		cfg = config.Default()
	}
	if err := cfg.System.Network.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "openraid: network settings invalid, using DHCP:", err)
		cfg.System.Network = config.NetworkConfig{}
	}
	return netconf.WriteFiles(netconf.Dir, cfg.System.Network)
}

func run(name string, args ...string) error {
	r, err := sysexec.Run(context.Background(), name, args...)
	if err == nil && r.ExitCode != 0 {
		err = fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(r.Output)))
	}
	return err
}

func resetNetwork(cfgPath string) error { return setNetwork(cfgPath, config.NetworkConfig{}) }

// setNetwork replaces all network settings, at once and without the 90 s
// confirmation: whoever is at the monitor can always change them again.
func setNetwork(cfgPath string, n config.NetworkConfig) error {
	if err := n.Validate(); err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath, false)
	if err == nil && len(cfg.System.Network.Interfaces)+len(n.Interfaces) > 0 {
		cfg.System.Network = n
		err = config.Save(cfgPath, cfg)
	}
	if err != nil && len(n.Interfaces) > 0 {
		return err
	}
	if err := netconf.WriteFiles(netconf.Dir, n); err != nil {
		return err
	}
	if err := run("networkctl", "reload"); err != nil {
		return err
	}
	var names []string
	gone := map[string]bool{}
	for _, l := range netconf.SystemLinks() {
		names = append(names, l.Name)
		if l.Master != "" && !gone[l.Master] { // joined ports and VM bridges
			gone[l.Master] = true
			_ = run("networkctl", "delete", l.Master)
		}
	}
	if len(names) > 0 {
		if err := run("networkctl", append([]string{"reconfigure"}, names...)...); err != nil {
			return err
		}
	}
	return run("systemctl", "restart", "openraidd.service") // it keeps the settings in memory
}

func firewallOff() error {
	r, err := sysexec.Run(context.Background(), "nft", "delete", "table", "inet", "openraid")
	if err == nil && r.ExitCode != 0 && !strings.Contains(string(r.Output), "No such file") {
		err = fmt.Errorf("nft: %s", strings.TrimSpace(string(r.Output)))
	}
	return err
}

func resetPorts(cfgPath string) error {
	cfg, err := config.Load(cfgPath, false)
	if err != nil {
		return err
	}
	cfg.Server.Listen, cfg.Server.TLSListen = ":80", ":443"
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	return run("systemctl", "restart", "openraidd.service")
}

func consoleAction(cfgPath, action string) error {
	cfgPath, _ = config.Resolve(cfgPath)
	switch action {
	case "reset-network":
		return resetNetwork(cfgPath)
	case "firewall-off":
		return firewallOff()
	case "reset-ports":
		return resetPorts(cfgPath)
	}
	return fmt.Errorf("unknown action %q (reset-network, firewall-off, reset-ports)", action)
}
