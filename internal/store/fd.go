package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"
	"unsafe"
)

// This file holds the one layer through which the package reaches the
// entries of a store. Its rules:
//
//  1. Inside a store, every system call that takes a name gets an open
//     directory and one name. A name has no slash, is not empty, and is
//     not "." or "..". The store path itself is opened in one place,
//     openStorePath, and made in one place, makeStorePath. The name ".."
//     is used in one place, openAbove.
//  2. Every open inside a store has O_NOFOLLOW and O_CLOEXEC, so a
//     symbolic link is never followed.
//  3. An entry is first opened as a handle with O_PATH. Its kind, owner
//     and mode come from fstat on that handle, which needs no access to
//     its content.
//  4. Content is opened only when a command needs it. A file is opened by
//     its name again, and the new descriptor must show the same regular
//     file as the handle. Otherwise the entry changed in between.
//  5. An error of the operating system on an operation that a command
//     needs stays a machine failure.
//  6. A file is put in place with renameat2 and RENAME_NOREPLACE, in one
//     step from one open directory to another.
//  7. Every entry that the gate makes gets its exact mode set on the entry
//     itself, and the mode is then checked. A default access control list
//     or a set-group-ID parent can give a new entry another mode than the
//     one asked for, whatever the file creation mask.

// errBadName is given for a name that is not the name of one entry.
var errBadName = errors.New("is not the name of one entry")

// afterLook is called between opening the handle of a file and opening
// its content. Tests use it to change the entry in between. It is nil
// outside tests.
var afterLook func(name string)

// afterMake is called by Init between making the store directory by its
// path and opening that path. Tests use it to put something else at the
// path in between. It is nil outside tests.
var afterMake func()

// placeFile puts a file in place by rule 6. Tests wrap it.
var placeFile = renameNoReplace

// checkName refuses every name that is not the name of one entry.
func checkName(name string) error {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return fmt.Errorf("%q %w", name, errBadName)
	}
	return nil
}

// retry calls f again while it is interrupted by a signal.
func retry(f func() error) error {
	for {
		if err := f(); err != syscall.EINTR {
			return err
		}
	}
}

// entry is a descriptor with what fstat said about it.
type entry struct {
	fd int // -1 after close
	st syscall.Stat_t
}

// close closes the descriptor once. A closed entry has the descriptor -1,
// so every later call on it fails and never reaches another file.
func (e *entry) close() error {
	if e == nil || e.fd < 0 {
		return nil
	}
	err := syscall.Close(e.fd)
	e.fd = -1
	return err
}

func (e *entry) isDir() bool     { return e.st.Mode&syscall.S_IFMT == syscall.S_IFDIR }
func (e *entry) isRegular() bool { return e.st.Mode&syscall.S_IFMT == syscall.S_IFREG }
func (e *entry) isLink() bool    { return e.st.Mode&syscall.S_IFMT == syscall.S_IFLNK }

// safe tests the owner and the mode of the entry.
func (e *entry) safe(user uint32, forbidden fs.FileMode) bool {
	return safeEntry(e.st.Uid, user, fs.FileMode(e.st.Mode&0o777), forbidden)
}

// sameFile reports whether e and other are the same file.
func (e *entry) sameFile(other *entry) bool {
	return e.st.Dev == other.st.Dev && e.st.Ino == other.st.Ino
}

// newEntry runs fstat on fd. On a failure it closes fd.
func newEntry(fd int, what string) (*entry, error) {
	e := &entry{fd: fd}
	if err := retry(func() error { return syscall.Fstat(fd, &e.st) }); err != nil {
		e.close()
		return nil, fmt.Errorf("look at %s: %w", what, err)
	}
	return e, nil
}

// openat opens name in dir and calls it again when it is interrupted.
func openat(dir int, name string, flags int, mode uint32) (int, error) {
	var fd int
	err := retry(func() error {
		var err error
		fd, err = syscall.Openat(dir, name, flags, mode)
		return err
	})
	return fd, err
}

