package worker

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// When the test binary is started as a worker, it is a fake child: it
// behaves as the last argument says, so a test can see what the parent
// does with a child that breaks the rules. When it is started with
// parentVariable, it is a parent that a test kills.
func init() {
	if len(os.Args) >= 2 && os.Args[1] == modeArgument {
		fakeChild(os.Args[len(os.Args)-1])
	}
	if path := os.Getenv(parentVariable); path != "" {
		parentToKill(path)
	}
}

// parentVariable names the program that a parent to kill starts as its
// worker.
const parentVariable = "RELIANCE_WORKER_TEST_PARENT"

// The behaviors of a fake child.
const (
	fakeNotReady        = "not-ready"
	fakeEndsBeforeReady = "ends-before-ready"
	fakeWrongReady      = "wrong-ready"
	fakeLongStderr      = "long-stderr"
	fakeTooLong         = "length-135169"
	fakeCutShort        = "cut-short"
	fakeWrongNumber     = "wrong-number"
	fakeFieldTooMany    = "field-too-many"
	fakeFieldTwice      = "field-twice"
	fakeNotCanonical    = "not-canonical"
	fakeValueTooLarge   = "value-65537"
	fakeValueTooDeep    = "value-33-deep"
	fakeErrorWithValue  = "error-with-value"
	fakeTwoReplies      = "two-replies"
	fakeLargestReply    = "largest-reply"
	fakeStderrBytes     = 1000000
	fakeStderrLine      = "0123456789abcdef\n"

	// The fakes that end without a reply, before they are ready or at
	// the first request: with exit status 3 after a few bytes on the
	// standard error, by the signal SIGKILL, or with exit status 3 after
	// more bytes on the standard error than an error message shows.
	fakeExitBeforeReady   = "exit-3-before-ready"
	fakeKillBeforeReady   = "sigkill-before-ready"
	fakeExitInCall        = "exit-3-in-call"
	fakeKillInCall        = "sigkill-in-call"
	fakeLongStderrAndExit = "long-stderr-exit-3"
	fakeEndingText        = "a line\x01 with \\ and \" and \xff\n"

	// fakeHangs is never ready and does not end when its input ends.
	fakeHangs = "hangs"

	// fakeMeasureWhileMapping measures its address space while another
	// thread maps memory, and ends with status 0 when nothing failed.
	fakeMeasureWhileMapping = "measure-while-mapping"
)

// measureWhileMapping measures the address space 200 times while another
// thread maps and unmaps a page without pause. Every mapping must go
// through, and each size must be the size that the kernel shows in
// /proc/self/status, give or take what the runtime maps meanwhile. It
// writes one line on the standard error and gives the exit status: 0 when
// all went well, 7 when a mapping failed, 8 when a size is wrong.
func measureWhileMapping() int {
	var mapped, failed atomic.Int64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		page := uintptr(syscall.Getpagesize())
		for {
			select {
			case <-stop:
				return
			default:
			}
			addr, _, e := syscall.RawSyscall6(syscall.SYS_MMAP, 0, page, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANONYMOUS|syscall.MAP_NORESERVE, ^uintptr(0), 0)
			if e != 0 {
				failed.Add(1)
				continue
			}
			mapped.Add(1)
			syscall.RawSyscall(syscall.SYS_MUNMAP, addr, page, 0)
		}
	}()
	for mapped.Load() == 0 {
		runtime.Gosched()
	}
	status := 0
	for i := 0; i < 200 && status == 0; i++ {
		// The size is read between two readings of the kernel's number,
		// because the runtime may reserve a heap arena of 64 MiB between
		// any two reads. The measured size must lie between them.
		before, err1 := shownAddressSpace()
		size, e := addressSpace()
		after, err2 := shownAddressSpace()
		low, high := min(before, after), max(before, after)
		switch {
		case e != 0 || err1 != nil || err2 != nil:
			fmt.Fprintf(os.Stderr, "measurement %d: error number %d, %v, %v\n", i, int(e), err1, err2)
			status = 8
		case size%uint64(syscall.Getpagesize()) != 0 || size+64<<20 < low || high+64<<20 < size:
			fmt.Fprintf(os.Stderr, "measurement %d: %d bytes, the kernel shows %d before and %d after\n", i, size, before, after)
			status = 8
		}
	}
	close(stop)
	<-done
	if status == 0 && failed.Load() != 0 {
		fmt.Fprintf(os.Stderr, "%d of %d mappings failed\n", failed.Load(), failed.Load()+mapped.Load())
		status = 7
	}
	if status == 0 {
		fmt.Fprintf(os.Stderr, "%d mappings went through\n", mapped.Load())
	}
	return status
}

// shownAddressSpace gives the size of the address space in bytes that the
// kernel shows as VmSize in /proc/self/status.
func shownAddressSpace() (uint64, error) {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(data)) {
		if rest, ok := strings.CutPrefix(line, "VmSize:"); ok {
			kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
			return kb << 10, err
		}
	}
	return 0, fmt.Errorf("no VmSize in /proc/self/status")
}

