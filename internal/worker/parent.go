package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// Limits are the settings of the profile that the parent and the child need.
type Limits struct {
	Steps       uint64
	ValueBytes  int
	WorkerBytes uint64
	CallTime    time.Duration
}

// ErrUnavailable is given when a worker cannot be started restricted.
var ErrUnavailable = errors.New("workers unavailable")

// ErrNoResult is given when a load or a call had no result.
var ErrNoResult = errors.New("no result")

// program is the file from which the parent starts a worker: the program
// of the parent itself. Tests start other programs.
var program = "/proc/self/exe"

// extraArgs follow the four arguments of a worker. Only tests set them,
// for a test program or for a fake child.
var extraArgs []string

// now is the clock of the time limits. Its values carry the clock that
// never jumps. Tests replace it.
var now = time.Now

// readyTime is how long the parent waits for a worker to say that it is
// ready (interface section 7.3). Tests shorten it.
var readyTime = 10 * time.Second

// stopTime is how long Stop waits for a worker to end by itself before it
// kills the worker.
const stopTime = 2 * time.Second

// stderrBytes is the most bytes of the standard error of a worker that
// the parent keeps.
const stderrBytes = 65536

// commandEnd is the error when the context of the command ended before the
// result: its deadline passed, or it was cancelled. It wraps the error of
// the work, ErrUnavailable or ErrNoResult, and the error of the context.
type commandEnd struct {
	base, cause error
}

func (e *commandEnd) Error() string {
	return e.base.Error() + ": the time limit of the command was reached: " + e.cause.Error()
}

func (e *commandEnd) Unwrap() []error { return []error{e.base, e.cause} }

// CommandTimeUp tells whether an error came from the end of the context of
// the command, which came before the result. Such an error also wraps the
// error of the context, such as context.DeadlineExceeded.
func CommandTimeUp(err error) bool {
	var e *commandEnd
	return errors.As(err, &e)
}

// Worker is one worker process seen from the parent. Its methods may be
// called from several goroutines; the requests go to the worker one at a
// time.
type Worker struct {
	lim Limits
	cmd *exec.Cmd

	toChild   *os.File // the standard input of the worker
	fromChild *os.File // the standard output of the worker
	errFrom   *os.File // the standard error of the worker

	mu     sync.Mutex // held during a request and its reply
	next   int64      // the number of the last request
	broken atomic.Bool

	stopOnce sync.Once
	killed   bool // Stop killed the worker because it did not end in time

	stderrMu   sync.Mutex
	stderr     []byte
	stderrDone chan struct{}
}

