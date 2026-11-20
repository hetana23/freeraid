package snapraid

import (
	"regexp"
	"strconv"
	"strings"
)

// Status is what freeRaid needs from `snapraid status`.
type Status struct {
	Files            int  // files known to SnapRAID
	SyncInProgress   bool // an interrupted sync must be resumed
	NeverScrubbedPct int  // share of the array never scrubbed (0 when fully scrubbed once)
	OldestScrubDays  int
	NewestScrubDays  int
	Errors           int // blocks with errors; > 0 means data needs `fix`
	RehashNeeded     bool
}

var (
	reScrubAge    = regexp.MustCompile(`oldest block was scrubbed (\d+) days ago, the median \d+, the newest (\d+)`)
	reNotScrubbed = regexp.MustCompile(`(\d+)% of the array is not scrubbed`)
	reErrors      = regexp.MustCompile(`(?i)there (?:are|is) (\d+) errors?`)
	reTotalRow    = regexp.MustCompile(`^\s*(\d+)\s+\d+\s+\d+\s+[-\d.]+\s+\d+\s+\d+\s+\d+%\s*$`)
)

// ParseStatus reads `snapraid status` output. Unknown lines are ignored so a
// newer SnapRAID with extra lines still parses; anything that looks like
// trouble but isn't understood is treated conservatively by the caller.
func ParseStatus(out string) Status {
	var s Status
	afterSeparator := false
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "-----"):
			afterSeparator = true
		case afterSeparator && reTotalRow.MatchString(line):
			s.Files, _ = strconv.Atoi(reTotalRow.FindStringSubmatch(line)[1])
			afterSeparator = false
		case reScrubAge.MatchString(t):
			m := reScrubAge.FindStringSubmatch(t)
			s.OldestScrubDays, _ = strconv.Atoi(m[1])
			s.NewestScrubDays, _ = strconv.Atoi(m[2])
		case reNotScrubbed.MatchString(t):
			s.NeverScrubbedPct, _ = strconv.Atoi(reNotScrubbed.FindStringSubmatch(t)[1])
		case strings.Contains(t, "sync is in progress") && !strings.HasPrefix(t, "No sync"):
			s.SyncInProgress = true
		case strings.Contains(t, "rehash") && !strings.HasPrefix(t, "No rehash"):
			s.RehashNeeded = true
		case reErrors.MatchString(t):
			s.Errors, _ = strconv.Atoi(reErrors.FindStringSubmatch(t)[1])
		}
	}
	return s
}

// Changes is what changed since the last sync (`snapraid diff`).
type Changes struct {
	Equal, Added, Removed, Updated, Moved, Copied, Restored int
	// Warnings are SnapRAID's own alarms, e.g. all files of a disk missing —
	// the situation where a blind sync would destroy the ability to recover.
	Warnings []string
}

// Pending reports whether anything is unprotected until the next sync.
func (c Changes) Pending() int {
	return c.Added + c.Removed + c.Updated + c.Moved + c.Copied + c.Restored
}

var reCount = regexp.MustCompile(`^\s*(\d+)\s+(equal|added|removed|updated|moved|copied|restored)\s*$`)

// ParseDiff reads `snapraid diff` output (exit status 2 means "differences").
func ParseDiff(out string) Changes {
	var c Changes
	var warn []string
	inWarning := false
	for _, line := range strings.Split(out, "\n") {
		if m := reCount.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			switch m[2] {
			case "equal":
				c.Equal = n
			case "added":
				c.Added = n
			case "removed":
				c.Removed = n
			case "updated":
				c.Updated = n
			case "moved":
				c.Moved = n
			case "copied":
				c.Copied = n
			case "restored":
				c.Restored = n
			}
			inWarning = false
			continue
		}
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "WARNING!"):
			inWarning = true
			warn = append(warn, strings.TrimSpace(strings.TrimPrefix(t, "WARNING!")))
		case inWarning && t != "":
			warn[len(warn)-1] += " " + t
		}
	}
	c.Warnings = warn
	return c
}
