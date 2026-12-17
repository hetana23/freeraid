package main

// The menu on the monitor (tty1): first setup without another PC at hand,
// and the way back in when the web UI cannot be reached. English on purpose:
// the Linux text console has no Hangul font.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/openraid/openraid/internal/auth"
	"github.com/openraid/openraid/internal/config"
	"github.com/openraid/openraid/internal/netconf"
	"github.com/openraid/openraid/internal/sshsvc"
	"github.com/openraid/openraid/internal/usbcopy"
)

const eraseMark = usbcopy.EraseMark

// eraseSettings runs before anything reads the settings. The old ones stay
// on the USB as config.old. It reports whether erasing was asked for.
func eraseSettings(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, eraseMark)); err != nil {
		return false
	}
	old := dir + ".old"
	err := os.RemoveAll(old)
	if err == nil {
		err = os.Rename(dir, old)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "openraid: settings not erased:", err)
		return true
	}
	_ = os.Remove(filepath.Join(old, eraseMark))
	return true
}

// restoreSettings brings the settings back from the copy at the end of the
// USB, after a new image was written to it. Erasing also wipes that copy.
func restoreSettings(dir string, erased bool) {
	a, err := usbcopy.Find(filepath.Dir(dir))
	if err != nil {
		return // no USB, or no room for a copy
	}
	if erased {
		err = a.Wipe()
	} else {
		var did bool
		if did, err = a.Restore(dir); did {
			fmt.Fprintln(os.Stderr, "openraid: settings restored from the copy on this USB")
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "openraid: settings copy on the USB:", err)
	}
}

type menu struct {
	cfgPath string
	out     io.Writer
	want    chan struct{} // ask for one line: the shell needs the keyboard to itself
	lines   chan string
	shell   func() error
	echo    func(on bool)
}

// errCancelled: an empty answer where one was needed, or not "y".
var errCancelled = errors.New("Cancelled.")

func (m *menu) line() (string, bool) {
	select {
	case m.want <- struct{}{}:
	default:
	}
	l, ok := <-m.lines
	return l, ok
}

// ask shows a question; Enter takes def.
func (m *menu) ask(question, def string) string {
	if def != "" {
		question += " [" + def + "]"
	}
	fmt.Fprintf(m.out, "    %s: ", question)
	if l, _ := m.line(); l != "" {
		return l
	}
	return def
}

func (m *menu) secret(question string) string {
	m.echo(false)
	defer m.echo(true)
	s := m.ask(question, "")
	fmt.Fprintln(m.out)
	return s
}

func (m *menu) sure(what string) error {
	fmt.Fprintf(m.out, "\n    %s\n", what)
	if a := m.ask("Are you sure? (y = yes)", ""); a != "y" && a != "Y" {
		return errCancelled
	}
	return nil
}

func (m *menu) store() (*auth.Store, error) {
	dir := filepath.Dir(m.cfgPath)
	return auth.New(filepath.Join(dir, "admin.hash"), filepath.Join(dir, "session.key"))
}

