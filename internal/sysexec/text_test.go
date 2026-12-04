package sysexec

import "testing"

func TestTextWithoutWarnings(t *testing.T) {
	// What pvs printed for a real Synology disk.
	r := Result{Output: []byte("  WARNING: PV /dev/loop1 in VG vg1 is using an old PV header, modify the VG to update.\n  vg1\n")}
	if got := r.Text(); got != "vg1" {
		t.Errorf("got %q", got)
	}
}
