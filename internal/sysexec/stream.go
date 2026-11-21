package sysexec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

// LineRunner runs a command and calls onLine for every output line as it
// arrives. Tests substitute a fake.
type LineRunner func(ctx context.Context, onLine func(string), name string, args ...string) (Result, error)

// Stream runs an allowed command, delivering stdout+stderr line by line.
// Carriage returns count as line ends, because progress meters redraw a
// single line with "\r".
//
// Cancelling ctx sends SIGINT first — SnapRAID then saves its progress so
// the next run resumes — and only kills the process if it has not exited
// after the grace period.
func Stream(ctx context.Context, onLine func(string), name string, args ...string) (Result, error) {
	if !allowed[name] {
		return Result{}, fmt.Errorf("%w: %s", ErrNotAllowed, name)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 2 * time.Minute

	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return Result{ExitCode: -1}, fmt.Errorf("%s: %w", name, err)
	}

	var all bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		sc.Split(scanLinesCR)
		for sc.Scan() {
			line := sc.Text()
			all.WriteString(line)
			all.WriteByte('\n')
			if onLine != nil {
				onLine(line)
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()

	err := cmd.Wait()
	pw.Close()
	<-done

	res := Result{Output: all.Bytes()}
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() != nil:
		res.ExitCode = -1
		if exitErr != nil || err != nil {
			return res, fmt.Errorf("%s: %w", name, ctx.Err())
		}
		return res, ctx.Err()
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	case err != nil:
		res.ExitCode = -1
		return res, fmt.Errorf("%s: %w", name, err)
	}
	return res, nil
}

// scanLinesCR splits on "\n", "\r\n" and lone "\r", dropping empty tokens.
func scanLinesCR(data []byte, atEOF bool) (advance int, token []byte, err error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			j := i + 1
			if b == '\r' && j < len(data) && data[j] == '\n' {
				j++
			} else if b == '\r' && j == len(data) && !atEOF {
				return 0, nil, nil // need more data to know if "\n" follows
			}
			if i == 0 {
				return j, nil, nil
			}
			return j, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