// daemon calls openraidd on this machine (no login needed from here).
func (m *menu) daemon(method, path string, out any) (int, error) {
	cfg, err := config.Load(m.cfgPath, true)
	if err != nil {
		return 0, err
	}
	_, port, err := net.SplitHostPort(cfg.Server.Listen)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequest(method, "http://127.0.0.1:"+port+path, nil)
	if err != nil {
		return 0, err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if out != nil {
		err = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, err
}

var errBusy = errors.New("A job (sync, copy, ...) is running. Try again when it has finished.")

func (m *menu) busy() error {
	var jobs []struct{ State string }
	if _, err := m.daemon("GET", "/api/v1/jobs", &jobs); err != nil {
		return nil // openraidd is down: nothing to interrupt
	}
	for _, j := range jobs {
		if j.State == "running" {
			return errBusy
		}
	}
	return nil
}

// power goes through openraidd, which stops the array in order first.
func (m *menu) power(verb, systemctl string) error {
	code, err := m.daemon("POST", "/api/v1/system/"+verb, nil)
	switch {
	case err != nil:
		return run("systemctl", systemctl)
	case code == http.StatusConflict:
		return errBusy
	case code >= 300:
		return fmt.Errorf("openraidd answered %d", code)
	}
	return nil
}

func (m *menu) fixedIP() (string, error) {
	if err := m.busy(); err != nil {
		return "", err
	}
	links := netconf.SystemLinks()
	if len(links) == 0 {
		return "", errors.New("No network port found.")
	}
	l := links[0]
	fmt.Fprintln(m.out)
	if len(links) > 1 {
		for i, o := range links {
			fmt.Fprintf(m.out, "      %d  %s  %s  %s\n", i+1, o.Name, o.MAC, strings.Join(o.Addrs, " "))
		}
		n, err := strconv.Atoi(m.ask("Which port?", "1"))
		if err != nil || n < 1 || n > len(links) {
			return "", errCancelled
		}
		l = links[n-1]
	}
	now, bits := "", "24"
	for _, a := range l.Addrs {
		if ip, subnet, err := net.ParseCIDR(a); err == nil && ip.To4() != nil {
			ones, _ := subnet.Mask.Size()
			now, bits = ip.String(), strconv.Itoa(ones)
			break
		}
	}
	addr := m.ask("IP address", now)
	if addr == "" {
		return "", errCancelled
	}
	if !strings.Contains(addr, "/") {
		addr += "/" + bits
	}
	gw := m.ask("Router (gateway)", netconf.SystemGateways()[l.Name])
	dns := gw
	if dns == "" {
		dns = "1.1.1.1"
	}
	dns = m.ask("DNS server", dns)
	n := config.NetworkConfig{Interfaces: []config.InterfaceConfig{{MAC: l.MAC, Mode: "static", Address: addr, Gateway: gw, DNS: []string{dns}}}}
	if err := n.Validate(); err != nil {
		return "", err
	}
	what := fmt.Sprintf("%s gets the address %s.", l.Name, addr)
	if len(links) > 1 {
		what += " The other ports go back to automatic."
	}
	if err := m.sure(what); err != nil {
		return "", err
	}
	return "Address changed.", setNetwork(m.cfgPath, n)
}

func (m *menu) password() (string, error) {
	s, err := m.store()
	if err != nil {
		return "", err
	}
	if !s.HasPassword() {
		return "No admin account yet. Open the web UI address to create it.", nil
	}
	fmt.Fprintf(m.out, "\n    New password for %q (nothing is shown while you type)\n", s.Username())
	pw := m.secret(fmt.Sprintf("Password, %d characters or more", auth.MinPasswordLen))
	if pw == "" {
		return "", errCancelled
	}
	if len(pw) < auth.MinPasswordLen || len(pw) > 256 {
		return "", errors.New("The password is too short or too long. Nothing changed.")
	}
	if m.secret("Once more") != pw {
		return "", errors.New("The two passwords differ. Nothing changed.")
	}
	if err := s.SetPassword(pw); err != nil {
		return "", err
	}
	slog.Warn("admin password changed at the monitor")
	cfg, err := config.Load(m.cfgPath, true)
	if err == nil { // the same password for SSH
		err = sshsvc.New(cfg, m.cfgPath, true).SetAdminPassword(context.Background(), s.Username(), pw)
	}
	if err != nil {
		return "Password changed for the web UI, but not for SSH: " + err.Error(), nil
	}
	return "Password changed. Log in again in the browser.", nil
}

func (m *menu) openShell() (string, error) {
	s, err := m.store()
	if err != nil {
		return "", err
	}
	if s.HasPassword() {
		fmt.Fprintln(m.out)
		if err := s.VerifyPassword(m.secret("Password of " + s.Username())); err != nil {
			time.Sleep(2 * time.Second)
			return "", errors.New("Wrong password.")
		}
	}
	slog.Warn("root shell opened at the monitor")
	fmt.Fprint(m.out, "\033[H\033[2J\n  Root shell. Type exit to go back to the menu.\n  The system runs from RAM: changes outside /boot and /mnt are gone after a restart.\n\n")
	_ = m.shell() // the exit code is the last command's
	return "", nil
}

func (m *menu) erase() (string, error) {
	if err := m.sure(`Erases the settings on the boot USB: admin account, network, shares, apps, VMs.
    Files on your disks are NOT touched; connect the disks again in the web UI.
    The old settings stay on the USB in the folder "config.old". Restarts now.`); err != nil {
		return "", err
	}
	mark := filepath.Join(filepath.Dir(m.cfgPath), eraseMark)
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		return "", err
	}
	if err := m.power("reboot", "reboot"); err != nil {
		_ = os.Remove(mark)
		return "", err
	}
	return "Restarting...", nil
}

// do runs one menu entry and returns what to show.
func (m *menu) do(key string) string {
	act := func(what, name, done string) (string, error) {
		if err := m.sure(what); err != nil {
			return "", err
		}
		return done, consoleAction(m.cfgPath, name)
	}
	msg, err := "", error(nil)
	switch key {
	case "1":
		msg, err = m.fixedIP()
	case "2":
		msg, err = m.password()
	case "3":
		msg, err = m.openShell()
	case "4":
		if err = m.sure("Restarts the NAS."); err == nil {
			msg, err = "Restarting...", m.power("reboot", "reboot")
		}
	case "5":
		if err = m.sure("Switches the NAS off. Use its power button to switch it on again."); err == nil {
			msg, err = "Shutting down...", m.power("shutdown", "poweroff")
		}
	case "6":
		msg, err = act("All network ports get their address from the router again.", "reset-network",
			"Network reset to DHCP. The address above changes in a few seconds.")
	case "7":
		msg, err = act("The firewall is off until the next restart.", "firewall-off", "Firewall off. It comes back at the next restart.")
	case "8":
		msg, err = act("The web UI uses the ports 80 and 443 again.", "reset-ports", "Web UI ports reset to 80/443.")
	case "9":
		msg, err = m.erase()
	}
	if err != nil {
		return err.Error()
	}
	return msg
}

// screen draws the page: where the web UI is, and the menu. It must fit
// on 25 lines.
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
	fmt.Fprintf(w, "\n  \033[1mOpenRAID  %s\033[0m - open this address in a browser on another PC:\n\n", host)
	shown := false
	for _, l := range netconf.SystemLinks() {
		mode := "automatic"
		for _, c := range cfg.System.Network.Interfaces {
			if strings.EqualFold(c.MAC, l.MAC) && c.Mode == "static" {
				mode = "fixed IP"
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
				fmt.Fprintf(w, "    \033[32m%s://%s%s/\033[0m\n", scheme, ip, port)
				shown = true
			}
		}
		fmt.Fprintf(w, "      (%s - %s - %s)\n", l.Name, mode, state)
	}
	if !shown {
		fmt.Fprintln(w, "    No address yet - check the network cable, or set one with 1.")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfgPath), "admin.hash")); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(w, "\n    \033[33mNo admin password yet: the first visit to the address above sets it.\033[0m")
	}
	fmt.Fprint(w, `
      1  Set a fixed IP address
      2  Set a new admin password
      3  Shell
      4  Restart
      5  Shut down

    Cannot open the web UI?
      6  Reset the network to automatic (DHCP)
      7  Turn the firewall off until the next restart
      8  Reset the web UI ports to 80/443
      9  Erase all settings (your files stay)
`)
	fmt.Fprintf(w, "\n    %s\n    Number, then Enter: ", msg)
}

