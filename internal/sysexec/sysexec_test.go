package sysexec

import (
	"context"
	"errors"
	"testing"
)

func TestRejectsUnlistedCommands(t *testing.T) {
	for _, name := range []string{"mkfs.xfs", "sgdisk", "sh", "rm", "/usr/bin/snapraid"} {
		if _, err := Run(context.Background(), name, "--help"); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s: err = %v, want ErrNotAllowed", name, err)
		}
	}
}
