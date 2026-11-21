package sysexec

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestScanLinesCR(t *testing.T) {
	in := "Syncing...\r0%, 0 MB\r81%, 676 MB, 120 MB/s\r\n100% completed\nEverything OK\n\nlast"
	sc := bufio.NewScanner(strings.NewReader(in))
	sc.Split(scanLinesCR)
	var got []string
	for sc.Scan() {
		got = append(got, sc.Text())
	}
	want := []string{"Syncing...", "0%, 0 MB", "81%, 676 MB, 120 MB/s", "100% completed", "Everything OK", "last"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStreamRejectsUnlisted(t *testing.T) {
	if _, err := Stream(context.Background(), nil, "bash", "-c", "true"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("err = %v", err)
	}
}

// allowForTest temporarily permits an extra executable.
func allowForTest(t *testing.T, name string) {
	t.Helper()
	allowed[name] = true
	t.Cleanup(func() { delete(allowed, name) })
}

func TestStreamDeliversLinesAndExitCode(t *testing.T) {
	allowForTest(t, "sh")
	var lines []string
	res, err := Stream(context.Background(), func(l string) { lines = append(lines, l) },
		"sh", "-c", `printf 'a\r10%%\r50%%\nb\n' ; echo err >&2; exit 2`)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 || strings.Join(lines, "|") != "a|10%|50%|b|err" {
		t.Errorf("exit=%d lines=%q", res.ExitCode, lines)
	}
}

// Cancelling must send SIGINT (so SnapRAID can save its state), not SIGKILL.
func TestStreamCancelSendsInterrupt(t *testing.T) {
	allowForTest(t, "sh")
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	var lines []string
	go func() { <-started; cancel() }()
	res, err := Stream(ctx, func(l string) {
		lines = append(lines, l)
		if l == "running" {
			close(started)
		}
	}, "sh", "-c", `trap 'echo saved-on-int; exit 130' INT; echo running; while :; do sleep 0.05; done`)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(string(res.Output), "saved-on-int") {
		t.Errorf("process did not get SIGINT; output %q", res.Output)
	}
}
