package apps

import (
	"os"
	"path/filepath"
)

// Exposure is what an app makes reachable from the network.
type Exposure struct {
	App      string
	TCP, UDP []int
	// Host: the app listens in the server's own network, so the firewall
	// must open its ports (published ports pass the forward chain instead).
	Host bool
}

// Exposed lists the apps the user has not stopped, from their compose
// files alone: cheap, and right before the containers are up.
func (m *Manager) Exposed() []Exposure {
	var out []Exposure
	if !m.Settings().Enabled {
		return nil
	}
	for _, n := range m.Names() {
		if m.stoppedByUser(n) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.appDir(n), "compose.yaml"))
		if err != nil {
			continue
		}
		r := analyze(string(data))
		host := map[int]bool{}
		for _, p := range r.HostTCP {
			host[p] = true
		}
		var published []int
		for _, p := range r.Ports {
			if !host[p] {
				published = append(published, p)
			}
		}
		if len(published) > 0 {
			out = append(out, Exposure{App: n, TCP: published})
		}
		if len(r.HostTCP)+len(r.HostUDP) > 0 {
			out = append(out, Exposure{App: n, TCP: r.HostTCP, UDP: r.HostUDP, Host: true})
		}
	}
	return out
}
