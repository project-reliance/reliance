package worker

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseChildArgs(t *testing.T) {
	good := []string{"scope-module", "1000000", "65536", "536870912"}
	cfg, ok := parseChildArgs(good)
	if !ok || cfg.role != RoleScopeModule || cfg.steps != 1000000 || cfg.valueBytes != 65536 || cfg.workerBytes != 536870912 || cfg.trap {
		t.Fatalf("%v: %+v, %v", good, cfg, ok)
	}
	for _, args := range [][]string{
		{"artifact", "1", "1", "1"},
		{"predicates", "9007199254740991", "65536", "68719476736"},
	} {
		if _, ok := parseChildArgs(args); !ok {
			t.Errorf("%v refused", args)
		}
	}
	for _, args := range wrongArgs {
		if _, ok := parseChildArgs(args); ok {
			t.Errorf("%v taken", args)
		}
	}
}

// wrongArgs are argument lists after the mode that every program refuses.
var wrongArgs = [][]string{
	{},
	{"scope-module", "1000000", "65536"},
	{"scope-module", "1000000", "65536", "536870912", "more"},
	{"other", "1000000", "65536", "536870912"},
	{"Scope-module", "1000000", "65536", "536870912"},
	{"scope-module", "0", "65536", "536870912"},
	{"scope-module", "01", "65536", "536870912"},
	{"scope-module", "+1", "65536", "536870912"},
	{"scope-module", "1e6", "65536", "536870912"},
	{"scope-module", "9007199254740992", "65536", "536870912"},
	{"scope-module", "1000000", "0", "536870912"},
	{"scope-module", "1000000", "65537", "536870912"},
	{"scope-module", "1000000", "65536", "0"},
	{"scope-module", "1000000", "65536", "68719476737"},
	{"scope-module", "1000000", "65536", ""},
}

func TestWrongArgumentsEndTheChild(t *testing.T) {
	p := mustPrograms(t)
	run := func(program string, args []string) {
		t.Helper()
		c := spawn(t, program, append([]string{modeArgument}, args...)...)
		if status := c.wait(t, 10*time.Second); status != exitRefused {
			t.Errorf("%v: exit status %d, want %d", args, status, exitRefused)
		}
		if out, _ := io.ReadAll(c.stdout); len(out) != 0 {
			t.Errorf("%v: standard output %q", args, out)
		}
		if lines := strings.Count(c.stderr.String(), "\n"); lines != 1 {
			t.Errorf("%v: %d lines on standard error: %q", args, lines, c.stderr)
		}
	}
	// The program started by hand with no further argument.
	run(p.gate, nil)
	for _, args := range wrongArgs {
		run(p.gate, args)
		run(p.test, args)
	}
	// Only a test program takes the argument that selects trap.
	run(p.gate, []string{"scope-module", "1000000", "65536", "536870912", trapArgument})
}

func TestChildBecomesReady(t *testing.T) {
	requireLandlock(t)
	p := mustPrograms(t)
	// The ready message is the frame of {"ready":"linux-amd64-1"}.
	want := "\x00\x00\x00\x19" + `{"ready":"linux-amd64-1"}`
	for _, program := range []string{p.gate, p.test} {
		for _, role := range []Role{RoleScopeModule, RoleArtifact, RolePredicates} {
			start := time.Now()
			c := spawn(t, program, defaultArgs(role)...)
			body := c.readFrame(t, 10*time.Second)
			if got := "\x00\x00\x00\x19" + string(body); got != want {
				t.Fatalf("%s: ready message %q, want %q", role, got, want)
			}
			t.Logf("%s: ready after %v", role, time.Since(start))
			if status := c.end(t, 5*time.Second); status != 0 {
				t.Fatalf("%s: exit status %d after the end of its input; standard error:\n%s", role, status, c.stderr)
			}
			if c.stderr.String() != "" {
				t.Fatalf("%s: standard error %q", role, c.stderr)
			}
		}
	}
}

// A child that cannot set its limits fails step 2: the hard limit of its
// address space is below what worker_bytes asks for, and a process without
// privileges cannot raise a hard limit.
func TestFailedStepEndsTheChild(t *testing.T) {
	p := mustPrograms(t)
	args := append([]string{"-c", `ulimit -v 33554432 && exec "$0" "$@"`, p.gate}, modeArgument, "artifact", "1000000", "65536", "68719476736")
	c := spawn(t, "/bin/sh", args...)
	if status := c.wait(t, 10*time.Second); status != exitRefused {
		t.Fatalf("exit status %d, want %d; standard error:\n%s", status, exitRefused, c.stderr)
	}
	if out, _ := io.ReadAll(c.stdout); len(out) != 0 {
		t.Fatalf("standard output %q", out)
	}
	want := "reliance worker: step 2 failed: the limit on the address space cannot be set: error number 1\n"
	if got := c.stderr.String(); got != want {
		t.Fatalf("standard error %q, want %q", got, want)
	}
}

// The kernel counts the address space in pages, so a worker_bytes below
// one page leaves a worker no room for any new mapping. Step 2 must fail
// on every machine, before the runtime of the worker needs a mapping.
func TestNoRoomForOnePageFailsStep2(t *testing.T) {
	p := mustPrograms(t)
	page := syscall.Getpagesize()
	for _, workerBytes := range []int{1, page - 1} {
		c := spawn(t, p.gate, modeArgument, "artifact", "1000000", "65536", strconv.Itoa(workerBytes))
		if status := c.wait(t, 10*time.Second); status != exitRefused {
			t.Fatalf("worker_bytes %d: exit status %d, want %d; standard error:\n%.2000s", workerBytes, status, exitRefused, c.stderr)
		}
		if out, _ := io.ReadAll(c.stdout); len(out) != 0 {
			t.Fatalf("worker_bytes %d: standard output %q", workerBytes, out)
		}
		want := fmt.Sprintf("reliance worker: step 2 failed: worker_bytes %d leaves no room for one page of %d bytes: error number 22\n", workerBytes, page)
		if got := c.stderr.String(); got != want {
			t.Fatalf("standard error %q, want %q", got, want)
		}
	}
}

// In a test program, trap makes the filter end the process at the first
// call that is not on its list. A ready child that waits for more than the
// one second after which the runtime would read its CPU limit again must
// still be there, and must end with status 0 at the end of its input.
func TestNoCallOutsideTheListWhileWaiting(t *testing.T) {
	requireLandlock(t)
	p := mustPrograms(t)
	c := spawn(t, p.test, append(defaultArgs(RoleArtifact), trapArgument)...)
	c.readFrame(t, 10*time.Second)
	time.Sleep(2500 * time.Millisecond)
	if status := c.end(t, 5*time.Second); status != 0 {
		t.Fatalf("exit status %d; standard error:\n%s", status, c.stderr)
	}
}
