package worker

import (
	"bytes"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// The numbers of the system calls of linux/amd64 that the syscall package
// does not name.
const (
	sysCloseRange            = 436
	sysSeccomp               = 317
	sysLandlockCreateRuleset = 444
	sysLandlockRestrictSelf  = 446
)

// The resource limits of step 2 that the syscall package does not name.
const (
	rlimitFSize    = 1
	rlimitMemlock  = 8
	rlimitMsgqueue = 12
)

// The operations of prctl for step 3.
const (
	prSetDumpable   = 4
	prSetNoNewPrivs = 38
)

// openFiles is the limit on open files of a worker: the three standard
// streams, the descriptors of the runtime's poller, and room to spare.
const openFiles = 16

// closeDescriptors is step 1: it closes every descriptor other than the
// three standard streams.
//
// The runtime's poller keeps descriptors of its own once it has started.
// It starts when the program opens a file or uses a timer, which the
// program does not do before this step, or when a standard stream is in
// non-blocking mode at the start. Then closing would take the poller's
// descriptors away, so the step fails instead.
func closeDescriptors() *stepError {
	for fd := 0; fd <= 2; fd++ {
		flags, _, e := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFL, 0)
		if e != 0 {
			return &stepError{1, fmt.Sprintf("standard stream %d is not open", fd), e}
		}
		if flags&syscall.O_NONBLOCK != 0 {
			return &stepError{1, fmt.Sprintf("standard stream %d is in non-blocking mode", fd), syscall.EINVAL}
		}
	}
	if _, _, e := syscall.Syscall(sysCloseRange, 3, ^uintptr(0)>>32, 0); e != 0 {
		return &stepError{1, "the other descriptors cannot be closed", e}
	}
	return nil
}

// rlimit is the struct of prlimit64.
type rlimit struct{ cur, max uint64 }

// prlimit sets the limit of a resource of this process when set is not
// nil, and gives the old limit in old when old is not nil.
func prlimit(resource int, set, old *rlimit) syscall.Errno {
	_, _, e := syscall.RawSyscall6(syscall.SYS_PRLIMIT64, 0, uintptr(resource), uintptr(unsafe.Pointer(set)), uintptr(unsafe.Pointer(old)), 0, 0)
	return e
}

// largestAddressSpace bounds the size that addressSpace takes from the
// kernel. It is above the address space of a process with five levels of
// page tables.
const largestAddressSpace = 1 << 57

// statmPath is the file in which the kernel shows the sizes of the memory
// of this process in pages, with its closing zero byte. The first number
// is the size of the address space, the number that the kernel compares
// with the limit on the address space before it makes a new mapping.
var statmPath = [...]byte{'/', 'p', 'r', 'o', 'c', '/', 's', 'e', 'l', 'f', '/', 's', 't', 'a', 't', 'm', 0}

// addressSpace gives the size of the address space of the process in
// bytes. It reads the first number of /proc/self/statm with raw calls, so
// the runtime's poller does not start and no descriptor stays open.
//
// It changes no limit on purpose. A search over the soft limit also finds
// the size, but while the soft limit is near or below the size, every
// mapping of the process fails. Other threads of the runtime map memory
// at any moment, for example when the scheduler starts a new thread, and
// the runtime ends the process when such a mapping fails. On a loaded
// machine that happened to some starts.
func addressSpace() (uint64, syscall.Errno) {
	cwd := atFDCWD
	fd, _, e := syscall.RawSyscall6(syscall.SYS_OPENAT, uintptr(cwd), uintptr(unsafe.Pointer(&statmPath[0])), syscall.O_RDONLY|syscall.O_CLOEXEC, 0, 0, 0)
	if e != 0 {
		return 0, e
	}
	var buf [128]byte
	n, _, e := syscall.RawSyscall(syscall.SYS_READ, fd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	syscall.RawSyscall(syscall.SYS_CLOSE, fd, 0, 0)
	if e != 0 {
		return 0, e
	}
	text := buf[:n]
	end := bytes.IndexByte(text, ' ')
	if end < 0 {
		return 0, syscall.EINVAL
	}
	page := uint64(syscall.Getpagesize())
	pages, ok := parseDecimal(string(text[:end]), 1, largestAddressSpace/page)
	if !ok {
		return 0, syscall.EINVAL
	}
	return pages * page, 0
}

// setLimits is step 2. The address space may grow by workerBytes from its
// size at this moment. A core file, a file that the worker writes, locked
// memory and message queues get nothing. Each limit is set as the soft and
// the hard limit, so the worker cannot raise it again.
func setLimits(workerBytes uint64) *stepError {
	// The kernel counts the address space in whole pages, so a limit less
	// than one page above the size allows no new mapping at all. Whether
	// the runtime still needs one before the worker is ready depends on
	// the machine, such as its number of processors. So the step fails at
	// once, and such a start fails on every machine.
	if page := uint64(syscall.Getpagesize()); workerBytes < page {
		return &stepError{2, fmt.Sprintf("worker_bytes %d leaves no room for one page of %d bytes", workerBytes, page), syscall.EINVAL}
	}
	size, e := addressSpace()
	if e != 0 {
		return &stepError{2, "the size of the address space cannot be found", e}
	}
	limits := []struct {
		name     string
		resource int
		value    uint64
	}{
		{"the address space", syscall.RLIMIT_AS, size + workerBytes},
		{"the size of a core file", syscall.RLIMIT_CORE, 0},
		{"the size of a file it writes", rlimitFSize, 0},
		{"the number of open files", syscall.RLIMIT_NOFILE, openFiles},
		{"locked memory", rlimitMemlock, 0},
		{"message queues", rlimitMsgqueue, 0},
	}
	for _, l := range limits {
		if e := prlimit(l.resource, &rlimit{l.value, l.value}, nil); e != 0 {
			return &stepError{2, "the limit on " + l.name + " cannot be set", e}
		}
	}
	return nil
}

// dropRights is step 3: on every thread, the process becomes not dumpable
// and gives up the right to gain new rights. The runtime ends the process
// when the threads do not all give the same result.
func dropRights() *stepError {
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); e != 0 {
		return &stepError{3, "the process cannot be made not dumpable", e}
	}
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0); e != 0 {
		return &stepError{3, "the right to gain new rights cannot be given up", e}
	}
	return nil
}