// openStorePath opens the handle of the store directory at the cleaned
// path. It is the one open of a path from outside the store. Nothing at
// the path gives an error that wraps errAbsent.
func openStorePath(clean string) (*entry, error) {
	fd, err := openat(atFdcwd, clean, flagOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
		return nil, fmt.Errorf("the store directory %w", errAbsent)
	}
	if err != nil {
		return nil, fmt.Errorf("look at the store directory: %w", err)
	}
	return newEntry(fd, "the store directory")
}

// makeStorePath makes the store directory at the cleaned path with mode
// 0700. The error carries the error number of the call.
func makeStorePath(clean string) error {
	return retry(func() error { return syscall.Mkdir(clean, 0o700) })
}

// openHandle opens the entry name of the directory dir as a handle, without
// following a symbolic link. A missing entry gives an error that wraps
// errAbsent.
func openHandle(dir int, name string) (*entry, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	fd, err := openat(dir, name, flagOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return nil, fmt.Errorf("%s %w", name, errAbsent)
	}
	if err != nil {
		return nil, fmt.Errorf("look at %s: %w", name, err)
	}
	return newEntry(fd, name)
}

// openDirContent opens the content of the directory handle h, to list it,
// to flush it or to set its mode.
func openDirContent(h *entry) (int, error) {
	fd, err := openat(h.fd, ".", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open a directory: %w", err)
	}
	return fd, nil
}

// openAbove opens the directory above the store directory top, to flush
// it. It is the one use of the name "..".
func openAbove(top *entry) (int, error) {
	fd, err := openat(top.fd, "..", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open the directory above the store: %w", err)
	}
	return fd, nil
}

