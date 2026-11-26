package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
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

	// Step 1: make the directory, or use an empty one of the user.
	existed, err := makeStoreDir(clean)
	if err != nil {
		return err
	}
	root, info, err := openStoreDir(clean)
	if err != nil {
		return entryProblem(err, ErrCannotMake, clean)
	}
	defer root.Close()
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%w: %s belongs to another user", ErrCannotMake, clean)
	}
	top, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("open the store directory: %w", err)
	}
	defer top.Close()
	if existed {
		names, err := top.Readdirnames(1)
		if err != nil && err != io.EOF {
			return fmt.Errorf("list the store directory: %w", err)
		}
		if len(names) > 0 {
			return fmt.Errorf("%w: %s is not empty", ErrCannotMake, clean)
		}
	}
	if err := top.Chmod(0o700); err != nil {
		return fmt.Errorf("set the mode of the store directory: %w", err)
	}

	// Step 2: tmp decides between two calls on one place.
	tmp, err := makeDir(root, "tmp")
	if err != nil {
		return err
	}
	defer tmp.Close()
	made := []*os.Root{tmp}

	// Step 3: the other directories and the lock file.
	for _, name := range storeDirs[:4] {
		d, err := makeDir(root, name)
		if err != nil {
			return err
		}
		defer d.Close()
		made = append(made, d)
	}
	lock, err := makeFile(root, "lock")
	if err != nil {
		return err
	}
	defer lock.Close()

	// Step 4: flush what was made.
	for _, d := range made {
		if err := syncRoot(d); err != nil {
			return err
		}
	}
	if err := lock.Sync(); err != nil {
		return fmt.Errorf("flush lock: %w", err)
	}
	if err := top.Sync(); err != nil {
		return fmt.Errorf("flush the store directory: %w", err)
	}

	// Step 5: write the store document into tmp.
	doc, err := makeFile(tmp, "store.json")
	if err != nil {
		return err
	}
	defer doc.Close()
	if _, err := doc.WriteString(storeDocument(kind, created)); err != nil {
		return fmt.Errorf("write the store document: %w", err)
	}
	if err := doc.Sync(); err != nil {
		return fmt.Errorf("flush the store document: %w", err)
	}

	// Step 6: put it in place. From here on the directory is a store.
	if err := root.Link("tmp/store.json", "store.json"); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: store.json exists", ErrCannotMake)
		}
		return fmt.Errorf("put store.json in place: %w", err)
	}
	// Once store.json is there, a process that takes the lock may already
	// have removed the file from tmp. That is no failure.
	if err := tmp.Remove("store.json"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the store document from tmp: %w", err)
	}

	// Step 7: flush the store directory and the directory above it.
	if err := top.Sync(); err != nil {
		return fmt.Errorf("flush the store directory: %w", err)
	}
	if err := syncRoot(tmp); err != nil {
		return err
	}
	return syncParent(clean)
}

// makeStoreDir makes the store directory when nothing is at clean. It
// reports whether a directory was there already.
func makeStoreDir(clean string) (existed bool, err error) {
	fi, err := os.Lstat(clean)
	if err == nil {
		if fi.Mode()&fs.ModeSymlink != 0 {
			return false, fmt.Errorf("%w: %s is a symbolic link", ErrCannotMake, clean)
		}
		if !fi.IsDir() {
			return false, fmt.Errorf("%w: %s is not a directory", ErrCannotMake, clean)
		}
		return true, nil
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return false, fmt.Errorf("look at %s: %w", clean, err)
	}
	if err := os.Mkdir(clean, 0o700); err != nil {
		if errors.Is(err, syscall.EEXIST) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
			return false, fmt.Errorf("%w: %v", ErrCannotMake, err)
		}
		return false, fmt.Errorf("make the store directory: %w", err)
	}
	return false, nil
}

// makeDir makes the directory name in parent with mode 0700 and opens it.
func makeDir(parent *os.Root, name string) (*os.Root, error) {
	if err := parent.Mkdir(name, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%w: %s exists", ErrCannotMake, name)
		}
		return nil, fmt.Errorf("make %s: %w", name, err)
	}
	dir, _, err := openDirEntry(parent, name)
	if err != nil {
		return nil, fmt.Errorf("open %s after making it: %w", name, err)
	}
	// The mode of a new entry depends on the umask. Set it exactly.
	if err := chmodRoot(dir, 0o700); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// makeFile makes the empty regular file name in parent with mode 0600.
func makeFile(parent *os.Root, name string) (*os.File, error) {
	f, err := parent.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("%w: %s exists", ErrCannotMake, name)
		}
		return nil, fmt.Errorf("make %s: %w", name, err)
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, fmt.Errorf("set the mode of %s: %w", name, err)
	}
	return f, nil
}

// syncParent flushes the directory that holds the store directory. The
// name ".." in the store directory is that directory, whatever the path
// went through to reach it.
func syncParent(clean string) error {
	parent := clean + "/.."
	if clean == "/" {
		parent = "/"
	}
	d, err := os.Open(parent)
	if err != nil {
		return fmt.Errorf("open the directory above the store: %w", err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("flush the directory above the store: %w", err)
	}
	return nil
}
