// Command openraid is the command-line client. It talks to openraidd over the
// same REST API the web UI uses.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/openraid/openraid/internal/config"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openraid/openraid/internal/api"
	"github.com/openraid/openraid/internal/storage"
	"github.com/openraid/openraid/internal/version"
)

const usage = `Usage: openraid [-server URL] <command>

Commands:
  status    show system and array summary
  disks     list disks
  version   print client version

Local (on the NAS itself, no API):
  network render            write the network files from the boot USB
  console [action]          setup and recovery menu on the monitor; actions: reset-network, firewall-off, reset-ports
`

func main() {
	server := flag.String("server", envOr("OPENRAID_SERVER", localServer(envOr("OPENRAID_CONFIG", usbConfig))), "openraidd base URL")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage); flag.PrintDefaults() }
	flag.Parse()

	if flag.NArg() < 1 {
		flag.Usage()
		os.Exit(2)
	}
	switch flag.Arg(0) {
	case "network":
		if flag.Arg(1) != "render" {
			flag.Usage()
			os.Exit(2)
		}
		exit(networkRender(envOr("OPENRAID_CONFIG", usbConfig)))
	case "console":
		if flag.NArg() > 1 {
			exit(consoleAction(envOr("OPENRAID_CONFIG", usbConfig), flag.Arg(1)))
		}
		exit(console(envOr("OPENRAID_CONFIG", usbConfig), os.Stdin, os.Stdout))
	}
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}

	c := client{base: *server, http: &http.Client{Timeout: 10 * time.Second}}
	var err error
	switch flag.Arg(0) {
	case "status":
		err = c.status(os.Stdout)
	case "disks":
		err = c.disks(os.Stdout)
	case "version":
		fmt.Printf("%s CLI %s (%s)\n", version.Name, version.Version, version.Commit)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

type client struct {
	base string
	http *http.Client
}

func (c client) get(path string, v any) error {
	resp, err := c.http.Get(c.base + path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, body)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func (c client) status(w io.Writer) error {
	var sys api.SystemInfo
	var arr storage.ArrayStatus
	if err := c.get("/api/v1/system", &sys); err != nil {
		return err
	}
	if err := c.get("/api/v1/array", &arr); err != nil {
		return err
	}
	pct := 0.0
	if arr.SizeBytes > 0 {
		pct = float64(arr.UsedBytes) / float64(arr.SizeBytes) * 100
	}
	fmt.Fprintf(w, "%s %s on %s (backend: %s)\n", sys.Name, sys.Version, sys.Hostname, sys.Backend)
	fmt.Fprintf(w, "Array:  %s, parity %s, protected=%v\n", arr.State, arr.ParityMode, arr.Protected)
	fmt.Fprintf(w, "Disks:  %d data + %d parity\n", arr.DataDisks, arr.ParityDisks)
	fmt.Fprintf(w, "Usage:  %s / %s (%.0f%%)\n", humanBytes(arr.UsedBytes), humanBytes(arr.SizeBytes), pct)
	return nil
}

func (c client) disks(w io.Writer) error {
	var disks []storage.Disk
	if err := c.get("/api/v1/disks", &disks); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tROLE\tDEVICE\tSIZE\tUSED\tSTATE\tTEMP\tSMART\tMODEL")
	for _, d := range disks {
		t := "-"
		if d.TempC != nil {
			t = fmt.Sprintf("%d°C", *d.TempC)
		}
		smart := "ok"
		switch {
		case !d.SMARTKnown:
			smart = "?"
		case !d.SMARTOK:
			smart = "WARN"
		}
		used := "-"
		if d.Role == storage.RoleData || d.Role == storage.RoleCache {
			used = humanBytes(d.UsedBytes)
		}
		role := string(d.Role)
		if d.System {
			role += " (os)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			d.Name, role, d.Device, humanBytes(d.SizeBytes), used, d.State, t, smart, d.Model)
	}
	return tw.Flush()
}

// humanBytes formats using decimal units, matching how drives are sold.
func humanBytes(b uint64) string {
	const unit = 1000
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "kMGTPE"[exp])
}

// envOr reads OPENRAID_<key>, or FREERAID_<key> as set before the rename.
func envOr(key, def string) string {
	for _, k := range []string{key, strings.Replace(key, "OPENRAID_", "FREERAID_", 1)} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return def
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// localServer is openraidd on this machine: the port it listens on from the
// boot USB's settings (as the console menu does; the NAS itself is never
// redirected to HTTPS), or the development default without them.
func localServer(cfgPath string) string {
	cfgPath, _ = config.Resolve(cfgPath)
	if cfg, err := config.Load(cfgPath, true); err == nil {
		if _, port, err := net.SplitHostPort(cfg.Server.Listen); err == nil && port != "" {
			return "http://127.0.0.1:" + port
		}
	}
	return "http://localhost:8080"
}
