package apps

import (
	_ "embed"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed catalog.yaml
var catalogYAML []byte

// Template is a catalog entry: a ready compose file.
type Template struct {
	ID          string `yaml:"id" json:"id"`
	Name        string `yaml:"name" json:"name"`
	Category    string `yaml:"category" json:"category"`
	Description string `yaml:"description" json:"description"`
	Port        int    `yaml:"port" json:"port"`                         // web UI port
	Path        string `yaml:"path,omitempty" json:"path,omitempty"`     // web UI path, e.g. /web
	Scheme      string `yaml:"scheme,omitempty" json:"scheme,omitempty"` // https when the app serves only that
	Compose     string `yaml:"compose" json:"compose"`
}

var (
	catalogOnce sync.Once
	catalog     []Template
	catalogErr  error
)

// Catalog returns the built-in templates.
func Catalog() ([]Template, error) {
	catalogOnce.Do(func() { catalogErr = yaml.Unmarshal(catalogYAML, &catalog) })
	return catalog, catalogErr
}
