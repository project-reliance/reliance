package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"reliance/internal/store"
)

type result struct {
	out    string
	err    string
	status int
}

func runArgs(stdin io.Reader, args ...string) result {
	var out, errs bytes.Buffer
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	status := run(args, stdin, &out, &errs)
	return result{out.String(), errs.String(), status}
}

func expect(t *testing.T, name string, got result, out string, status int) {
	t.Helper()
	if got.out != out || got.status != status {
		t.Fatalf("%s: status %d, output %q, want status %d, output %q; stderr %q", name, got.status, got.out, status, out, got.err)
	}
}

const usage = `{"problem":"usage"}` + "\n"

func TestUsage(t *testing.T) {
	for _, args := range [][]string{
		{"version", "--x", "1"},
		{"version", "extra"},
		{},
		{"stores", "check"},
		{"store"},
		{"store", "other"},
		{"Version"},
		// The worker mode is not a command: only main takes it.
		{"worker-linux-amd64-1"},
		{"worker-linux-amd64-1", "scope-module", "1000000", "65536", "536870912"},
	} {
		expect(t, fmt.Sprint(args), runArgs(nil, args...), usage, 2)
	}
}

func TestProblemRecords(t *testing.T) {
	tests := []struct {
		err    error
		record string
		status int
	}{
		{errEmptyStorePath, `{"problem":"usage"}`, 2},
		{fmt.Errorf("x: %w", store.ErrCannotMake), `{"problem":"cannot make a store here"}`, 2},
		{fmt.Errorf("x: %w", store.ErrNotAStore), `{"problem":"not a store"}`, 3},
		{fmt.Errorf("x: %w", store.ErrUnsafe), `{"problem":"store is not safe"}`, 3},
		{&store.LockedError{Holder: 4242, Known: true}, `{"holder":4242,"problem":"store is locked"}`, 3},
		{&store.LockedError{}, `{"holder":null,"problem":"store is locked"}`, 3},
		{fmt.Errorf("x: %w", store.ErrLocked), `{"holder":null,"problem":"store is locked"}`, 3},
		{fmt.Errorf("x: %w", store.ErrEvidenceMissing), `{"problem":"evidence missing"}`, 3},
		{errors.New("disk on fire"), `{"problem":"machine failure"}`, 4},
	}
	for _, tt := range tests {
		var out, errs bytes.Buffer
		status := emitProblem(&out, &errs, "test", tt.err)
		if out.String() != tt.record+"\n" || status != tt.status {
			t.Fatalf("%v: status %d, record %q, want %d, %q", tt.err, status, out.String(), tt.status, tt.record)
		}
	}
	// The records of section 4.6 with their sizes, line feed included.
	sizes := map[string]int{
		`{"problem":"usage"}`: 20, `{"problem":"cannot make a store here"}`: 39, `{"problem":"not a store"}`: 26,
		`{"problem":"store is not safe"}`: 32, `{"holder":4242,"problem":"store is locked"}`: 44,
		`{"holder":null,"problem":"store is locked"}`: 44, `{"problem":"evidence missing"}`: 31,
		`{"problem":"machine failure"}`: 30, `{"problem":"gate fault"}`: 25,
	}
	for record, size := range sizes {
		if len(record)+1 != size {
			t.Fatalf("%s has %d bytes", record, len(record)+1)
		}
	}
}

func TestPanicIsAGateFault(t *testing.T) {
	setClock(t, func() time.Time { panic("the clock broke") })
	dir := t.TempDir() + "/s"
	got := runArgs(nil, "store", "init", "--store", dir, "--kind", "experiment")
	expect(t, "a panic", got, `{"problem":"gate fault"}`+"\n", 5)
}

// failingWriter fails every write and counts the calls.
type failingWriter struct{ calls int }

func (w *failingWriter) Write([]byte) (int, error) {
	w.calls++
	return 0, errors.New("the output broke")
}

func TestOutputFailure(t *testing.T) {
	dir := newStore(t)
	w := &failingWriter{}
	var errs bytes.Buffer
	if status := run([]string{"store", "check", "--store", dir}, strings.NewReader(""), w, &errs); status != 4 {
		t.Fatalf("status %d", status)
	}
	if w.calls != 1 {
		t.Fatalf("%d writes to standard output", w.calls)
	}
	w = &failingWriter{}
	if status := run([]string{"version"}, strings.NewReader(""), w, &errs); status != 4 || w.calls != 1 {
		t.Fatalf("version: status %d, %d writes", status, w.calls)
	}
}

func TestDiagnosticEscapes(t *testing.T) {
	dir := t.TempDir() + "/a\x1bb"
	got := runArgs(nil, "store", "check", "--store", dir)
	expect(t, "a path with the byte 1B", got, `{"problem":"not a store"}`+"\n", 3)
	if strings.ContainsRune(got.err, 0x1b) || !strings.Contains(got.err, `a\x1bb`) {
		t.Fatalf("stderr %q", got.err)
	}
	got = runArgs(nil, "judge", "--scope", dir, "--tables", dir, "--coverage", dir)
	if strings.ContainsRune(got.err, 0x1b) || !strings.Contains(got.err, `a\x1bb`) {
		t.Fatalf("judge stderr %q", got.err)
	}
	for _, c := range []byte(got.err) {
		if (c < 0x20 || c > 0x7e) && c != '\n' {
			t.Fatalf("stderr holds the byte %02x", c)
		}
	}
}
