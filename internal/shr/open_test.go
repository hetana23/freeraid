package shr

import "testing"

func TestRebase(t *testing.T) {
	got, err := rebase("0 100 linear 7:1 25728\n100 50 linear 7:1 90000\n", "7:1", "/dev/sda5", 2048)
	if err != nil || got != "0 100 linear /dev/sda5 27776,100 50 linear /dev/sda5 92048" {
		t.Error(got, err)
	}
	for _, bad := range []string{"", "0 100 linear 8:5 1", "0 100 striped 2 128 7:1 0 7:1 9"} {
		if got, err := rebase(bad, "7:1", "/dev/sda5", 0); err == nil {
			t.Errorf("%q accepted: %s", bad, got)
		}
	}
}

func TestMountOptions(t *testing.T) {
	if o := MountOptions(1026); o != ",X-mount.idmap=u:0:0:1026 u:1026:65534:1 u:1027:1027:64507 u:65534:1026:1 u:65535:65535:4294901760 g:0:0:4294967295" {
		t.Error(o)
	}
	if MountOptions(0) != "" {
		t.Error("owner 0")
	}
}
