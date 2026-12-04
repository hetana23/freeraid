package apps

import (
	"regexp"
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

var unknownField = regexp.MustCompile(`field (\S+) not found`)

// ReadForm reads a compose file the form can show. Anything else is refused
// with the reason and stays a compose file, so that nothing in it gets lost.
// name is the service an installed app must have; "" takes any.
func ReadForm(name, text string) (*Form, error) {
	refuse := func(why string) (*Form, error) { return nil, &RefusedError{Reason: why} }
	var f struct {
		Services map[string]Form `yaml:"services"`
		Ext      struct {
			Ports []string `yaml:"ports"`
			HTTPS bool     `yaml:"https"`
		} `yaml:"x-freeraid"`
	}
	d := yaml.NewDecoder(strings.NewReader(text))
	d.KnownFields(true)
	if err := d.Decode(&f); err != nil {
		if m := unknownField.FindStringSubmatch(err.Error()); m != nil {
			return refuse("UI 설정에는 " + m[1] + " 항목이 없습니다. 그 항목을 지우거나 compose 로 계속 편집하세요")
		}
		return refuse("compose 파일을 UI 설정으로 읽을 수 없습니다: " + firstLine(err.Error()))
	}
	if len(f.Services) != 1 {
		return refuse("UI 설정은 컨테이너가 하나인 앱만 보여줍니다. compose 로 계속 편집하세요")
	}
	var s Form
	for n, only := range f.Services {
		if name != "" && n != name {
			return refuse("서비스 이름이 앱 이름(" + name + ")과 달라 UI 설정으로 바꿀 수 없습니다")
		}
		s = only
	}
	switch {
	case s.Image == "":
		return refuse("image 항목이 없습니다")
	case s.Restart != "unless-stopped":
		return refuse("UI 설정은 restart: unless-stopped 인 앱만 보여줍니다")
	case s.Network != "" && s.Network != "host":
		return refuse("UI 설정에는 network_mode: " + s.Network + " 가 없습니다")
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			return refuse("UI 설정으로 바꾸면 # 설명 줄이 사라집니다. 그 줄을 지우거나 compose 로 계속 편집하세요")
		}
	}
	s.HostPorts, s.HTTPS = f.Ext.Ports, f.Ext.HTTPS
	return &s, nil
}
