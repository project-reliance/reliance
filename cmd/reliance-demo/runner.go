package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"sync"
	"syscall"
	"time"
)

// Runner starts a program as an account. The driver runs every program of
// the story through it, so a test can play the whole story in one process
// with a fake.
type Runner interface {
	Start(account, program string, args []string) (*Process, error)
}

// Process is a started program.
type Process struct {
	Stdin  io.WriteCloser
	Stdout io.Reader
	// Wait waits until the program has ended and gives its exit status and
	// what it wrote on standard error. A program stopped by a signal has
	// the status -1. Wait may be called more than once.
	Wait func() (status int, stderr string)
	// Kill stops the program at once.
	Kill func()
}

// The programs of the story, as setup installs them.
const (
	sudoPath        = "/usr/bin/sudo"
	relianceProgram = "/opt/reliance/bin/reliance"
	mcpProgram      = "/opt/reliance/bin/reliance-mcp"
)

// maxStderr is the most bytes of standard error that the driver keeps of
// one program.
const maxStderr = 64 << 10

// sudoRunner runs each program with "sudo -n -u ACCOUNT PROGRAM ARGS" as
// the administrator. The program gets a new session with no terminal, so
// sudo never puts a terminal between the driver and the program, and only
// PATH and the C locale in its environment.
type sudoRunner struct{}

func (sudoRunner) Start(account, program string, args []string) (*Process, error) {
	if !isAccountName(account) || !path.IsAbs(program) {
		return nil, fmt.Errorf("the account %q or the program %q cannot be run", account, program)
	}
	cmd := exec.Command(sudoPath, append([]string{"-n", "-u", account, program}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = 5 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errs := &limitedBuffer{limit: maxStderr}
	cmd.Stderr = errs
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var once sync.Once
	status := -1
	wait := func() (int, string) {
		once.Do(func() {
			err := cmd.Wait()
			var exit *exec.ExitError
			switch {
			case err == nil:
				status = 0
			case errors.As(err, &exit):
				status = exit.ExitCode()
			}
		})
		return status, errs.String()
	}
	// The whole session is stopped: sudo and the program it started.
	kill := func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return &Process{Stdin: stdin, Stdout: stdout, Wait: wait, Kill: kill}, nil
}

// isAccountName reports whether s is an account name of the kind the
// story uses: a lowercase letter, then lowercase letters, digits and "-".
func isAccountName(s string) bool {
	if s == "" || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// limitedBuffer keeps at most limit bytes. Two goroutines may use it.
type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// output reads what a program writes, in a goroutine of its own, so the
// driver can wait for it with a deadline and never hangs on a program
// that stops writing.
type output struct {
	chunks <-chan []byte
	buf    []byte
	ended  bool
}

func newOutput(r io.Reader) *output {
	ch := make(chan []byte, 16)
	go func() {
		defer close(ch)
		buf := make([]byte, 64<<10)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				ch <- bytes.Clone(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	return &output{chunks: ch}
}

// errDeadline is the error of a wait that passed its deadline.
var errDeadline = errors.New("no answer within the deadline")

// more waits for the next bytes until the deadline. It gives false when
// the output has ended.
func (o *output) more(timer <-chan time.Time) (bool, error) {
	if o.ended {
		return false, nil
	}
	select {
	case chunk, ok := <-o.chunks:
		if !ok {
			o.ended = true
			return false, nil
		}
		o.buf = append(o.buf, chunk...)
		return true, nil
	case <-timer:
		return false, errDeadline
	}
}

// line gives the next line without its line feed. A line longer than
// limit, the end of the output, or the deadline is an error.
func (o *output) line(deadline time.Duration, limit int) ([]byte, error) {
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	for {
		if i := bytes.IndexByte(o.buf, '\n'); i >= 0 {
			line := o.buf[:i]
			o.buf = o.buf[i+1:]
			return line, nil
		}
		if len(o.buf) > limit {
			return nil, fmt.Errorf("a line has more than %d bytes", limit)
		}
		got, err := o.more(timer.C)
		if err != nil {
			return nil, err
		}
		if !got {
			return nil, errors.New("the program ended before it answered")
		}
	}
}

// rest gives everything until the output ends, at most limit bytes.
func (o *output) rest(deadline time.Duration, limit int) ([]byte, error) {
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	for {
		if len(o.buf) > limit {
			return nil, fmt.Errorf("the program wrote more than %d bytes", limit)
		}
		got, err := o.more(timer.C)
		if err != nil {
			return nil, err
		}
		if !got {
			data := o.buf
			o.buf = nil
			return data, nil
		}
	}
}

// drain reads and drops what is left, so the reading goroutine ends.
func (o *output) drain() {
	go func() {
		for range o.chunks {
		}
	}()
}

// writeWithin writes data, and kills the program when the write does not
// finish within the deadline, so a program that stops reading cannot hold
// the driver.
func writeWithin(p *Process, data []byte, deadline time.Duration) error {
	done := make(chan error, 1)
	go func() {
		_, err := p.Stdin.Write(data)
		done <- err
	}()
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		p.Kill()
		return errDeadline
	}
}

// waitWithin waits for the program to end, and kills it when it has not
// ended by the deadline.
func waitWithin(p *Process, deadline time.Duration) (status int, stderr string, err error) {
	type result struct {
		status int
		stderr string
	}
	done := make(chan result, 1)
	go func() {
		s, e := p.Wait()
		done <- result{s, e}
	}()
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.status, r.stderr, nil
	case <-timer.C:
		p.Kill()
	}
	// A killed program ends at once; a program that does not is left
	// behind rather than holding the driver.
	select {
	case r := <-done:
		return r.status, r.stderr, errDeadline
	case <-time.After(10 * time.Second):
		return -1, "", errDeadline
	}
}