// endWithoutReply ends a fake child as its behavior says, without a reply.
func endWithoutReply(behavior string) {
	switch behavior {
	case fakeExitBeforeReady, fakeExitInCall:
		os.Stderr.Write([]byte(fakeEndingText))
		os.Exit(3)
	case fakeKillBeforeReady, fakeKillInCall:
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
	case fakeLongStderrAndExit:
		os.Stderr.Write([]byte(strings.Repeat(fakeStderrLine, 400)))
		os.Exit(3)
	}
}

// fakeReplies are the reply bodies of the fake children that answer the
// first request, a call with the number 1.
func fakeReplies() map[string][]byte {
	long := `"` + strings.Repeat("a", 65535) + `"`
	largest, _, _ := largestPair()
	return map[string][]byte{
		fakeWrongNumber:    []byte(`{"id":2,"kind":"error"}`),
		fakeFieldTooMany:   []byte(`{"extra":1,"id":1,"kind":"error"}`),
		fakeFieldTwice:     []byte(`{"id":1,"id":1,"kind":"error"}`),
		fakeNotCanonical:   []byte(`{"id":1,"kind":"value","value":"[1, 2]"}`),
		fakeValueTooLarge:  format.Canonical(format.MustRecord(field("id", number(1)), field("kind", format.MustString("value")), field("value", format.MustString(long)))),
		fakeValueTooDeep:   []byte(`{"id":1,"kind":"value","value":"` + strings.Repeat("[", 33) + strings.Repeat("]", 33) + `"}`),
		fakeErrorWithValue: []byte(`{"id":1,"kind":"error","value":"1"}`),
		fakeLargestReply:   []byte(largest),
	}
}

// largestPair gives a pair reply of exactly 135,168 bytes and its two
// values: the second a string of 65,534 times a, the first a string of
// 61,488 times a and 2,023 backslashes. Both values have 65,536 bytes.
func largestPair() (body, first, second string) {
	first = `"` + strings.Repeat("a", 61488) + strings.Repeat(`\\`, 2023) + `"`
	second = `"` + strings.Repeat("a", 65534) + `"`
	a, _ := format.Decode([]byte(first), format.DefaultLimits())
	b, _ := format.Decode([]byte(second), format.DefaultLimits())
	return string(format.Canonical(pairReply(1, format.OutcomeValue, a, b))), first, second
}

// waitForEnd reads the standard input until it ends, then ends the fake.
func waitForEnd() {
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func fakeChild(behavior string) {
	out := os.Stdout
	switch behavior {
	case fakeNotReady:
		waitForEnd()
	case fakeEndsBeforeReady:
		os.Exit(3)
	case fakeExitBeforeReady, fakeKillBeforeReady, fakeLongStderrAndExit:
		endWithoutReply(behavior)
	case fakeHangs:
		time.Sleep(time.Hour)
	case fakeMeasureWhileMapping:
		os.Exit(measureWhileMapping())
	case fakeWrongReady:
		out.Write(appendFrame(nil, []byte(`{"ready":"linux-amd64-2"}`)))
		waitForEnd()
	case fakeLongStderr:
		os.Stderr.Write([]byte(strings.Repeat(fakeStderrLine, fakeStderrBytes/len(fakeStderrLine)+1)[:fakeStderrBytes]))
		out.Write(readyFrame())
		waitForEnd()
	}
	out.Write(readyFrame())
	if _, err := readFrame(os.Stdin, maxRequestBytes); err != nil {
		os.Exit(4)
	}
	switch behavior {
	case fakeExitInCall, fakeKillInCall:
		endWithoutReply(behavior)
	case fakeTooLong:
		out.Write([]byte{0, 2, 16, 1}) // 135,169
	case fakeCutShort:
		out.Write([]byte{0, 0, 0, 100, '{', '"', 'i', 'd'})
		os.Exit(0)
	case fakeTwoReplies:
		reply := appendFrame(nil, []byte(`{"id":1,"kind":"error"}`))
		out.Write(append(reply, reply...))
	default:
		body, ok := fakeReplies()[behavior]
		if !ok {
			os.Exit(6)
		}
		out.Write(appendFrame(nil, body))
	}
	waitForEnd()
}

// parentToKill is a parent that starts a worker of the program, loads a
// source whose function never ends, writes the number of the worker
// process, and calls the function. The test then kills it.
func parentToKill(path string) {
	program = path
	ctx := context.Background()
	w, err := Start(ctx, RoleArtifact, Limits{Steps: maxSteps, ValueBytes: 65536, WorkerBytes: 536870912, CallTime: time.Hour})
	if err != nil {
		fmt.Println("start:", err)
		os.Exit(1)
	}
	if err := w.Load(ctx, []byte(endlessLoop), []dialect.Need{{Name: "run", Params: 1}}); err != nil {
		fmt.Println("load:", err)
		os.Exit(1)
	}
	fmt.Println(w.cmd.Process.Pid)
	w.Call(ctx, "run", format.Null())
	os.Exit(1)
}

// endlessLoop is a source whose function loops for longer than any test.
const endlessLoop = "def run(x):\n    for i in range(1 << 50):\n        pass\n"
