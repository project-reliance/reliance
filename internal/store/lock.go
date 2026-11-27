package store

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"
)

// lockRetry is the time between two tries to take a lock that is taken.
const lockRetry = 50 * time.Millisecond

// maxHolder is the largest process number that the field holder can show.
const maxHolder = 9007199254740991

// LockedError is the error of Lock when the lock stayed taken. It wraps ErrLocked.
type LockedError struct {
	Holder int64 // the process number found in the lock file
	Known  bool  // false when the lock file held no process number
}

func (e *LockedError) Error() string {
	if e.Known {
		return fmt.Sprintf("%v by process %d", ErrLocked, e.Holder)
	}
	return ErrLocked.Error()
}

func (e *LockedError) Unwrap() error { return ErrLocked }

// ParseHolder reads the content of a lock file (section 2.4). Only 1 to 16
// decimal digits with no leading zero, for a number from 1 to
// 9007199254740991, name a holder.
func ParseHolder(content []byte) (holder int64, known bool) {
	if len(content) < 1 || len(content) > 16 || content[0] == '0' {
		return 0, false
	}
	var n int64
	for _, c := range content {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	if n > maxHolder {
		return 0, false
	}
	return n, true
}

// Lock takes the lock, waiting up to wait. When the lock stays taken the error is a *LockedError.
//
// The lock is an exclusive flock on the open file lock. It belongs to the
// open file, so it ends when unlock closes the file or when the process
// ends. With the lock, Lock writes the process number into the file and
// removes what a stopped process left in tmp.
func (s *Store) Lock(wait time.Duration) (unlock func() error, err error) {
	s.mu.RLock()
	held := s.lockFile != nil
	s.mu.RUnlock()
	if held {
		return nil, errors.New("this store is locked by this Store already")
	}

	f, err := s.openLock()
	if err != nil {
		return nil, err
	}
	// time.Now carries the clock that never jumps, and time.Since uses it.
	start := time.Now()
	for {
		err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("take the lock: %w", err)
		}
		if time.Since(start) >= wait {
			holder, known, err := readHolder(f)
			f.Close()
			if err != nil {
				return nil, err
			}
			return nil, &LockedError{Holder: holder, Known: known}
		}
		time.Sleep(lockRetry)
	}

	if err := writeHolder(f); err != nil {
		flock(f, syscall.LOCK_UN)
		f.Close()
		return nil, err
	}
	s.removeLeftovers()

	s.mu.Lock()
	s.lockFile = f
	s.mu.Unlock()

	unlock = func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lockFile != f {
			return fmt.Errorf("%w: the lock was given back already", ErrNotLocked)
		}
		s.lockFile = nil
		uerr := flock(f, syscall.LOCK_UN)
		cerr := f.Close()
		if uerr != nil {
			return fmt.Errorf("give back the lock: %w", uerr)
		}
		if cerr != nil {
			return fmt.Errorf("close the lock file: %w", cerr)
		}
		return nil
	}
	return unlock, nil
}

// openLock opens the lock file for reading and writing, against the handle
// that passed the test of Open. It must be that file, and it must still
// pass that test.
func (s *Store) openLock() (*os.File, error) {
	c, err := openFileContent(s.top.fd, "lock", s.lock, syscall.O_RDWR)
	switch {
	case errors.Is(err, errChanged):
		return nil, fmt.Errorf("%w: %v", ErrUnsafe, err)
	case err != nil:
		return nil, err
	}
	if !c.safe(s.user, noWrite) {
		c.close()
		return nil, fmt.Errorf("%w: lock is open to others", ErrUnsafe)
	}
	// The file takes over the descriptor and closes it.
	return os.NewFile(uintptr(c.fd), "lock"), nil
}

// flock applies the flock operation how to the open file f.
func flock(f *os.File, how int) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	err = rc.Control(func(fd uintptr) {
		for {
			ferr = syscall.Flock(int(fd), how)
			if ferr != syscall.EINTR {
				return
			}
		}
	})
	if err != nil {
		return err
	}
	return ferr
}

// readHolder reads the lock file once, at most 17 bytes, and gives the
// holder that it names. It makes one read call at offset 0, so the bytes
// cannot mix two contents of a file that the holder rewrites.
func readHolder(f *os.File) (int64, bool, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, false, fmt.Errorf("read the lock file: %w", err)
	}
	var content []byte
	var rerr error
	err = rc.Control(func(fd uintptr) {
		content, rerr = readOnce(func(b []byte) (int, error) {
			return syscall.Pread(int(fd), b, 0)
		})
	})
	if err == nil {
		err = rerr
	}
	if err != nil {
		return 0, false, fmt.Errorf("read the lock file: %w", err)
	}
	holder, known := ParseHolder(content)
	return holder, known, nil
}

// readOnce makes one call of read into a buffer of 17 bytes and gives what
// that call returned. It calls read again only when the call was
// interrupted. No bytes means an empty file.
func readOnce(read func([]byte) (int, error)) ([]byte, error) {
	buf := make([]byte, maxHolderBytes)
	for {
		n, err := read(buf)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n < 0 || n > len(buf) {
			return nil, fmt.Errorf("a read gave %d bytes into a buffer of %d", n, len(buf))
		}
		return buf[:n], nil
	}
}

// writeHolder empties the lock file and writes the process number into
// it, with nothing after it.
func writeHolder(f *os.File) error {
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("empty the lock file: %w", err)
	}
	if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0); err != nil {
		return fmt.Errorf("write the lock file: %w", err)
	}
	return nil
}

// removeLeftovers removes what a stopped process left in tmp. It runs only
// under the lock, when no write of this store is under way. It removes
// only entries of tmp that are not directories, and it goes into nothing,
// because the gate never makes a directory in tmp. A leftover that cannot
// be removed does no harm, because nothing in tmp is ever read as
// evidence, so failures are ignored.
func (s *Store) removeLeftovers() {
	fd, err := openDirContent(s.tmp)
	if err != nil {
		return
	}
	names, _ := readNames(fd)
	syscall.Close(fd)
	for _, name := range names {
		unlinkAt(s.tmp.fd, name)
	}
}
