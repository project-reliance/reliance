package worker

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	status := m.Run()
	if buildDir != "" {
		os.RemoveAll(buildDir)
	}
	os.Exit(status)
}

// programs are the programs that the tests start as workers. Both are built
// from the source of this module without cgo, as the gate is built. The
// test program also has the tag that makes it a test program.
type programs struct {
	gate, test string
}

// buildDir holds the built programs. TestMain removes it.
var buildDir string

var builtPrograms = sync.OnceValues(func() (programs, error) {
	dir, err := os.MkdirTemp("", "reliance-worker-")
	if err != nil {
		return programs{}, err
	}
	buildDir = dir
	p := programs{gate: filepath.Join(dir, "reliance"), test: filepath.Join(dir, "reliance-test")}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	for _, b := range []struct {
		path string
		tags []string
	}{{p.gate, nil}, {p.test, []string{"-tags", "reliance_test_worker"}}} {
		args := append([]string{"build", "-trimpath"}, b.tags...)
		args = append(args, "-o", b.path, "reliance/cmd/reliance")
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			return programs{}, fmt.Errorf("go %v: %v: %s", args, err, out)
		}
	}
	return p, nil
})

func mustPrograms(t *testing.T) programs {
	t.Helper()
	p, err := builtPrograms()
	if err != nil {
		t.Fatalf("build the programs: %v", err)
	}
	return p
}

// requireLandlock fails the test when the kernel cannot restrict a worker.
// Such a machine cannot run the gate's code at all, so the test must not
// pass there, and it must not be skipped either.
func requireLandlock(t *testing.T) {
	t.Helper()
	version, _, e := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, 1)
	if e != 0 {
		t.Fatalf("this machine cannot restrict a worker: the kernel offers no Landlock (error number %d)", int(e))
	}
	if version < landlockFirstVersion {
		t.Fatalf("this machine cannot restrict a worker: the kernel offers Landlock version %d, below %d", version, landlockFirstVersion)
	}
}

// cappedBuffer keeps at most its cap of bytes and drops the rest, so a
// child that writes much cannot fill memory.
type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	cap int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.cap - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// process is a program that a test started with three pipes and an empty
// environment, as the parent starts a worker.
type process struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *os.File
	stderr *cappedBuffer
	done   chan struct{}
}

// spawn starts the program. A cleanup ends it and waits for it, so no
// process is left behind when a test fails.
func spawn(t *testing.T, program string, args ...string) *process {
	t.Helper()
	cmd := exec.Command(program, args...)
	cmd.Env = []string{}
	// The test keeps its own ends of the pipes, so that it can still read
	// what a child wrote after the child has ended.
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, stdin: inWrite, stdout: outRead, stderr: &cappedBuffer{cap: 1 << 16}, done: make(chan struct{})}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inRead, outWrite, p.stderr
	err = cmd.Start()
	inRead.Close()
	outWrite.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { outRead.Close() })
	go func() {
		cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		p.stdin.Close()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-p.done
		}
	})
	return p
}

// readFrame reads one message within the time.
func (p *process) readFrame(t *testing.T, within time.Duration) []byte {
	t.Helper()
	p.stdout.SetReadDeadline(time.Now().Add(within))
	var header [frameHeader]byte
	if _, err := io.ReadFull(p.stdout, header[:]); err != nil {
		t.Fatalf("read the length of a message: %v; standard error:\n%s", err, p.stderr)
	}
	n := binary.BigEndian.Uint32(header[:])
	if n > 1<<24 {
		t.Fatalf("a message of %d bytes", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(p.stdout, body); err != nil {
		t.Fatalf("read a message of %d bytes: %v", n, err)
	}
	return body
}

// end closes the standard input of the process and gives its exit status
// once it has ended. It fails the test when the process does not end
// within the time.
func (p *process) end(t *testing.T, within time.Duration) int {
	t.Helper()
	p.stdin.Close()
	return p.wait(t, within)
}

// wait gives the exit status once the process has ended by itself.
func (p *process) wait(t *testing.T, within time.Duration) int {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(within):
		t.Fatalf("the process did not end within %v; standard error:\n%s", within, p.stderr)
	}
	status, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok {
		t.Fatal("no wait status")
	}
	if status.Signaled() {
		return -int(status.Signal())
	}
	return status.ExitStatus()
}

// defaultArgs are the arguments of a worker under the default profile.
func defaultArgs(role Role) []string {
	return []string{modeArgument, string(role), "1000000", "65536", "536870912"}
}
