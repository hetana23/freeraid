package main

// Local commands: they work on this machine's files directly, without the
// API, so they still help when freeraidd or the network is the problem.
//
//	freeraid network render     write the networkd files from the boot USB (boot)
//	freeraid console            addresses + recovery menu on the monitor (tty1)
//	freeraid console <action>   reset-network | firewall-off | reset-ports

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/netconf"
	"github.com/freeraid/freeraid/internal/sysexec"
)

const usbConfig = "/boot/config/freeraid.yaml"

// networkRender is run by freeraid-net.service before systemd-networkd.
// A missing or broken USB config leaves only the image's DHCP default.
func networkRender(cfgPath string) error {
	cfg, err := config.Load(cfgPath, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, "freeraid: network settings not read, using DHCP:", err)
		cfg = config.Default()
	}
	if err := cfg.System.Network.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "freeraid: network settings invalid, using DHCP:", err)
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

func resetNetwork(cfgPath string) error {
	if cfg, err := config.Load(cfgPath, false); err == nil && len(cfg.System.Network.Interfaces) > 0 {
		cfg.System.Network = config.NetworkConfig{}
		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
	}
	if err := netconf.WriteFiles(netconf.Dir, config.NetworkConfig{}); err != nil {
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
	return run("systemctl", "restart", "freeraidd.service") // it keeps the settings in memory
}

func firewallOff() error {
	r, err := sysexec.Run(context.Background(), "nft", "delete", "table", "inet", "freeraid")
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
	return run("systemctl", "restart", "freeraidd.service")
}

func consoleAction(cfgPath, action string) error {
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

// screen draws the console page: where the web UI is, and the menu.
func screen(w io.Writer, cfgPath, msg string) {
	cfg, _ := config.Load(cfgPath, true)
	host, _ := os.Hostname()
	port := ""
	if _, p, err := net.SplitHostPort(cfg.Server.TLSListen); err == nil && p != "443" {
		port = ":" + p
	}
	scheme := "https"
	if cfg.Server.TLSListen == "" {
		scheme = "http"
		if _, p, err := net.SplitHostPort(cfg.Server.Listen); err == nil && p != "80" {
			port = ":" + p
		}
	}
	fmt.Fprint(w, "\033[H\033[2J") // clear
	fmt.Fprintf(w, "\n  \033[1mfreeRaid  %s\033[0m\n\n", host)
	links := netconf.SystemLinks()
	shown := false
	for _, l := range links {
		mode := "DHCP"
		for _, c := range cfg.System.Network.Interfaces {
			if strings.EqualFold(c.MAC, l.MAC) && c.Mode == "static" {
				mode = "static IP"
			}
		}
		state := "no cable"
		if l.Up {
			state = "connected"
			if l.Speed > 0 {
				state += fmt.Sprintf(" %d Mbps", l.Speed)
			}
		}
		for _, a := range l.Addrs {
			if ip, _, err := net.ParseCIDR(a); err == nil && ip.To4() != nil {
				fmt.Fprintf(w, "    Web UI:   \033[32m%s://%s%s/\033[0m\n", scheme, ip, port)
				shown = true
			}
		}
		fmt.Fprintf(w, "               (%s - %s - %s)\n", l.Name, mode, state)
	}
	if !shown {
		fmt.Fprintln(w, "    No address yet - check the network cable.")
	}
	// English on purpose: the Linux text console has no Hangul font.
	fmt.Fprint(w, `
    Cannot open the web UI?

      1  Reset the network to automatic (DHCP)
      2  Turn the firewall off once (back on at the next restart)
      3  Reset the web UI ports to 80/443
      4  Show the addresses again

    Forgot the admin password? Use "Forgot password" on the web login page.
    This menu works only here at the server, not over the network.
`)
	if msg != "" {
		fmt.Fprintf(w, "\n    %s\n", msg)
	}
	fmt.Fprint(w, "\n    Number, then Enter: ")
}

// console runs the menu on the terminal it is given (tty1). Physical
// access is the authorization: the actions only undo settings that can
// lock the owner out.
func console(cfgPath string, in io.Reader, out io.Writer) error {
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			lines <- strings.TrimSpace(sc.Text())
		}
		close(lines)
	}()
	tick := time.NewTicker(15 * time.Second) // a DHCP address may arrive later
	defer tick.Stop()
	msg := ""
	screen(out, cfgPath, msg)
	confirm := ""
	for {
		select {
		case <-tick.C:
			if confirm == "" {
				screen(out, cfgPath, msg)
			}
		case l, ok := <-lines:
			if !ok {
				return nil
			}
			if confirm != "" {
				act := confirm
				confirm = ""
				if l != "y" && l != "Y" {
					msg = "Cancelled."
				} else if err := consoleAction(cfgPath, act); err != nil {
					msg = "Failed: " + err.Error()
				} else {
					msg = map[string]string{
						"reset-network": "Network reset to DHCP. The address above changes in a few seconds.",
						"firewall-off":  "Firewall off. It comes back at the next restart.",
						"reset-ports":   "Web UI ports reset to 80/443.",
					}[act]
					time.Sleep(3 * time.Second)
				}
				screen(out, cfgPath, msg)
				continue
			}
			act := map[string]string{"1": "reset-network", "2": "firewall-off", "3": "reset-ports"}[l]
			if act == "" {
				msg = ""
				screen(out, cfgPath, msg)
				continue
			}
			confirm = act
			fmt.Fprint(out, "\n    Are you sure? (y = yes): ")
		}
	}
}
