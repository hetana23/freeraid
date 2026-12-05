package config

import "testing"

func TestValidShareFolder(t *testing.T) {
	for _, c := range []struct {
		folder, storage string
		ok              bool
	}{
		{"data/movie", "", true},
		{"영화/2024 여름", "", true},
		{"games/steam", "cache", true},
		{"appdata", "", true}, // only the SSD pool keeps apps there
		{"appdata", "cache", false},
		{"domains/vm1", "cache", false},
		{"system", "", false},
		{"@docker", "", false},
		{"data/.git", "", false},
		{"../x", "", false},
		{"/mnt/user/x", "", false},
		{"a//b", "", false},
	} {
		if err := ValidShareFolder(c.folder, c.storage); (err == nil) != c.ok {
			t.Errorf("ValidShareFolder(%q, %q) = %v, want ok=%v", c.folder, c.storage, err, c.ok)
		}
	}
}