// openFileContent opens the content of the regular file name in dir with
// flags. h is the handle of the entry, which passed its tests. The new
// descriptor must show the same regular file. If it does not, or the name
// is now a symbolic link or gone, the error wraps errChanged. The caller
// tests the owner and the mode again on the result.
func openFileContent(dir int, name string, h *entry, flags int) (*entry, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	if afterLook != nil {
		afterLook(name)
	}
	fd, err := openat(dir, name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOENT) {
		return nil, fmt.Errorf("%s %w", name, errChanged)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	c, err := newEntry(fd, name)
	if err != nil {
		return nil, err
	}
	if !c.isRegular() || !c.sameFile(h) {
		c.close()
		return nil, fmt.Errorf("%s %w", name, errChanged)
	}
	return c, nil
}

// mkdirAt makes the directory name in dir with mode 0700. The error
// carries the error number of the call, so EEXIST can be told apart.
func mkdirAt(dir int, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if err := retry(func() error { return syscall.Mkdirat(dir, name, 0o700) }); err != nil {
		return fmt.Errorf("make %s: %w", name, err)
	}
	return nil
}

// makeDirAt makes the directory name in dir by rule 7: it opens the handle
// of the new directory, tests that it is a directory of user, and sets and
// checks its mode. EEXIST from making it is returned as it is.
func makeDirAt(dir int, name string, user uint32) (*entry, error) {
	if err := mkdirAt(dir, name); err != nil {
		return nil, err
	}
	h, err := openHandle(dir, name)
	if err != nil {
		return nil, fmt.Errorf("open %s after making it: %w", name, err)
	}
	if err := setDirMode(h, user); err != nil {
		h.close()
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return h, nil
}

// setDirMode sets the mode of the directory handle h to exactly 0700 and
// checks it, by rule 7. It needs no access to the content of h.
func setDirMode(h *entry, user uint32) error {
	if !h.isDir() || h.st.Uid != user {
		return errors.New("the new entry is not a directory of the user")
	}
	empty, err := syscall.BytePtrFromString("")
	if err != nil {
		return err
	}
	err = retry(func() error {
		_, _, e := syscall.Syscall6(sysFchmodat2, uintptr(h.fd), uintptr(unsafe.Pointer(empty)), 0o700, flagAtEmptyPath, 0, 0)
		if e != 0 {
			return e
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("set the mode: %w", err)
	}
	if err := retry(func() error { return syscall.Fstat(h.fd, &h.st) }); err != nil {
		return fmt.Errorf("look at the mode: %w", err)
	}
	if !h.isDir() || h.st.Mode&0o7777 != 0o700 {
		return fmt.Errorf("the mode is %o after it was set to 700", h.st.Mode&0o7777)
	}
	return nil
}

// createFile makes the empty regular file name in dir by rule 7, open for
// reading and writing, and gives its descriptor.
func createFile(dir int, name string) (int, error) {
	if err := checkName(name); err != nil {
		return -1, err
	}
	fd, err := openat(dir, name, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return -1, fmt.Errorf("make %s: %w", name, err)
	}
	if err := setFileMode(fd); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("%s: %w", name, err)
	}
	return fd, nil
}

// setFileMode sets the mode of the open file fd to exactly 0600 and checks
// it, by rule 7.
func setFileMode(fd int) error {
	if err := retry(func() error { return syscall.Fchmod(fd, 0o600) }); err != nil {
		return fmt.Errorf("set the mode: %w", err)
	}
	var st syscall.Stat_t
	if err := retry(func() error { return syscall.Fstat(fd, &st) }); err != nil {
		return fmt.Errorf("look at the mode: %w", err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Mode&0o7777 != 0o600 {
		return fmt.Errorf("the mode is %o after it was set to 600", st.Mode&0o7777)
	}
	return nil
}

// unlinkAt removes the entry name from dir. It removes no directory.
func unlinkAt(dir int, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if err := retry(func() error { return syscall.Unlinkat(dir, name) }); err != nil {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	return nil
}

// renameNoReplace moves oldName in oldDir to newName in newDir in one step.
// It fails with EEXIST when newName exists.
func renameNoReplace(oldDir int, oldName string, newDir int, newName string) error {
	if err := checkName(oldName); err != nil {
		return err
	}
	if err := checkName(newName); err != nil {
		return err
	}
	oldPtr, err := syscall.BytePtrFromString(oldName)
	if err != nil {
		return err
	}
	newPtr, err := syscall.BytePtrFromString(newName)
	if err != nil {
		return err
	}
	err = retry(func() error {
		_, _, e := syscall.Syscall6(sysRenameat2,
			uintptr(oldDir), uintptr(unsafe.Pointer(oldPtr)),
			uintptr(newDir), uintptr(unsafe.Pointer(newPtr)),
			flagRenameNoReplace, 0)
		if e != 0 {
			return e
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("put %s in place as %s: %w", oldName, newName, err)
	}
	return nil
}

// readNames lists the names in the open directory fd, without "." and "..".
func readNames(fd int) ([]string, error) {
	var names []string
	buf := make([]byte, 16384)
	for {
		var n int
		err := retry(func() error {
			var err error
			n, err = syscall.ReadDirent(fd, buf)
			return err
		})
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return names, nil
		}
		_, _, names = syscall.ParseDirent(buf[:n], -1, names)
	}
}

// fdReader reads from an open descriptor.
type fdReader int

func (r fdReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var n int
	err := retry(func() error {
		var err error
		n, err = syscall.Read(int(r), p)
		return err
	})
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// writeAll writes all of b to the open descriptor fd.
func writeAll(fd int, b []byte) error {
	for len(b) > 0 {
		var n int
		err := retry(func() error {
			var err error
			n, err = syscall.Write(fd, b)
			return err
		})
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}

// flush flushes the open descriptor fd to disk. Every flush of the
// package goes through it, so that tests can record and fail flushes.
var flush = func(fd int) error {
	return retry(func() error { return syscall.Fsync(fd) })
}

// flushDir flushes the directory handle h to disk through its content.
func flushDir(h *entry, what string) error {
	fd, err := openDirContent(h)
	if err != nil {
		return fmt.Errorf("open %s to flush it: %w", what, err)
	}
	defer syscall.Close(fd)
	if err := flush(fd); err != nil {
		return fmt.Errorf("flush %s: %w", what, err)
	}
	return nil
}
