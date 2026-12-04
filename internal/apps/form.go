package apps

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Form is a compose file the web form can show: one service, nothing the
// form does not know. It mirrors SimpleApp in web/src/lib/compose.ts.
type Form struct {
	Image      string   `json:"image" yaml:"image"`
	Env        []string `json:"env" yaml:"environment"`
	Ports      []string `json:"ports" yaml:"ports"`
	Volumes    []string `json:"volumes" yaml:"volumes"`
	Devices    []string `json:"devices" yaml:"devices"`
	CapAdd     []string `json:"capAdd" yaml:"cap_add"`
	Security   []string `json:"security" yaml:"security_opt"`
	Network    string   `json:"network" yaml:"network_mode"`
	ShmSize    string   `json:"shmSize" yaml:"shm_size"`
	Hostname   string   `json:"hostname" yaml:"hostname"`
	Privileged bool     `json:"privileged" yaml:"privileged"`
	Restart    string   `json:"-" yaml:"restart"`
	HostPorts  []string `json:"hostPorts" yaml:"-"` // x-freeraid.ports
	HTTPS      bool     `json:"https" yaml:"-"`     // x-freeraid.https
}

// formOf reads an app made with the form; nil for anything else, which is
// edited as a compose file so that nothing in it gets lost.
func formOf(name, text string) *Form {
	var f struct {
		Services map[string]Form `yaml:"services"`
		Ext      struct {
			Ports []string `yaml:"ports"`
			HTTPS bool     `yaml:"https"`
		} `yaml:"x-freeraid"`
	}
	d := yaml.NewDecoder(strings.NewReader(text))
	d.KnownFields(true)
	if d.Decode(&f) != nil || len(f.Services) != 1 {
		return nil
	}
	s, ok := f.Services[name]
	if !ok || s.Image == "" || s.Restart != "unless-stopped" || s.Network != "" && s.Network != "host" {
		return nil
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			return nil // a comment would be lost
		}
	}
	s.HostPorts, s.HTTPS = f.Ext.Ports, f.Ext.HTTPS
	return &s
}
