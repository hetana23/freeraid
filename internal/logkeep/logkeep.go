// Package logkeep saves warnings and errors on the array. The system log
// itself lives in RAM and is gone after a restart — just when it is needed.
package logkeep

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/auth"
	"github.com/freeraid/freeraid/internal/sysexec"
)

const (
	every    = time.Minute
	calm     = 6 * time.Hour // mere warnings wait this long, so that disks may sleep
	maxFile  = 2 << 20       // then a new file; one old one is kept
	maxLines = 5000          // while the array is not up
)

// Keeper reads the journal once a minute.
type Keeper struct {
	Path    string // on the array, e.g. /mnt/user/system/system.log
	RunFile string // in RAM: how far this boot's log was read
	Run     sysexec.Runner
	Logins  *auth.Logins // gets the SSH sign-ins

	mu     sync.Mutex
	cursor string
	lines  []string
	urgent bool
	saved  time.Time
}

type entry struct {
	Cursor   string          `json:"__CURSOR"`
	Time     string          `json:"__REALTIME_TIMESTAMP"`
	Priority string          `json:"PRIORITY"`
	Ident    string          `json:"SYSLOG_IDENTIFIER"`
	Message  json.RawMessage `json:"MESSAGE"`
}

// text: the journal gives unprintable messages as a list of bytes.
func (e entry) text() string {
	var s string
	if json.Unmarshal(e.Message, &s) == nil {
		return s
	}
	var n []int
	_ = json.Unmarshal(e.Message, &n)
	b := make([]byte, len(n))
	for i, x := range n {
		b[i] = byte(x)
	}
	return strings.ToValidUTF8(string(b), "?")
}

const stamp = "2006-01-02T15:04:05-07:00"

// reOwn is what freeraidd puts before its messages and the line says already.
var reOwn = regexp.MustCompile(`^time=\S+ level=\S+ (msg=)?`)

func (e entry) at() time.Time {
	us, _ := strconv.ParseInt(e.Time, 10, 64)
	return time.UnixMicro(us)
}

// line is "<time> <오류|경고|정보> <program>: <message>"; the web UI colors it.
func (e entry) line() string {
	level := "정보"
	if p, err := strconv.Atoi(e.Priority); err == nil && p <= 3 {
		level = "오류"
	} else if err == nil && p == 4 {
		level = "경고"
	}
	msg := e.text()
	if e.Ident == "freeraidd" {
		msg = reOwn.ReplaceAllString(msg, "")
	}
	return fmt.Sprintf("%s %s %s: %s", e.at().Format(stamp), level, e.Ident, strings.ReplaceAll(msg, "\n", " | "))
}

// Fields are the journal's fields Format needs.
const Fields = "--output-fields=PRIORITY,SYSLOG_IDENTIFIER,MESSAGE"

// Format makes readable lines of journalctl -o json.
func Format(out []byte) string {
	var lines []string
	for _, e := range parse(out) {
		lines = append(lines, e.line())
	}
	return strings.Join(lines, "\n")
}

func parse(out []byte) (es []entry) {
	for _, l := range bytes.Split(out, []byte("\n")) {
		var e entry
		if json.Unmarshal(l, &e) == nil && e.Cursor != "" {
			es = append(es, e)
		}
	}
	return es
}

var (
	reAccepted = regexp.MustCompile(`^Accepted \S+ for \S+ from (\S+) port`)
	reFailed   = regexp.MustCompile(`^(?:Failed \S+ for .* from|Connection (?:closed|reset) by authenticating user \S+) (\S+) port`)
)

// Start reads until ctx ends.
func (k *Keeper) Start(ctx context.Context) {
	k.saved = time.Now()
	if b, err := os.ReadFile(k.RunFile); err == nil {
		k.cursor = string(b) // freeraidd was restarted, not the machine
	} else {
		k.lines = append(k.lines, time.Now().Format(stamp)+" 정보 freeraid: 서버가 켜졌습니다")
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		k.Read(ctx)
		k.Save(false)
		select {
		case <-ctx.Done():
			k.Save(true)
			return
		case <-t.C:
		}
	}
}

// Read takes the new entries: warnings and worse, and sign-ins.
func (k *Keeper) Read(ctx context.Context) {
	k.mu.Lock()
	defer k.mu.Unlock()
	args := []string{"-b", "-o", "json", "--no-pager", "-q", Fields}
	if k.cursor != "" {
		args = append(args, "--after-cursor="+k.cursor)
	}
	// Matches of one field are alternatives, "+" starts another group.
	args = append(args, "PRIORITY=0", "PRIORITY=1", "PRIORITY=2", "PRIORITY=3", "PRIORITY=4", "+", "SYSLOG_FACILITY=4", "SYSLOG_FACILITY=10")
	res, err := k.Run(ctx, "journalctl", args...)
	if err != nil || res.ExitCode != 0 {
		return
	}
	for _, e := range parse(res.Output) {
		k.cursor = e.Cursor
		at, msg := e.at(), e.text()
		if strings.HasPrefix(e.Ident, "sshd") && k.Logins != nil {
			if m := reAccepted.FindStringSubmatch(msg); m != nil {
				k.Logins.Add(auth.Login{Time: at, Address: m[1], Via: "ssh", OK: true})
			} else if m := reFailed.FindStringSubmatch(msg); m != nil {
				k.Logins.Add(auth.Login{Time: at, Address: m[1], Via: "ssh"})
			}
		}
		p, err := strconv.Atoi(e.Priority)
		if err != nil || p > 4 {
			continue
		}
		k.urgent = k.urgent || p <= 3
		k.lines = append(k.lines, e.line())
	}
	if n := len(k.lines) - maxLines; n > 0 {
		k.lines = k.lines[n:]
	}
	_ = os.WriteFile(k.RunFile, []byte(k.cursor), 0o600)
}

// Save writes to the array: errors within a minute, warnings along with them
// or after some hours, and everything (now) before the array stops.
func (k *Keeper) Save(now bool) {
	if k.Logins != nil {
		k.Logins.Save()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.lines) == 0 || !now && !k.urgent && time.Since(k.saved) < calm {
		return
	}
	if _, err := os.Stat(filepath.Dir(k.Path)); k.Path == "" || err != nil {
		return // the array is not up
	}
	if i, err := os.Stat(k.Path); err == nil && i.Size() > maxFile {
		_ = os.Rename(k.Path, k.Path+".1")
	}
	f, err := os.OpenFile(k.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(k.lines, "\n") + "\n"); err != nil {
		return
	}
	_ = f.Sync()
	k.lines, k.urgent, k.saved = nil, false, time.Now()
}

// Tail returns the newest n lines, saved or not yet.
func (k *Keeper) Tail(n int) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	var all []string
	for _, p := range []string{k.Path + ".1", k.Path} {
		if b, err := os.ReadFile(p); err == nil {
			all = append(all, strings.Split(strings.TrimRight(string(b), "\n"), "\n")...)
		}
	}
	all = append(all, k.lines...)
	return strings.Join(all[max(0, len(all)-n):], "\n")
}
