package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// closedReader gives the write end of a pipe whose read end is closed, so
// every write to it fails.
func closedReader(t *testing.T) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return w
}

// runClosed runs the built program with one of its output streams as a pipe
// that nobody reads. It gives what the other stream holds and the wait
// status of the process.
func runClosed(t *testing.T, closeStdout bool, stdin string, args ...string) (string, syscall.WaitStatus) {
	t.Helper()
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(stdin)
	w := closedReader(t)
	other := &cappedBuffer{cap: 1 << 20}
	if closeStdout {
		cmd.Stdout, cmd.Stderr = w, other
	} else {
		cmd.Stdout, cmd.Stderr = other, w
	}
	if err := cmd.Start(); err != nil {
		w.Close()
		t.Fatalf("start %v: %v", args, err)
	}
	w.Close()
	err = cmd.Wait()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run %v: %v", args, err)
	}
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok {
		t.Fatalf("run %v: no wait status", args)
	}
	return other.buf.String(), status
}

func TestClosedStandardOutput(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	tests := []struct {
		name  string
		stdin string
		args  []string
	}{
		{"version", "", []string{"version"}},
		{"judge on the stream of section 13.7", stream(t), []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "204"}},
	}
	for _, tt := range tests {
		_, status := runClosed(t, true, tt.stdin, tt.args...)
		if status.Signaled() {
			t.Fatalf("%s: ended by the signal %v", tt.name, status.Signal())
		}
		if !status.Exited() || status.ExitStatus() != 4 {
			t.Fatalf("%s: exit status %d, want 4", tt.name, status.ExitStatus())
		}
	}
}

func TestClosedStandardError(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	tests := []struct {
		name   string
		stdin  string
		args   []string
		status int
		check  func(out string) bool
	}{
		{"a command that is not known", "", []string{"unknown"}, 2,
			func(out string) bool { return out == usage }},
		{"version", "", []string{"version"}, 0,
			func(out string) bool {
				return strings.HasPrefix(out, `{"format":1,"go":"`) && strings.HasSuffix(out, `,"version":"0.2.0-dev"}`+"\n") && strings.Count(out, "\n") == 1
			}},
		{"judge on a line that is not a document", "{{{", []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov}, 0,
			func(out string) bool { return out == `{"verdict":"malformed"}`+"\n" }},
		{"judge on the one byte of a line feed", "\n", []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov}, 0,
			func(out string) bool { return out == `{"verdict":"malformed"}`+"\n" }},
		{"judge with a byte limit of 0", "", []string{"judge", "--max-bytes", "0"}, 2,
			func(out string) bool { return out == usage }},
		{"judge with the files and a byte limit of 0", "", []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "0"}, 2,
			func(out string) bool { return out == usage }},
	}
	for _, tt := range tests {
		out, status := runClosed(t, false, tt.stdin, tt.args...)
		if status.Signaled() {
			t.Fatalf("%s: ended by the signal %v", tt.name, status.Signal())
		}
		if status.ExitStatus() != tt.status || !tt.check(out) {
			t.Fatalf("%s: exit status %d, output %q", tt.name, status.ExitStatus(), out)
		}
	}
}

// The version record on a closed standard error is the same record as on
// a working one.
func TestClosedStandardErrorKeepsTheRecord(t *testing.T) {
	want, status := runBuilt(t, "", "version")
	if status != 0 {
		t.Fatalf("version: exit status %d", status)
	}
	got, ws := runClosed(t, false, "", "version")
	if ws.ExitStatus() != 0 || !bytes.Equal([]byte(got), []byte(want)) {
		t.Fatalf("version: exit status %d, output %q, want %q", ws.ExitStatus(), got, want)
	}
}
