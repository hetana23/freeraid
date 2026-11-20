package snapraid

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseStatusAfterFirstSync(t *testing.T) {
	s := ParseStatus(sample(t, "status-synced.txt"))
	want := Status{Files: 6, NeverScrubbedPct: 100}
	if s != want {
		t.Errorf("got %+v, want %+v", s, want)
	}
}

func TestParseStatusAfterScrub(t *testing.T) {
	s := ParseStatus(sample(t, "status-scrubbed.txt"))
	want := Status{Files: 6, NeverScrubbedPct: 0}
	if s != want {
		t.Errorf("got %+v, want %+v", s, want)
	}
}

// Synthetic lines for situations not yet reproduced in the VM. Wording follows
// SnapRAID's status messages; replace with captured output when available.
func TestParseStatusTrouble(t *testing.T) {
	out := sample(t, "status-synced.txt")
	out = strings.Replace(out, "No sync is in progress.", "A sync is in progress. Run it again to complete it.", 1)
	out = strings.Replace(out, "No error detected.", "DANGER! In the array there are 3 errors!", 1)
	out = strings.Replace(out, "No rehash is in progress or needed.", "A rehash is needed.", 1)
	out = strings.Replace(out, "The oldest block was scrubbed 0 days ago, the median 0, the newest 0.",
		"The oldest block was scrubbed 41 days ago, the median 12, the newest 2.", 1)
	out = strings.Replace(out, "100% of the array is not scrubbed.", "37% of the array is not scrubbed.", 1)
	s := ParseStatus(out)
	want := Status{Files: 6, SyncInProgress: true, NeverScrubbedPct: 37, OldestScrubDays: 41, NewestScrubDays: 2, Errors: 3, RehashNeeded: true}
	if s != want {
		t.Errorf("got %+v, want %+v", s, want)
	}
}

func TestParseDiffClean(t *testing.T) {
	c := ParseDiff(sample(t, "diff-clean.txt"))
	if c.Equal != 6 || c.Pending() != 0 || len(c.Warnings) != 0 {
		t.Errorf("got %+v", c)
	}
}

func TestParseDiffChanges(t *testing.T) {
	c := ParseDiff(sample(t, "diff-changes.txt"))
	if c.Equal != 3 || c.Added != 1 || c.Removed != 1 || c.Updated != 1 || c.Moved != 1 || c.Pending() != 4 {
		t.Errorf("counts: %+v", c)
	}
	if len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "disk 'disk3'") ||
		!strings.Contains(c.Warnings[0], "timestamps.") {
		t.Errorf("warning not captured whole: %q", c.Warnings)
	}
}
