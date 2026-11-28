// Package worker runs generated code in worker processes
// (docs/interface.md section 7). The child side restricts its own process
// under the worker policy linux-amd64-1 and then answers the requests of its
// parent. The parent side starts workers, sends them one request at a time
// under the time limits, and tests every reply before it takes it.
package worker

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// modeArgument is the first argument of the program in worker mode. It
// names the worker policy, so a program of another policy refuses to run as
// a worker of this one.
const modeArgument = "worker-linux-amd64-1"

// policyName is the name of the worker policy (interface section 7.2).
const policyName = "linux-amd64-1"

// exitRefused is the exit status of a child that refused its arguments,
// failed a step of its restriction, or met a request it cannot answer.
const exitRefused = 5

// Role says what the source of a worker is.
type Role string

const (
	RoleScopeModule Role = "scope-module"
	RoleArtifact    Role = "artifact"
	RolePredicates  Role = "predicates"
)

func (r Role) known() bool {
	return r == RoleScopeModule || r == RoleArtifact || r == RolePredicates
}

// The ranges of the numbers that a child takes from its arguments. The step
// limit and worker_bytes have the ranges of the runtime profile. The value
// size limit may be smaller than the one of the profile, so that the worked
// examples with a limit of 2 or 20 bytes can run in a worker.
const (
	maxSteps       = 9007199254740991
	maxValueBytes  = 65536
	maxWorkerBytes = 68719476736
)

// childConfig is what a child takes from its arguments.
type childConfig struct {
	role        Role
	steps       uint64
	valueBytes  int
	workerBytes uint64
	// trap is set only in a test program. The filter then ends the process
	// by a signal at every call that is not on its list, so a test can show
	// that the runtime makes no such call. The checks of step 7 make such
	// calls on purpose, so they do not run.
	trap bool
}

// trapArgument is the fifth argument that selects trap in a test program.
const trapArgument = "trap"

// testProgram is set by the file that only a test program is built with.
// Only then does a child take the fifth argument and the test requests.
var testProgram = false

// parseChildArgs reads the arguments after the mode: the role, the step
// limit, the value size limit and worker_bytes, each number in decimal
// digits without a sign and without a leading zero.
func parseChildArgs(args []string) (childConfig, bool) {
	var cfg childConfig
	switch {
	case len(args) == 4:
	case len(args) == 5 && testProgram && args[4] == trapArgument:
		cfg.trap = true
	default:
		return cfg, false
	}
	cfg.role = Role(args[0])
	steps, ok1 := parseDecimal(args[1], 1, maxSteps)
	valueBytes, ok2 := parseDecimal(args[2], 1, maxValueBytes)
	workerBytes, ok3 := parseDecimal(args[3], 1, maxWorkerBytes)
	if !cfg.role.known() || !ok1 || !ok2 || !ok3 {
		return cfg, false
	}
	cfg.steps, cfg.valueBytes, cfg.workerBytes = steps, int(valueBytes), workerBytes
	return cfg, true
}

// parseDecimal reads a whole number from lo to hi in decimal digits.
func parseDecimal(s string, lo, hi uint64) (uint64, bool) {
	if len(s) == 0 || len(s) > 16 || (s[0] == '0' && len(s) > 1) {
		return 0, false
	}
	var n uint64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + uint64(s[i]-'0')
	}
	return n, n >= lo && n <= hi
}

// stepError says which step of the restriction failed, and why.
type stepError struct {
	step   int
	detail string
	errno  syscall.Errno
}

// fail writes one line for people that names the step and the error
// number, and ends the child. It never writes the ready message.
func fail(e *stepError) {
	line := fmt.Sprintf("reliance worker: step %d failed: %s: error number %d\n", e.step, e.detail, int(e.errno))
	os.Stderr.Write([]byte(line))
	os.Exit(exitRefused)
}

// ChildMain is the worker mode of the program. It restricts the process
// with the eight steps of interface section 7.2, in their order, and then
// answers requests until its standard input ends. It never returns.
func ChildMain(args []string) {
	cfg, ok := parseChildArgs(args)
	if !ok {
		os.Stderr.Write([]byte("reliance worker: the arguments are not a role and three numbers\n"))
		os.Exit(exitRefused)
	}
	// A program that sets GOMAXPROCS itself stops the runtime from looking
	// up the number of processors and the CPU limit of its cgroup once a
	// second. The look-up makes calls that the filter refuses, such as
	// sched_getaffinity, and reads through a descriptor that step 1 closes.
	runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	// The parent is the target of the checks that send it a signal. Its
	// number is read now, because the filter refuses the call later.
	parent := syscall.Getppid()

	if e := closeDescriptors(); e != nil {
		fail(e)
	}
	// The threads from before: they exist before step 4, and the checks
	// show that the restriction reaches them too.
	before := [2]*thread{startThread(), startThread()}
	if e := setLimits(cfg.workerBytes); e != nil {
		fail(e)
	}
	if e := dropRights(); e != nil {
		fail(e)
	}
	if e := restrictFiles(); e != nil {
		fail(e)
	}
	if e := runChecks(5, landlockChecks(parent, before)); e != nil {
		fail(e)
	}
	deny := denyEPERM
	if cfg.trap {
		deny = denyTrap
	}
	if e := installFilter(os.Getpid(), deny); e != nil {
		fail(e)
	}
	if !cfg.trap {
		if e := runChecks(7, filterChecks(parent, before)); e != nil {
			fail(e)
		}
		if e := newThreadsAnswer(); e != nil {
			fail(&stepError{step: 7, detail: e.Error()})
		}
	}
	if _, err := os.Stdout.Write(readyFrame()); err != nil {
		os.Exit(exitRefused)
	}
	serve(cfg, parent, before)
}