// Start starts one worker and waits until it is ready, for at most 10
// seconds. An error wraps ErrUnavailable.
func Start(ctx context.Context, role Role, lim Limits) (*Worker, error) {
	if !role.known() || lim.Steps < 1 || lim.Steps > maxSteps || lim.ValueBytes < 1 || lim.ValueBytes > maxValueBytes ||
		lim.WorkerBytes < 1 || lim.WorkerBytes > maxWorkerBytes || lim.CallTime <= 0 {
		return nil, fmt.Errorf("%w: the role or a limit is not one that a worker takes", ErrUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return nil, &commandEnd{ErrUnavailable, err}
	}
	start := now()
	w, err := spawnWorker(role, lim)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	ready := readyBody()
	body, err := w.talk(ctx, start, readyTime, nil, len(ready), ErrUnavailable)
	if err == nil && !bytes.Equal(body, ready) {
		err = fmt.Errorf("%w: the worker said %q, not that it is ready", ErrUnavailable, body)
	}
	if err != nil {
		w.Stop()
		return nil, fmt.Errorf("%w; %s", err, w.ending())
	}
	return w, nil
}

// endingBytes is the most bytes of the standard error of a worker that an
// error shows.
const endingBytes = 4096

// ending says how the worker process ended, and shows the first bytes of
// its standard error, escaped. So an error of a start or a call that had
// no reply tells why. It is called after Stop, when the process has been
// waited for and its standard error is complete.
func (w *Worker) ending() string {
	var how string
	status, ok := syscall.WaitStatus(0), false
	if w.cmd.ProcessState != nil {
		status, ok = w.cmd.ProcessState.Sys().(syscall.WaitStatus)
	}
	switch {
	case !ok:
		how = "how the worker ended is not known"
	case status.Signaled() && w.killed:
		how = fmt.Sprintf("the parent ended the worker by the signal %d (%v), because it did not end within %v after it was stopped", int(status.Signal()), status.Signal(), stopTime)
	case status.Signaled():
		how = fmt.Sprintf("the worker was ended by the signal %d (%v)", int(status.Signal()), status.Signal())
	default:
		how = fmt.Sprintf("the worker ended with exit status %d", status.ExitStatus())
	}
	text := w.Stderr()
	switch {
	case len(text) == 0:
		return how + ", and its standard error is empty"
	case len(text) > endingBytes:
		return fmt.Sprintf("%s, and the first %d bytes of its standard error are %s", how, endingBytes, escapeText(text[:endingBytes]))
	}
	return how + ", and its standard error is " + escapeText(text)
}

// escapeText puts the bytes between double quotes. Every byte that is not
// printable ASCII, the backslash and the double quote are written as \x
// and two hex digits, so the text cannot change the line it is shown in.
func escapeText(b []byte) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, len(b)+2)
	out = append(out, '"')
	for _, c := range b {
		if c >= 0x20 && c <= 0x7e && c != '\\' && c != '"' {
			out = append(out, c)
			continue
		}
		out = append(out, '\\', 'x', hexDigits[c>>4], hexDigits[c&0xf])
	}
	return string(append(out, '"'))
}

// spawnWorker starts the program in worker mode with an empty environment
// and three pipes, and with no other descriptor.
func spawnWorker(role Role, lim Limits) (*Worker, error) {
	args := []string{program, modeArgument, string(role),
		strconv.FormatUint(lim.Steps, 10), strconv.Itoa(lim.ValueBytes), strconv.FormatUint(lim.WorkerBytes, 10)}
	cmd := &exec.Cmd{Path: program, Args: append(args, extraArgs...), Env: []string{}}
	var ends [6]*os.File
	for i := 0; i < len(ends); i += 2 {
		r, w, err := os.Pipe()
		if err != nil {
			for _, f := range ends[:i] {
				f.Close()
			}
			return nil, err
		}
		ends[i], ends[i+1] = r, w
	}
	inRead, inWrite, outRead, outWrite, errRead, errWrite := ends[0], ends[1], ends[2], ends[3], ends[4], ends[5]
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inRead, outWrite, errWrite
	err := cmd.Start()
	// The worker has its own copies of its ends now.
	inRead.Close()
	outWrite.Close()
	errWrite.Close()
	if err != nil {
		inWrite.Close()
		outRead.Close()
		errRead.Close()
		return nil, err
	}
	w := &Worker{lim: lim, cmd: cmd, toChild: inWrite, fromChild: outRead, errFrom: errRead, stderrDone: make(chan struct{})}
	go w.readStderr()
	return w, nil
}

// readStderr reads the standard error of the worker until it ends. It
// keeps the first bytes and drops the rest, so the worker never waits for
// the parent and cannot fill its memory.
func (w *Worker) readStderr() {
	defer close(w.stderrDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := w.errFrom.Read(buf)
		w.stderrMu.Lock()
		if room := stderrBytes - len(w.stderr); room > 0 {
			w.stderr = append(w.stderr, buf[:min(n, room)]...)
		}
		w.stderrMu.Unlock()
		if err != nil {
			return
		}
	}
}

// Stderr gives the first 65,536 bytes that the worker wrote to its
// standard error. After Stop, it has everything that the worker wrote.
func (w *Worker) Stderr() []byte {
	w.stderrMu.Lock()
	defer w.stderrMu.Unlock()
	return bytes.Clone(w.stderr)
}

