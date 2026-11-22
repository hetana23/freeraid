package sysexec

import (
	"context"
	"errors"
	"testing"
)

func TestRejectsUnlistedCommands(t *testing.T) {
	for _, name := range []string{"sh", "rm", "dd", "mkfs.vfat", "parted", "/usr/bin/snapraid", "/sbin/mkfs.xfs"} {
		if _, err := Run(context.Background(), name, "--help"); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s: err = %v, want ErrNotAllowed", name, err)
		}
	}
}