// Landlock versions that the policy knows (interface section 7.2).
const (
	landlockFirstVersion = 6
	landlockLastVersion  = 11
)

// landlockRights are the rights that a Landlock version adds: file rights,
// network rights and scopes.
var landlockRights = []struct {
	version         uintptr
	fs, net, scopes uint64
}{
	{1, 1<<13 - 1, 0, 0},    // execute, read, write and make every kind of entry
	{2, 1 << 13, 0, 0},      // refer
	{3, 1 << 14, 0, 0},      // truncate
	{4, 0, 1<<0 | 1<<1, 0},  // bind and connect TCP
	{5, 1 << 15, 0, 0},      // ioctl on devices
	{6, 0, 0, 1<<0 | 1<<1},  // the scopes: unix sockets by abstract name, signals
	{9, 1 << 16, 0, 0},      // resolve unix sockets by path
	{10, 0, 1<<2 | 1<<3, 0}, // bind UDP, connect and send UDP
}

// rulesetAttr is struct landlock_ruleset_attr up to its field scoped. The
// later fields only quiet the log, and a short struct leaves them out.
type rulesetAttr struct {
	handledFS, handledNet, scoped uint64
}

// rightsOf gives every right of the versions from 1 to the version, and of
// no version above 11.
func rightsOf(version uintptr) rulesetAttr {
	var a rulesetAttr
	for _, r := range landlockRights {
		if r.version <= min(version, landlockLastVersion) {
			a.handledFS |= r.fs
			a.handledNet |= r.net
			a.scoped |= r.scopes
		}
	}
	return a
}

// restrictFiles is step 4. It makes a Landlock rule set that handles every
// right of the kernel's version and allows nothing, and applies it to
// every thread with one call on each thread. It never uses the kernel's
// own flag that applies a rule set to all threads.
func restrictFiles() *stepError {
	version, _, e := syscall.Syscall(sysLandlockCreateRuleset, 0, 0, 1)
	if e != 0 {
		return &stepError{4, "Landlock is not offered", e}
	}
	if version < landlockFirstVersion {
		return &stepError{4, fmt.Sprintf("Landlock version %d is below %d", version, landlockFirstVersion), 0}
	}
	attr := rightsOf(version)
	fd, _, e := syscall.Syscall(sysLandlockCreateRuleset, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if e != 0 {
		return &stepError{4, "the Landlock rule set cannot be made", e}
	}
	_, _, e = syscall.AllThreadsSyscall(sysLandlockRestrictSelf, fd, 0, 0)
	syscall.Close(int(fd))
	if e != 0 {
		return &stepError{4, "the Landlock rule set cannot be applied", e}
	}
	return nil
}

// thread is an operating system thread that waits for work. The threads
// from before are of this kind: they exist before the restriction, and
// the checks run on them to show that the restriction reaches them.
type thread struct {
	work chan func()
}

// startThread starts a goroutine that is locked to its own thread and
// waits until that has happened.
func startThread() *thread {
	t := &thread{work: make(chan func())}
	locked := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		close(locked)
		for f := range t.work {
			f()
		}
	}()
	<-locked
	return t
}