// Stop ends the worker and waits for it. It is safe to call twice.
//
// It closes the standard input of the worker, which then ends at once, and
// the standard output, so a worker that writes does not wait. After 2
// seconds it kills the worker. It always waits for the worker.
func (w *Worker) Stop() {
	w.stopOnce.Do(func() {
		w.broken.Store(true)
		w.toChild.Close()
		w.fromChild.Close()
		exited := make(chan struct{})
		go func() {
			w.cmd.Wait()
			close(exited)
		}()
		timer := time.NewTimer(stopTime)
		select {
		case <-exited:
		case <-timer.C:
			w.killed = true
			w.cmd.Process.Kill()
			<-exited
		}
		timer.Stop()
		// The worker has ended, so its standard error ends as well. The
		// read gives up after a second all the same, in case another
		// process still holds the other end.
		w.errFrom.SetReadDeadline(time.Now().Add(time.Second))
		<-w.stderrDone
		w.errFrom.Close()
	})
}

// talk writes a request, when there is one, and reads one message, under
// one time limit. The limit starts at start and lasts limit, or ends with
// the context, whichever comes first, also while a write waits. A message
// counts when it is complete before the limit. An error wraps base, and
// also the error of the context when the context ended first.
func (w *Worker) talk(ctx context.Context, start time.Time, limit time.Duration, frame []byte, max int, base error) ([]byte, error) {
	deadline, commandFirst := start.Add(limit), false
	// When both end at the same moment, the limit of the command counts.
	if d, ok := ctx.Deadline(); ok && !d.After(deadline) {
		deadline, commandFirst = d, true
	}
	w.toChild.SetWriteDeadline(deadline)
	w.fromChild.SetReadDeadline(deadline)
	// When the context ends, the waiting write or read ends at once.
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		past := time.Unix(1, 0)
		w.toChild.SetWriteDeadline(past)
		w.fromChild.SetReadDeadline(past)
		close(fired)
	})
	defer func() {
		if !stop() {
			<-fired
		}
	}()
	var err error
	if frame != nil {
		_, err = w.toChild.Write(frame)
	}
	var body []byte
	if err == nil {
		body, err = readFrame(w.fromChild, max)
	}
	if err == nil && moreBytes(w.fromChild) {
		err = unusable("more bytes follow the message")
	}
	if err == nil {
		return body, nil
	}
	if cause := contextEnd(ctx, err, commandFirst, deadline); cause != nil {
		return nil, &commandEnd{base, cause}
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return nil, fmt.Errorf("%w: the time limit of %v passed", base, limit)
	}
	return nil, fmt.Errorf("%w: %v", base, err)
}

// contextEnd gives the error of the context when the context ended before
// the time limit of the work, and nil otherwise.
func contextEnd(ctx context.Context, err error, commandFirst bool, deadline time.Time) error {
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return nil
	}
	cause := ctx.Err()
	if commandFirst {
		// The deadline was the one of the command. Its own timer may not
		// have fired yet.
		if cause == nil {
			cause = context.DeadlineExceeded
		}
		return cause
	}
	// The limit of the work had not passed yet, so the context ended the
	// wait.
	if now().Before(deadline) {
		return cause
	}
	return nil
}

// moreBytes tells whether the worker has written more bytes after a
// complete message, without waiting for any. The parent sends no request
// before the reply to the one before is complete, so such bytes are a
// second reply or a longer one.
func moreBytes(f *os.File) bool {
	rc, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var n int
	var b [1]byte
	rc.Read(func(fd uintptr) bool {
		n, _ = syscall.Read(int(fd), b[:])
		return true
	})
	return n > 0
}

// errStopped is the error of every request to a worker that was stopped.
var errStopped = fmt.Errorf("%w: the worker was stopped", ErrNoResult)

