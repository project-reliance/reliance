package worker

import (
	"encoding/binary"
	"strings"
	"syscall"
	"testing"
)

// runFilter runs a filter on one call as the kernel does and gives the
// action. It also checks what the kernel checks before it takes a filter:
// every jump lands inside the program, and the program ends with a return.
func runFilter(t *testing.T, prog []instruction, arch, number uint32, args [6]uint64) uint32 {
	t.Helper()
	var data [64]byte
	binary.LittleEndian.PutUint32(data[0:], number)
	binary.LittleEndian.PutUint32(data[4:], arch)
	for i, a := range args {
		binary.LittleEndian.PutUint64(data[16+8*i:], a)
	}
	var acc uint32
	for pc := 0; pc < len(prog); pc++ {
		in := prog[pc]
		jump := func(taken bool) {
			skip := int(in.jf)
			if taken {
				skip = int(in.jt)
			}
			if pc+1+skip >= len(prog) {
				t.Fatalf("instruction %d jumps past the end", pc)
			}
			pc += skip
		}
		switch in.code {
		case loadWord:
			if in.k%4 != 0 || in.k+4 > uint32(len(data)) {
				t.Fatalf("instruction %d loads from offset %d", pc, in.k)
			}
			acc = binary.LittleEndian.Uint32(data[in.k:])
		case jumpEqual:
			jump(acc == in.k)
		case jumpAtLeast:
			jump(acc >= in.k)
		case jumpAnyBit:
			jump(acc&in.k != 0)
		case ret:
			return in.k
		default:
			t.Fatalf("instruction %d has the code %#x", pc, in.code)
		}
	}
	t.Fatal("the program runs past its end")
	return 0
}

// The list of section 7.2, byte for byte.
const listedCalls = "`read`, `write`, `close`, `munmap`, `madvise`, `futex`, `exit`, `exit_group`, `rt_sigaction`, `rt_sigprocmask`, `rt_sigreturn`, `sigaltstack`, `getpid`, `gettid`, `nanosleep`, `clock_gettime`, `sched_yield`, `epoll_create1`, `epoll_ctl`, `epoll_pwait`, `eventfd2`, `restart_syscall`"

func TestFilterList(t *testing.T) {
	var names []string
	for _, c := range allowedCalls {
		names = append(names, "`"+c.name+"`")
	}
	if got := strings.Join(names, ", "); got != listedCalls {
		t.Fatalf("the list is\n%s\nwant\n%s", got, listedCalls)
	}
	// The numbers of these calls on amd64, from the kernel's table.
	numbers := map[string]uint32{
		"read": 0, "write": 1, "close": 3, "munmap": 11, "madvise": 28, "futex": 202, "exit": 60,
		"exit_group": 231, "rt_sigaction": 13, "rt_sigprocmask": 14, "rt_sigreturn": 15, "sigaltstack": 131,
		"getpid": 39, "gettid": 186, "nanosleep": 35, "clock_gettime": 228, "sched_yield": 24,
		"epoll_create1": 291, "epoll_ctl": 233, "epoll_pwait": 281, "eventfd2": 290, "restart_syscall": 219,
	}
	for _, c := range allowedCalls {
		if numbers[c.name] != c.number {
			t.Errorf("%s has the number %d, want %d", c.name, c.number, numbers[c.name])
		}
	}
}

