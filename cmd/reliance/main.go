// The runtime names its memory mappings with prctl(PR_SET_VMA) on kernels
// that support it. That call is not on the worker's list of allowed system
// calls, so a restricted worker would make it after the restriction.

//go:debug decoratemappings=0

// Command reliance is the gate. Every command except judge and review
// writes exactly one record to standard output and ends with the exit
// status of docs/interface.md section 1.3. Review is the maintainer's
// console, which writes lines for a person; a wrong command line still
// gives the usage record.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"reliance/internal/format"
	"reliance/internal/store"
	"reliance/internal/worker"
)

// The exit statuses of docs/interface.md section 1.3.
const (
	exitDone    = 0
	exitInput   = 2
	exitStore   = 3
	exitMachine = 4
	exitFault   = 5
)

// clock gives the time at which a store is made.
var clock = time.Now

func main() {
	ownerOnlyFileMask()
	// A write to a pipe that nobody reads must fail and return an error,
	// not end the process by a signal. Then a failed write to standard
	// output ends with exit status 4, and a failed line for people changes
	// nothing.
	signal.Ignore(syscall.SIGPIPE)
	// The worker mode of docs/interface.md section 7. No command table and
	// no usage text names it, and ChildMain never returns.
	if len(os.Args) >= 2 && os.Args[1] == "worker-linux-amd64-1" {
		worker.ChildMain(os.Args[2:])
	}
	if err := harden(); err != nil {
		say(os.Stderr, "reliance: the process cannot be protected: "+err.Error())
		if len(os.Args) < 2 || os.Args[1] != "judge" {
			emit(os.Stdout, os.Stderr, problem("machine failure"), exitMachine)
		}
		os.Exit(exitMachine)
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// ownerOnlyFileMask sets the file creation mask of the process to 0077, so
// a file or directory that the process or a worker it starts makes is for
// the owner alone. The store sets and checks the exact mode of each entry
// it makes; the mask is a second measure behind that.
func ownerOnlyFileMask() {
	syscall.Umask(0o077)
}

// harden sets how the process ends when the Go runtime fails. Without it
// the runtime ends with exit status 2, which means an unusable input, so a
// caller could take a crash for an answer. With it the process ends by the
// abort signal, and no core file is written, because a core file would hold
// documents and inputs.
func harden() error {
	debug.SetTraceback("crash")
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return fmt.Errorf("the process cannot be made not dumpable: %w", errno)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 0, Max: 0}); err != nil {
		return fmt.Errorf("the core file limit cannot be set to 0: %w", err)
	}
	return nil
}

// run is the program without the process around it. It returns the exit
// status.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (status int) {
	defer func() {
		if p := recover(); p != nil {
			say(stderr, "reliance: a fault inside the program")
			status = emit(stdout, stderr, problem("gate fault"), exitFault)
		}
	}()
	switch {
	case len(args) >= 1 && (args[0] == "accept" || args[0] == "call" || args[0] == "layer"):
		return runLayerCommand(args, stdout, stderr)
	case len(args) >= 1 && args[0] == "service":
		return runService(args[1:], stdout, stderr)
	case len(args) >= 1 && args[0] == "version":
		return runVersion(args[1:], stdout, stderr)
	case len(args) >= 2 && args[0] == "store" && args[1] == "init":
		return runStoreInit(args[2:], stdout, stderr)
	case len(args) >= 2 && args[0] == "store" && args[1] == "check":
		return runStoreCheck(args[2:], stdout, stderr)
	case len(args) >= 1 && args[0] == "judge":
		return runJudge(args[1:], stdin, stdout, stderr)
	case len(args) >= 1 && args[0] == "review":
		return runReview(args[1:], stdin, stdout, stderr)
	case len(args) >= 2 && args[0] == "scope" && args[1] == "build":
		return runScopeBuild(args[2:], stdout, stderr)
	case len(args) >= 2 && args[0] == "scope" && args[1] == "list":
		return runScopeList(args[2:], stdout, stderr)
	case len(args) >= 2 && args[0] == "profile" && args[1] == "default":
		return runProfileDefault(args[2:], stdout, stderr)
	}
	say(stderr, "reliance: the command is not known")
	return emit(stdout, stderr, problem("usage"), exitInput)
}