// console runs the menu on the terminal it is given (tty1). Physical access
// is the authorization, except that a shell needs the admin password.
func console(cfgPath string, in io.Reader, out io.Writer) error {
	cfgPath, _ = config.Resolve(cfgPath)
	m := &menu{cfgPath: cfgPath, out: out, want: make(chan struct{}, 1), lines: make(chan string),
		shell: func() error {
			c := exec.Command("/bin/bash", "--login")
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			c.Env = append(os.Environ(), "HOME=/root", "USER=root")
			return c.Run()
		},
		echo: func(on bool) {
			t, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
			if err != nil {
				return // not a terminal
			}
			t.Lflag &^= unix.ECHO
			if on {
				t.Lflag |= unix.ECHO
			}
			_ = unix.IoctlSetTermios(int(os.Stdin.Fd()), unix.TCSETS, t)
		}}
	return m.loop(in)
}

func (m *menu) loop(in io.Reader) error {
	go func() {
		defer close(m.lines)
		sc := bufio.NewScanner(in)
		for range m.want {
			if !sc.Scan() {
				return
			}
			m.lines <- strings.TrimSpace(sc.Text())
		}
	}()
	tick := time.NewTicker(15 * time.Second) // a DHCP address may arrive later
	defer tick.Stop()
	msg := ""
	screen(m.out, m.cfgPath, msg)
	m.want <- struct{}{}
	for {
		select {
		case <-tick.C:
			screen(m.out, m.cfgPath, msg)
		case l, ok := <-m.lines:
			if !ok {
				return nil
			}
			msg = m.do(l)
			screen(m.out, m.cfgPath, msg)
			select {
			case m.want <- struct{}{}:
			default:
			}
		}
	}
}
