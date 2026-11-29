package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// overflowVariable makes the test binary overflow its stack after harden,
// in place of running the tests.
const overflowVariable = "RELIANCE_TEST_OVERFLOW"

func TestMain(m *testing.M) {
	if os.Getenv(overflowVariable) == "1" {
		if err := harden(); err != nil {
			fmt.Fprintln(os.Stderr, "harden:", err)
			os.Exit(3)
		}
		debug.SetMaxStack(1 << 20)
		os.Exit(recurse(0))
	}
	status := m.Run()
	if buildDir != "" {
		os.RemoveAll(buildDir)
	}
	os.Exit(status)
}

// buildDir holds the program that the tests build. TestMain removes it.
var buildDir string

// exampleRevision is the revision of the gate of the worked examples of
// docs/interface.md section 10. The program that the tests build carries it,
// so its records can be compared byte for byte with that section.
const exampleRevision = "d59e3c1c9774fd80242256ea9d79e14b626dc7db"

// builtProgram builds the program from the source in this directory, once
// for the test run, so that the tests never run the program of an earlier
// build.
var builtProgram = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "reliance-build-")
	if err != nil {
		return "", err
	}
	buildDir = dir
	path := filepath.Join(dir, "reliance")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags", "-X main.revision="+exampleRevision, "-o", path, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%v: %s", err, out)
	}
	return path, nil
})

// recurse calls itself without end and uses its result, so the compiler
// keeps every call.
//
//go:noinline
func recurse(n int) int {
	return recurse(n+1) + n
}

// cappedBuffer keeps at most its cap of bytes and drops the rest, so a child
// that writes much cannot fill memory.
type cappedBuffer struct {
	buf bytes.Buffer
	cap int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.cap - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func TestRuntimeFailureEndsBySignal(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), overflowVariable+"=1")
	var stdout bytes.Buffer
	stderr := &cappedBuffer{cap: 1 << 20}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	err := cmd.Run()
	if err == nil {
		t.Fatal("the child ended without an error")
	}
	status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok {
		t.Fatalf("no wait status: %v", err)
	}
	if !status.Signaled() || status.Signal() != syscall.SIGABRT || status.CoreDump() {
		t.Fatalf("signaled %v, signal %v, core dumped %v, exit status %d", status.Signaled(), status.Signal(), status.CoreDump(), status.ExitStatus())
	}
	if stdout.Len() != 0 {
		t.Fatalf("standard output %q", stdout.String())
	}
	if !strings.Contains(stderr.buf.String(), "stack overflow") {
		t.Fatalf("standard error does not name a stack overflow:\n%.2000s", stderr.buf.String())
	}
}

func TestOwnerOnlyFileMask(t *testing.T) {
	original := syscall.Umask(0)
	syscall.Umask(original)
	ownerOnlyFileMask()
	if got := syscall.Umask(original); got != 0o077 {
		t.Fatalf("the mask is %04o, want 0077", got)
	}
}

func TestStartUnderAnOpenMask(t *testing.T) {
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `umask 0000; exec "$0" "$@"`, path, "version")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &cappedBuffer{cap: 1 << 20}
	if err := cmd.Run(); err != nil {
		t.Fatalf("version under the mask 0000: %v", err)
	}
	out := stdout.String()
	if !strings.HasPrefix(out, `{"format":1,"go":"`) || !strings.HasSuffix(out, `,"version":"0.2.0-dev"}`+"\n") || strings.Count(out, "\n") != 1 {
		t.Fatalf("version under the mask 0000: %q", out)
	}
}

func TestHardenTwice(t *testing.T) {
	for i := range 2 {
		if err := harden(); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
}
