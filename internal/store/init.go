package store

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// Init makes a new store at dir (section 3.2). An unusable place gives an error that wraps ErrCannotMake.
//
// Every entry is made with a call that fails when the entry exists. The
// entry tmp is made first, so of two calls that start at the same time on
// one place, only one can go on. Init never removes what it made: a place
// without store.json is not a store, and its owner removes it.
func Init(dir string, kind Kind, now time.Time) error {
	clean, ok := CleanPath(dir)
	if !ok {
		return errEmptyPath
	}
	if !kind.valid() {
		return fmt.Errorf("%q is not a kind of store", string(kind))
	}
	created := FormatTime(now)
	if _, ok := ParseTime(created); !ok {
		return fmt.Errorf("the time %v has no year from 1 to 9999", now)
	}
	user := uint32(os.Geteuid())

	// Step 1: make the directory, or use an empty one of the user.
	top, err := makeStoreDir(clean, user)
	if err != nil {
		return err
	}
	defer top.close()
	topContent, err := openDirContent(top)
	if err != nil {
		return fmt.Errorf("the store directory: %w", err)
	}
	defer syscall.Close(topContent)

	// Step 2: tmp decides between two calls on one place.
	tmp, err := makeLayoutDir(top, "tmp", user)
	if err != nil {
		return err
	}
	defer tmp.close()
	made := []*entry{tmp}

	// Step 3: the other directories and the lock file.
	for _, name := range storeDirs[:4] {
		d, err := makeLayoutDir(top, name, user)
		if err != nil {
			return err
		}
		defer d.close()
		made = append(made, d)
	}
	lock, err := createFile(top.fd, "lock")
	if errors.Is(err, syscall.EEXIST) {
		return fmt.Errorf("%w: %v", ErrCannotMake, err)
	}
	if err != nil {
		return err
	}
	defer syscall.Close(lock)

	// Step 4: flush what was made.
	for _, d := range made {
		if err := flushDir(d, "a new directory"); err != nil {
			return err
		}
	}
	if err := flush(lock); err != nil {
		return fmt.Errorf("flush lock: %w", err)
	}
	if err := flush(topContent); err != nil {
		return fmt.Errorf("flush the store directory: %w", err)
	}

	// Step 5: write the store document into tmp and flush it.
	if err := writeDocument(tmp, storeDocument(kind, created)); err != nil {
		return err
	}

	// Step 6: put it in place in one step. From here on the directory is
	// a store.
	err = placeFile(tmp.fd, "store.json", top.fd, "store.json")
	if errors.Is(err, syscall.EEXIST) {
		return fmt.Errorf("%w: store.json exists", ErrCannotMake)
	}
	if err != nil {
		return err
	}

	// Step 7: flush the store directory, tmp and the directory above.
	if err := flush(topContent); err != nil {
		return fmt.Errorf("flush the store directory: %w", err)
	}
	if err := flushDir(tmp, "tmp"); err != nil {
		return err
	}
	above, err := openAbove(top)
	if err != nil {
		return err
	}
	defer syscall.Close(above)
	if err := flush(above); err != nil {
		return fmt.Errorf("flush the directory above the store: %w", err)
	}
	return nil
}

// makeStoreDir makes the store directory at clean, or takes the directory
// that is there when it is empty and belongs to user. It gives the handle
// of the directory, whose mode is then exactly 0700. A directory that was
// there and that it refuses keeps its mode.
//
// No call makes a directory and opens it in one step, so another directory
// can take the place between the two calls. The opened directory must
// therefore be empty also when Init made the directory itself.
func makeStoreDir(clean string, user uint32) (*entry, error) {
	existed := false
	err := makeStorePath(clean)
	switch {
	case errors.Is(err, syscall.EEXIST):
		existed = true
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ENOTDIR):
		return nil, fmt.Errorf("%w: %s: %v", ErrCannotMake, clean, err)
	case err != nil:
		return nil, fmt.Errorf("make the store directory: %w", err)
	}
	if afterMake != nil {
		afterMake()
	}

	top, err := openStorePath(clean)
	switch {
	case errors.Is(err, errAbsent):
		return nil, fmt.Errorf("%w: %s %v", ErrCannotMake, clean, err)
	case err != nil:
		return nil, err
	}
	fail := func(err error) (*entry, error) {
		top.close()
		return nil, err
	}
	switch {
	case top.isLink():
		return fail(fmt.Errorf("%w: %s is a symbolic link", ErrCannotMake, clean))
	case !top.isDir():
		return fail(fmt.Errorf("%w: %s is not a directory", ErrCannotMake, clean))
	case top.st.Uid != user:
		return fail(fmt.Errorf("%w: %s belongs to another user", ErrCannotMake, clean))
	}
	if existed {
		// List first, so that a directory that is refused keeps its mode.
		empty, err := isEmptyDir(top)
		if err != nil {
			return fail(err)
		}
		if !empty {
			return fail(fmt.Errorf("%w: %s is not empty", ErrCannotMake, clean))
		}
		if err := setDirMode(top, user); err != nil {
			return fail(fmt.Errorf("the store directory: %w", err))
		}
		return top, nil
	}
	// Set the mode first, because a default access control list can make
	// the new directory impossible to list before.
	if err := setDirMode(top, user); err != nil {
		return fail(fmt.Errorf("the store directory: %w", err))
	}
	empty, err := isEmptyDir(top)
	if err != nil {
		return fail(err)
	}
	if !empty {
		return fail(fmt.Errorf("%w: %s changed while it was made", ErrCannotMake, clean))
	}
	return top, nil
}

// isEmptyDir lists the directory handle h and reports whether it holds
// no entry.
func isEmptyDir(h *entry) (bool, error) {
	fd, err := openDirContent(h)
	if err != nil {
		return false, fmt.Errorf("list the store directory: %w", err)
	}
	defer syscall.Close(fd)
	names, err := readNames(fd)
	if err != nil {
		return false, fmt.Errorf("list the store directory: %w", err)
	}
	return len(names) == 0, nil
}

// makeLayoutDir makes the directory name of the layout in the store
// directory top. A name that exists gives ErrCannotMake.
func makeLayoutDir(top *entry, name string, user uint32) (*entry, error) {
	d, err := makeDirAt(top.fd, name, user)
	if errors.Is(err, syscall.EEXIST) {
		return nil, fmt.Errorf("%w: %s exists", ErrCannotMake, name)
	}
	return d, err
}

// writeDocument writes the store document to the new file tmp/store.json
// and flushes it.
func writeDocument(tmp *entry, doc string) error {
	fd, err := createFile(tmp.fd, "store.json")
	if err != nil {
		return err
	}
	if err := writeAll(fd, []byte(doc)); err != nil {
		syscall.Close(fd)
		return fmt.Errorf("write the store document: %w", err)
	}
	if err := flush(fd); err != nil {
		syscall.Close(fd)
		return fmt.Errorf("flush the store document: %w", err)
	}
	if err := syscall.Close(fd); err != nil {
		return fmt.Errorf("close the store document: %w", err)
	}
	return nil
}