// parseOptions reads the arguments as pairs of an option name and its
// value. It gives false when an argument has no pair, a name is not one of
// names, or a name is given twice. A value is taken as it stands.
func parseOptions(args []string, names ...string) (map[string]string, bool) {
	if len(args)%2 != 0 {
		return nil, false
	}
	opts := make(map[string]string, len(args)/2)
	for i := 0; i < len(args); i += 2 {
		name, value := args[i], args[i+1]
		known := false
		for _, n := range names {
			known = known || n == name
		}
		if _, twice := opts[name]; !known || twice {
			return nil, false
		}
		opts[name] = value
	}
	return opts, true
}

// usageProblem writes the record of a wrong command line.
func usageProblem(stdout, stderr io.Writer, command string) int {
	say(stderr, "reliance "+command+": the command line is wrong")
	return emit(stdout, stderr, problem("usage"), exitInput)
}

func problem(reason string) format.Value {
	return format.MustRecord(format.Field{Key: "problem", Value: format.MustString(reason)})
}

// emit prepares the whole record, then writes it in one call. When the
// write fails, the status is 4 and nothing more is written.
func emit(stdout, stderr io.Writer, rec format.Value, status int) int {
	data := append(format.Canonical(rec), '\n')
	if _, err := stdout.Write(data); err != nil {
		say(stderr, "reliance: standard output cannot be written")
		return exitMachine
	}
	return status
}

// errEmptyStorePath stands for an empty value of --store, which is a wrong
// command line.
var errEmptyStorePath = errors.New("the store path is empty")

// problemOf turns an error into its record and exit status: a problem of
// stage 2 with its record (docs/interface.md section 9.1), or an error of
// the store (section 1.4).
func problemOf(err error) (format.Value, int) {
	var locked *store.LockedError
	var known *failure
	switch {
	case errors.As(err, &known):
		return known.record, known.status
	case errors.Is(err, errEmptyStorePath):
		return problem("usage"), exitInput
	case errors.As(err, &locked):
		holder := format.Null()
		if locked.Known {
			if v, err := format.Int(locked.Holder); err == nil {
				holder = v
			}
		}
		return lockedRecord(holder), exitStore
	case errors.Is(err, store.ErrLocked):
		return lockedRecord(format.Null()), exitStore
	case errors.Is(err, store.ErrCannotMake):
		return problem("cannot make a store here"), exitInput
	case errors.Is(err, store.ErrNotAStore):
		return problem("not a store"), exitStore
	case errors.Is(err, store.ErrUnsafe):
		return problem("store is not safe"), exitStore
	case errors.Is(err, store.ErrEvidenceMissing):
		return problem("evidence missing"), exitStore
	}
	return problem("machine failure"), exitMachine
}

func lockedRecord(holder format.Value) format.Value {
	return format.MustRecord(
		format.Field{Key: "holder", Value: holder},
		format.Field{Key: "problem", Value: format.MustString("store is locked")},
	)
}

// emitProblem explains the error on standard error and writes its record.
func emitProblem(stdout, stderr io.Writer, command string, err error) int {
	say(stderr, "reliance "+command+": "+err.Error())
	rec, status := problemOf(err)
	return emit(stdout, stderr, rec, status)
}

// say writes one line for people. Every byte that is not printable ASCII,
// and the backslash, is shown as \x and two hex digits, also when it comes
// from a path.
func say(w io.Writer, text string) {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, len(text)+1)
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 0x20 && c <= 0x7e && c != '\\' {
			out = append(out, c)
			continue
		}
		out = append(out, '\\', 'x', hexDigits[c>>4], hexDigits[c&0xf])
	}
	w.Write(append(out, '\n'))
}