// on runs a check on the thread and gives its error number.
func (t *thread) on(check func() syscall.Errno) syscall.Errno {
	var e syscall.Errno
	t.run(func() { e = check() })
	return e
}

// run runs f on the thread and waits until it is done.
func (t *thread) run(f func()) {
	done := make(chan struct{})
	t.work <- func() {
		f()
		close(done)
	}
	<-done
}

// onNewThreads runs f on new threads and gives the results. A goroutine
// that is locked to its thread holds that thread until it ends. So when
// more goroutines are locked at once than the runtime has threads, some
// of them run on threads that the runtime started for them. When a
// locked goroutine ends, its thread ends with it.
func onNewThreads[T any](f func() T) []T {
	threads, _ := runtime.ThreadCreateProfile(nil)
	n := threads + 1
	locked := make(chan struct{}, n)
	start := make(chan struct{})
	results := make(chan T, n)
	for range n {
		go func() {
			runtime.LockOSThread()
			locked <- struct{}{}
			<-start
			results <- f()
		}()
	}
	for range n {
		<-locked
	}
	close(start)
	out := make([]T, n)
	for i := range out {
		out[i] = <-results
	}
	return out
}

// newThreadsAnswer is the last check of step 7: new threads start and
// give a result. The runtime ends the process when a thread cannot start.
func newThreadsAnswer() error {
	tids := onNewThreads(func() uintptr {
		tid, _, _ := syscall.RawSyscall(syscall.SYS_GETTID, 0, 0, 0)
		return tid
	})
	seen := make(map[uintptr]bool, len(tids))
	for _, tid := range tids {
		if tid == 0 || seen[tid] {
			return fmt.Errorf("a new thread gave the thread number %d", tid)
		}
		seen[tid] = true
	}
	return nil
}

// check is one check of the table of interface section 7.2.
type check struct {
	name string
	run  func() syscall.Errno
	want syscall.Errno
}

// runChecks runs the checks of a step in order. A check that gives
// anything else than its error number fails the step.
func runChecks(step int, checks []check) *stepError {
	for _, c := range checks {
		if got := c.run(); got != c.want {
			return &stepError{step, fmt.Sprintf("%s gave error number %d, not %d", c.name, int(got), int(c.want)), got}
		}
	}
	return nil
}

// landlockChecks are the checks of step 5.
func landlockChecks(parent int, before [2]*thread) []check {
	return []check{
		{"open the directory / for reading", openRoot, syscall.EACCES},
		{"open /dev/null for writing", openNullForWriting, syscall.EACCES},
		{"connect a TCP socket to 127.0.0.1, port 1", connectTCP, syscall.EACCES},
		{"send signal 0 to the parent", signalParent(parent), syscall.EPERM},
		{"open the directory / on the first thread from before", func() syscall.Errno { return before[0].on(openRoot) }, syscall.EACCES},
		{"open the directory / on the second thread from before", func() syscall.Errno { return before[1].on(openRoot) }, syscall.EACCES},
	}
}

// filterChecks are the checks of step 7, apart from the new threads.
func filterChecks(parent int, before [2]*thread) []check {
	return []check{
		{"open the directory /", openRoot, syscall.EPERM},
		{"open the directory / with O_PATH", openRootPath, syscall.EPERM},
		{"create a TCP socket", createTCPSocket, syscall.EPERM},
		{"create a unix socket", createUnixSocket, syscall.EPERM},
		{"send signal 0 to the parent with kill", signalParent(parent), syscall.EPERM},
		{"send signal 0 to the parent with tgkill", signalParentThread(parent), syscall.EPERM},
		{"map a page of memory with the right to execute", mapExecutable, syscall.EPERM},
		{"clone with the flags of a new process", startProcess, syscall.EPERM},
		{"open the directory / on the first thread from before", func() syscall.Errno { return before[0].on(openRoot) }, syscall.EPERM},
		{"open the directory / on the second thread from before", func() syscall.Errno { return before[1].on(openRoot) }, syscall.EPERM},
	}
}

// probeChecks are the probes of the test request that a ready child of a
// test program answers. After the restriction each must give EPERM.
func probeChecks(parent int) []check {
	return []check{
		{"open the directory /", openRoot, syscall.EPERM},
		{"open /dev/null for writing", openNullForWriting, syscall.EPERM},
		{"create a TCP socket", createTCPSocket, syscall.EPERM},
		{"send signal 0 to the parent", signalParent(parent), syscall.EPERM},
		{"map a page of memory with the right to execute", mapExecutable, syscall.EPERM},
		{"clone with the flags of a new process", startProcess, syscall.EPERM},
	}
}

