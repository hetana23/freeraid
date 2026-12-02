package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
)

func TestConsoleScreen(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "freeraid.yaml")
	c := config.Default()
	c.Server.TLSListen = ":8443"
	if err := config.Save(cfgPath, c); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// An unknown key redraws; "1" asks before acting; "n" cancels.
	if err := console(cfgPath, strings.NewReader("x\n1\nn\n"), &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{"Cannot open the web UI?", "1  Reset the network", "Are you sure?", "Cancelled."} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	if err := consoleAction(cfgPath, "nope"); err == nil {
		t.Error("unknown action")
	}
}
