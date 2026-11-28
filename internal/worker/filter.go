package worker

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// allowedCalls are the system calls that go through the filter with any
// arguments, in the order of interface section 7.2.
var allowedCalls = []struct {
	name   string
	number uint32
}{
	{"read", syscall.SYS_READ},
	{"write", syscall.SYS_WRITE},
	{"close", syscall.SYS_CLOSE},
	{"munmap", syscall.SYS_MUNMAP},
	{"madvise", syscall.SYS_MADVISE},
	{"futex", syscall.SYS_FUTEX},
	{"exit", syscall.SYS_EXIT},
	{"exit_group", syscall.SYS_EXIT_GROUP},
	{"rt_sigaction", syscall.SYS_RT_SIGACTION},
	{"rt_sigprocmask", syscall.SYS_RT_SIGPROCMASK},
	{"rt_sigreturn", syscall.SYS_RT_SIGRETURN},
	{"sigaltstack", syscall.SYS_SIGALTSTACK},
	{"getpid", syscall.SYS_GETPID},
	{"gettid", syscall.SYS_GETTID},
	{"nanosleep", syscall.SYS_NANOSLEEP},
	{"clock_gettime", syscall.SYS_CLOCK_GETTIME},
	{"sched_yield", syscall.SYS_SCHED_YIELD},
	{"epoll_create1", syscall.SYS_EPOLL_CREATE1},
	{"epoll_ctl", syscall.SYS_EPOLL_CTL},
	{"epoll_pwait", syscall.SYS_EPOLL_PWAIT},
	{"eventfd2", syscall.SYS_EVENTFD2},
	{"restart_syscall", syscall.SYS_RESTART_SYSCALL},
}

// threadCloneFlags are the flags with which the Go runtime starts a new
// thread: CLONE_VM, CLONE_FS, CLONE_FILES, CLONE_SIGHAND, CLONE_THREAD,
// CLONE_SYSVSEM and CLONE_SETTLS. They belong to the Go version of the
// gate (interface section 7.2).
const threadCloneFlags = 0xd0f00

// One instruction of a classic BPF program, as struct sock_filter.
type instruction struct {
	code   uint16
	jt, jf uint8
	k      uint32
}

// The instructions that the filter uses.
const (
	loadWord    = 0x20 // A = the word of struct seccomp_data at offset k
	jumpEqual   = 0x15 // if A == k, skip jt instructions, else skip jf
	jumpAtLeast = 0x35 // if A >= k, skip jt instructions, else skip jf
	jumpAnyBit  = 0x45 // if A & k != 0, skip jt instructions, else skip jf
	ret         = 0x06 // end with the action k
)

// The actions of a filter.
const (
	actionAllow       = 0x7fff0000
	actionKillProcess = 0x80000000
	actionErrno       = 0x00050000
	actionTrap        = 0x00030000
)

// The action for a call that the filter refuses: the error EPERM, or in a
// test program the signal SIGSYS, which ends the process.
const (
	denyEPERM = actionErrno | uint32(syscall.EPERM)
	denyTrap  = actionTrap
)

// The offsets in struct seccomp_data, and the architecture of amd64.
const (
	offsetNumber = 0
	offsetArch   = 4
	archAMD64    = 0xc000003e
	// x32Bit marks the numbers of the x32 interface, which has the
	// architecture of amd64 and other numbers.
	x32Bit = 0x40000000
)

// The low and the high word of argument i.
func argLow(i uint32) uint32  { return 16 + 8*i }
func argHigh(i uint32) uint32 { return 20 + 8*i }

// buildFilter gives the system call filter of step 6 as a table of
// instructions. It tests the architecture first, then the call number
// against the list, then the arguments of clone, mmap, mprotect and
// tgkill. self is the number of the worker process: tgkill may only reach
// a thread of the worker itself.
func buildFilter(self uint32, deny uint32) []instruction {
	p := []instruction{
		{loadWord, 0, 0, offsetArch},
		{jumpEqual, 1, 0, archAMD64},
		{ret, 0, 0, actionKillProcess},
		{loadWord, 0, 0, offsetNumber},
		{jumpAtLeast, 0, 1, x32Bit},
		{ret, 0, 0, deny},
	}
	for _, c := range allowedCalls {
		p = append(p, instruction{jumpEqual, 0, 1, c.number}, instruction{ret, 0, 0, actionAllow})
	}
	// when adds a block of instructions that runs for the call number
	// only. Every block ends with a return, so the block may change A.
	when := func(number uint32, block ...instruction) {
		p = append(p, instruction{jumpEqual, 0, uint8(len(block)), number})
		p = append(p, block...)
	}
	// The high word of an argument must be 0, then the block allows.
	highZero := func(arg uint32) []instruction {
		return []instruction{
			{loadWord, 0, 0, argHigh(arg)},
			{jumpEqual, 1, 0, 0},
			{ret, 0, 0, deny},
			{ret, 0, 0, actionAllow},
		}
	}
	equal := func(arg, value uint32) []instruction {
		return append([]instruction{
			{loadWord, 0, 0, argLow(arg)},
			{jumpEqual, 1, 0, value},
			{ret, 0, 0, deny},
		}, highZero(arg)...)
	}
	noExec := append([]instruction{
		{loadWord, 0, 0, argLow(2)},
		{jumpAnyBit, 0, 1, syscall.PROT_EXEC},
		{ret, 0, 0, deny},
	}, highZero(2)...)
	when(syscall.SYS_CLONE, equal(0, threadCloneFlags)...)
	when(syscall.SYS_MMAP, noExec...)
	when(syscall.SYS_MPROTECT, noExec...)
	when(syscall.SYS_TGKILL, equal(0, self)...)
	return append(p, instruction{ret, 0, 0, deny})
}

// filterProgram is struct sock_fprog.
type filterProgram struct {
	length uint16
	_      [6]byte
	filter *instruction
}

const (
	seccompSetModeFilter = 1
	seccompFlagTsync     = 1
)

// installFilter is step 6. It installs the filter for all threads in one
// call. The kernel refuses the call as a whole when one thread cannot take
// the filter, and then names that thread.
func installFilter(self int, deny uint32) *stepError {
	filter := buildFilter(uint32(self), deny)
	prog := filterProgram{length: uint16(len(filter)), filter: &filter[0]}
	thread, _, e := syscall.Syscall(sysSeccomp, seccompSetModeFilter, seccompFlagTsync, uintptr(unsafe.Pointer(&prog)))
	runtime.KeepAlive(filter)
	if e != 0 {
		return &stepError{6, "the system call filter cannot be installed", e}
	}
	if thread != 0 {
		return &stepError{6, fmt.Sprintf("thread %d cannot take the system call filter", thread), syscall.ESRCH}
	}
	return nil
}