// The paths of the checks, each with its closing zero byte.
var (
	rootPath = [...]byte{'/', 0}
	nullPath = [...]byte{'/', 'd', 'e', 'v', '/', 'n', 'u', 'l', 'l', 0}
)

const (
	atFDCWD = -100
	oPath   = 0x200000
)

// openAt opens a path and closes it again at once when that went through.
func openAt(path *byte, flags int) syscall.Errno {
	cwd := atFDCWD
	fd, _, e := syscall.Syscall6(syscall.SYS_OPENAT, uintptr(cwd), uintptr(unsafe.Pointer(path)), uintptr(flags|syscall.O_CLOEXEC), 0, 0, 0)
	if e == 0 {
		syscall.Close(int(fd))
	}
	return e
}

func openRoot() syscall.Errno {
	return openAt(&rootPath[0], syscall.O_RDONLY|syscall.O_DIRECTORY)
}

func openRootPath() syscall.Errno {
	return openAt(&rootPath[0], oPath|syscall.O_DIRECTORY)
}

func openNullForWriting() syscall.Errno {
	return openAt(&nullPath[0], syscall.O_WRONLY)
}

// createSocket creates a socket and closes it again at once when that
// went through.
func createSocket(family, kind int) syscall.Errno {
	fd, _, e := syscall.RawSyscall(syscall.SYS_SOCKET, uintptr(family), uintptr(kind|syscall.SOCK_CLOEXEC), 0)
	if e == 0 {
		syscall.Close(int(fd))
	}
	return e
}

func createTCPSocket() syscall.Errno  { return createSocket(syscall.AF_INET, syscall.SOCK_STREAM) }
func createUnixSocket() syscall.Errno { return createSocket(syscall.AF_UNIX, syscall.SOCK_STREAM) }

// connectTCP creates a TCP socket and connects it to 127.0.0.1, port 1.
// It gives the error number of the connect, or of the socket when that
// could not be created. Nothing listens on the port, so a connect that
// went through gives ECONNREFUSED.
func connectTCP() syscall.Errno {
	fd, _, e := syscall.RawSyscall(syscall.SYS_SOCKET, syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if e != 0 {
		return e
	}
	defer syscall.Close(int(fd))
	addr := syscall.RawSockaddrInet4{Family: syscall.AF_INET, Port: 1 << 8, Addr: [4]byte{127, 0, 0, 1}}
	_, _, e = syscall.Syscall(syscall.SYS_CONNECT, fd, uintptr(unsafe.Pointer(&addr)), unsafe.Sizeof(addr))
	return e
}

// signalParent sends the signal 0, which tests the right to send a
// signal and sends nothing, to the parent with kill.
func signalParent(parent int) func() syscall.Errno {
	return func() syscall.Errno {
		_, _, e := syscall.RawSyscall(syscall.SYS_KILL, uintptr(parent), 0, 0)
		return e
	}
}

// signalParentThread sends the signal 0 to the main thread of the parent
// with tgkill.
func signalParentThread(parent int) func() syscall.Errno {
	return func() syscall.Errno {
		_, _, e := syscall.RawSyscall(syscall.SYS_TGKILL, uintptr(parent), uintptr(parent), 0)
		return e
	}
}

// mapExecutable maps one page of memory with the right to execute, and
// unmaps it again at once when that went through.
func mapExecutable() syscall.Errno {
	page := uintptr(syscall.Getpagesize())
	addr, _, e := syscall.RawSyscall6(syscall.SYS_MMAP, 0, page, syscall.PROT_READ|syscall.PROT_EXEC, syscall.MAP_PRIVATE|syscall.MAP_ANONYMOUS, ^uintptr(0), 0)
	if e == 0 {
		syscall.RawSyscall(syscall.SYS_MUNMAP, addr, page, 0)
	}
	return e
}

// startProcess calls clone with the flags of a new process. When that went
// through, the new process ends at once, before it runs any code of the
// runtime, and this process waits for it.
//
//go:nosplit
func startProcess() syscall.Errno {
	pid, _, e := syscall.RawSyscall(syscall.SYS_CLONE, uintptr(syscall.SIGCHLD), 0, 0)
	if e != 0 {
		return e
	}
	if pid == 0 {
		syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
	}
	syscall.RawSyscall6(syscall.SYS_WAIT4, pid, 0, 0, 0, 0, 0)
	return 0
}