func TestFilterDecisions(t *testing.T) {
	const self = 4242
	prog := buildFilter(self, denyEPERM)
	t.Logf("the filter has %d instructions", len(prog))
	type row struct {
		name   string
		arch   uint32
		number uint32
		args   [6]uint64
		want   uint32
	}
	rows := []row{
		{"another architecture", 0x40000003, 0, [6]uint64{}, actionKillProcess},
		{"an x32 read", archAMD64, x32Bit | syscall.SYS_READ, [6]uint64{}, denyEPERM},
		{"openat", archAMD64, syscall.SYS_OPENAT, [6]uint64{}, denyEPERM},
		{"socket", archAMD64, syscall.SYS_SOCKET, [6]uint64{}, denyEPERM},
		{"kill", archAMD64, syscall.SYS_KILL, [6]uint64{}, denyEPERM},
		{"execve", archAMD64, syscall.SYS_EXECVE, [6]uint64{}, denyEPERM},
		{"clone3", archAMD64, 435, [6]uint64{}, denyEPERM},
		{"seccomp", archAMD64, sysSeccomp, [6]uint64{}, denyEPERM},
		{"prctl", archAMD64, syscall.SYS_PRCTL, [6]uint64{}, denyEPERM},
		{"pread64", archAMD64, syscall.SYS_PREAD64, [6]uint64{}, denyEPERM},
		{"landlock_restrict_self", archAMD64, sysLandlockRestrictSelf, [6]uint64{}, denyEPERM},
		{"clone of a thread", archAMD64, syscall.SYS_CLONE, [6]uint64{threadCloneFlags, 1, 2, 3, 4, 5}, actionAllow},
		{"clone of a thread with a high bit", archAMD64, syscall.SYS_CLONE, [6]uint64{threadCloneFlags | 1<<32}, denyEPERM},
		{"clone of a process", archAMD64, syscall.SYS_CLONE, [6]uint64{uint64(syscall.SIGCHLD)}, denyEPERM},
		{"clone with the flags of a thread but CLONE_SETTLS", archAMD64, syscall.SYS_CLONE, [6]uint64{threadCloneFlags &^ syscall.CLONE_SETTLS}, denyEPERM},
		{"clone of a vfork", archAMD64, syscall.SYS_CLONE, [6]uint64{syscall.CLONE_VM | syscall.CLONE_VFORK | uint64(syscall.SIGCHLD)}, denyEPERM},
		{"mmap to read and write", archAMD64, syscall.SYS_MMAP, [6]uint64{0, 4096, syscall.PROT_READ | syscall.PROT_WRITE}, actionAllow},
		{"mmap without access", archAMD64, syscall.SYS_MMAP, [6]uint64{0, 4096, syscall.PROT_NONE}, actionAllow},
		{"mmap to execute", archAMD64, syscall.SYS_MMAP, [6]uint64{0, 4096, syscall.PROT_EXEC}, denyEPERM},
		{"mmap to read, write and execute", archAMD64, syscall.SYS_MMAP, [6]uint64{0, 4096, 7}, denyEPERM},
		{"mmap with a high bit", archAMD64, syscall.SYS_MMAP, [6]uint64{0, 4096, syscall.PROT_READ | 1<<32}, denyEPERM},
		{"mprotect to read", archAMD64, syscall.SYS_MPROTECT, [6]uint64{0, 4096, syscall.PROT_READ}, actionAllow},
		{"mprotect to execute", archAMD64, syscall.SYS_MPROTECT, [6]uint64{0, 4096, syscall.PROT_READ | syscall.PROT_EXEC}, denyEPERM},
		{"tgkill of a thread of the worker", archAMD64, syscall.SYS_TGKILL, [6]uint64{self, 4243, 23}, actionAllow},
		{"tgkill of another process", archAMD64, syscall.SYS_TGKILL, [6]uint64{self + 1, self + 1, 0}, denyEPERM},
		{"tgkill with a high bit", archAMD64, syscall.SYS_TGKILL, [6]uint64{self | 1<<32, self, 0}, denyEPERM},
		{"tkill", archAMD64, syscall.SYS_TKILL, [6]uint64{self, 0}, denyEPERM},
	}
	for _, c := range allowedCalls {
		rows = append(rows, row{c.name, archAMD64, c.number, [6]uint64{1, 2, 3, 4, 5, 6}, actionAllow})
	}
	for _, r := range rows {
		if got := runFilter(t, prog, r.arch, r.number, r.args); got != r.want {
			t.Errorf("%s: action %#x, want %#x", r.name, got, r.want)
		}
	}
	// In a test program with trap, every refused call ends the process by
	// a signal instead.
	trap := buildFilter(self, denyTrap)
	if got := runFilter(t, trap, archAMD64, syscall.SYS_OPENAT, [6]uint64{}); got != actionTrap {
		t.Errorf("trap: openat gives %#x", got)
	}
	if got := runFilter(t, trap, archAMD64, syscall.SYS_READ, [6]uint64{}); got != actionAllow {
		t.Errorf("trap: read gives %#x", got)
	}
}