// request sends one request and gives the body of the reply and the number
// of the request. After any error the worker is stopped.
func (w *Worker) request(ctx context.Context, build func(id int64) format.Value) ([]byte, int64, error) {
	if w.broken.Load() {
		return nil, 0, errStopped
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.broken.Load() {
		return nil, 0, errStopped
	}
	if err := ctx.Err(); err != nil {
		w.Stop()
		return nil, 0, &commandEnd{ErrNoResult, err}
	}
	// The time limit of the call starts before the parent begins to write
	// the request.
	start := now()
	w.next++
	id := w.next
	frame := appendFrame(nil, format.Canonical(build(id)))
	body, err := w.talk(ctx, start, w.lim.CallTime, frame, maxReplyBytes(w.lim.ValueBytes), ErrNoResult)
	if err != nil {
		w.Stop()
		return nil, 0, fmt.Errorf("%w; %s", err, w.ending())
	}
	return body, id, nil
}

// unusableReply stops the worker after a reply that cannot be used.
func (w *Worker) unusableReply(err error) error {
	w.Stop()
	return fmt.Errorf("%w: %v", ErrNoResult, err)
}

// Load sends the source and the needed functions. It gives a
// *dialect.LoadError when the source does not load, and an error that wraps
// ErrNoResult when the load had no result.
//
// A source that is not valid UTF-8 does not load at the step text, and is
// not sent. The caller tests the size of a source before.
func (w *Worker) Load(ctx context.Context, source []byte, needs []dialect.Need) error {
	if !utf8.Valid(source) {
		return &dialect.LoadError{Step: "text", Message: "the source is not valid UTF-8"}
	}
	for _, n := range needs {
		if !dialect.IsFunctionName(n.Name) || n.Params < 0 {
			return w.unusableReply(fmt.Errorf("the need %q with %d parameters cannot be sent", n.Name, n.Params))
		}
	}
	body, id, err := w.request(ctx, func(id int64) format.Value { return loadRequest(id, source, needs) })
	if err != nil {
		return err
	}
	lerr, err := parseLoadReply(body, id)
	if err != nil {
		return w.unusableReply(err)
	}
	if lerr != nil {
		return lerr
	}
	return nil
}

// Call runs one function. bytes is the canonical text of the value when the
// kind is the value kind. An error wraps ErrNoResult.
func (w *Worker) Call(ctx context.Context, name string, args ...format.Value) (kind format.OutcomeKind, bytes []byte, err error) {
	if !dialect.IsFunctionName(name) {
		return format.OutcomeFault, nil, w.unusableReply(fmt.Errorf("%q is not a function name", name))
	}
	body, id, err := w.request(ctx, func(id int64) format.Value { return callRequest(id, opCall, name, args) })
	if err != nil {
		return format.OutcomeFault, nil, err
	}
	kind, bytes, err = parseCallReply(body, id, w.lim.ValueBytes)
	if err != nil {
		return format.OutcomeFault, nil, w.unusableReply(err)
	}
	return kind, bytes, nil
}

// CallPair runs a function that must give a pair. first and second are the
// canonical texts of the two values when the kind is the value kind. An
// error wraps ErrNoResult.
func (w *Worker) CallPair(ctx context.Context, name string, args ...format.Value) (kind format.OutcomeKind, first, second []byte, err error) {
	if !dialect.IsFunctionName(name) {
		return format.OutcomeFault, nil, nil, w.unusableReply(fmt.Errorf("%q is not a function name", name))
	}
	body, id, err := w.request(ctx, func(id int64) format.Value { return callRequest(id, opPair, name, args) })
	if err != nil {
		return format.OutcomeFault, nil, nil, err
	}
	kind, first, second, err = parsePairReply(body, id, w.lim.ValueBytes)
	if err != nil {
		return format.OutcomeFault, nil, nil, w.unusableReply(err)
	}
	return kind, first, second, nil
}
