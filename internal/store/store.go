// Package store keeps the evidence of the gate in one directory. The
// directory must be safe from other users, every object in it is named by
// the SHA-256 of its bytes, and one writer at a time holds its lock.
//
// Everything inside a store is reached from the open store directory, one
// name at a time, and every test of an entry is made on the opened entry.
// So the entry that passed a test is the entry that is used.
package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Kind is the kind of a store. It is set when the store is made.
type Kind string

const (
	Experiment Kind = "experiment"
	Operator   Kind = "operator"
)

func (k Kind) valid() bool {
	return k == Experiment || k == Operator
}

// MaxObjectBytes is the largest size of one object.
const MaxObjectBytes = 67108864

// Each of these errors stands for one fixed problem of docs/interface.md section 1.4.
// Any error of this package that wraps none of them is a machine failure.
var (
	ErrNotAStore       = errors.New("not a store")
	ErrUnsafe          = errors.New("store is not safe")
	ErrLocked          = errors.New("store is locked")
	ErrEvidenceMissing = errors.New("evidence missing")
	ErrCannotMake      = errors.New("cannot make a store here")
)

// These two errors report a wrong use of the package by its caller.
var (
	ErrNotLocked = errors.New("the store is not locked by this process")
	ErrTooLarge  = errors.New("the object is larger than the size limit")
)

// errEmptyPath is given for the empty store path. The command line is
// tested for it first, so it never reaches the file system.
var errEmptyPath = errors.New("the store path is empty")

// These errors describe what a look at one entry found. Callers turn them
// into the problem that their step defines.
var (
	errAbsent    = errors.New("is absent")
	errLink      = errors.New("is a symbolic link")
	errWrongKind = errors.New("is of the wrong kind")
	errChanged   = errors.New("changed while it was opened")
)

// The permission bits that the group and others must not have.
const (
	noAccess fs.FileMode = 0o077 // the store directory
	noWrite  fs.FileMode = 0o022 // every entry inside it
)

// The sizes of reads that the specification limits.
const (
	maxDocumentBytes = 4096
	maxHolderBytes   = 17
)

// The names of the layout, apart from store.json.
var storeDirs = []string{"objects", "lines", "counts", "cache", "tmp"}

// Store is an opened store directory. It keeps the directory open until Close.
type Store struct {
	root    *os.Root
	objects *os.Root
	lines   *os.Root
	counts  *os.Root
	cache   *os.Root
	tmp     *os.Root

	// lockInfo describes the lock file that passed the test of Open.
	lockInfo fs.FileInfo
	kind     Kind
	created  time.Time
	user     uint32

	// mu guards lockFile. Put holds it for reading for its whole run,
	// so the lock cannot be given back while an object is written.
	mu       sync.RWMutex
	lockFile *os.File
}

// Open runs the test of section 2.2. It writes nothing.
func Open(dir string) (*Store, error) {
	clean, ok := CleanPath(dir)
	if !ok {
		return nil, errEmptyPath
	}
	root, info, err := openStoreDir(clean)
	switch {
	case errors.Is(err, errAbsent), errors.Is(err, errWrongKind):
		return nil, fmt.Errorf("%w: %s %v", ErrNotAStore, clean, err)
	case errors.Is(err, errLink), errors.Is(err, errChanged):
		return nil, fmt.Errorf("%w: %s %v", ErrUnsafe, clean, err)
	case err != nil:
		return nil, err
	}
	s := &Store{root: root, user: uint32(os.Geteuid())}
	if err := s.test(info); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// test runs steps 2 to 5 of section 2.2 on the open store directory.
func (s *Store) test(info fs.FileInfo) error {
	if !entrySafe(info, s.user, noAccess) {
		return fmt.Errorf("%w: the store directory is open to others", ErrUnsafe)
	}

	f, fi, err := openFileEntry(s.root, "store.json", os.O_RDONLY)
	switch {
	case errors.Is(err, errAbsent):
		return fmt.Errorf("%w: store.json %v", ErrNotAStore, err)
	case err != nil:
		return entryProblem(err, ErrUnsafe, "store.json")
	}
	defer f.Close()
	if !entrySafe(fi, s.user, noWrite) {
		return fmt.Errorf("%w: store.json is open to others", ErrUnsafe)
	}
	doc, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes))
	if err != nil {
		return fmt.Errorf("read store.json: %w", err)
	}
	kind, created, ok := parseStoreDocument(doc)
	if !ok {
		return fmt.Errorf("%w: store.json is not a store document", ErrNotAStore)
	}
	s.kind, s.created = kind, created

	lock, lockInfo, err := openFileEntry(s.root, "lock", os.O_RDONLY)
	if err != nil {
		return entryProblem(err, ErrUnsafe, "lock")
	}
	lock.Close()
	if !entrySafe(lockInfo, s.user, noWrite) {
		return fmt.Errorf("%w: lock is open to others", ErrUnsafe)
	}
	s.lockInfo = lockInfo

	dirs := []**os.Root{&s.objects, &s.lines, &s.counts, &s.cache, &s.tmp}
	for i, name := range storeDirs {
		dir, fi, err := openDirEntry(s.root, name)
		if err != nil {
			return entryProblem(err, ErrUnsafe, name)
		}
		*dirs[i] = dir
		if !entrySafe(fi, s.user, noWrite) {
			return fmt.Errorf("%w: %s is open to others", ErrUnsafe, name)
		}
	}
	return nil
}

// Close closes the store directory and the directories opened below it.
func (s *Store) Close() error {
	var first error
	for _, r := range []*os.Root{s.objects, s.lines, s.counts, s.cache, s.tmp, s.root} {
		if r == nil {
			continue
		}
		if err := r.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Kind gives the kind of the store.
func (s *Store) Kind() Kind { return s.kind }

// Created gives the time at which the store was made, in UTC.
func (s *Store) Created() time.Time { return s.created }

// openStoreDir looks at the store directory with Lstat, opens it, and
// makes sure that the opened directory is the entry that was looked at.
func openStoreDir(clean string) (*os.Root, fs.FileInfo, error) {
	fi, err := os.Lstat(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, nil, errAbsent
		}
		return nil, nil, fmt.Errorf("look at the store directory: %w", err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return nil, nil, errLink
	}
	if !fi.IsDir() {
		return nil, nil, errWrongKind
	}
	root, err := os.OpenRoot(clean)
	if err != nil {
		return nil, nil, fmt.Errorf("open the store directory: %w", err)
	}
	st, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, nil, fmt.Errorf("look at the store directory: %w", err)
	}
	if !os.SameFile(fi, st) {
		root.Close()
		return nil, nil, errChanged
	}
	return root, st, nil
}

// openDirEntry opens the directory name in parent. It looks at the entry
// without following a symbolic link, requires a directory, opens it, and
// makes sure that the opened directory is the entry that was looked at.
// The FileInfo describes the opened directory.
func openDirEntry(parent *os.Root, name string) (*os.Root, fs.FileInfo, error) {
	fi, err := parent.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, errAbsent
		}
		return nil, nil, fmt.Errorf("look at %s: %w", name, err)
	}
	if !fi.IsDir() {
		return nil, nil, errWrongKind
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, errAbsent
		}
		return nil, nil, fmt.Errorf("open %s: %w", name, err)
	}
	st, err := dir.Stat(".")
	if err != nil {
		dir.Close()
		return nil, nil, fmt.Errorf("look at %s: %w", name, err)
	}
	if !os.SameFile(fi, st) || !st.IsDir() {
		dir.Close()
		return nil, nil, errChanged
	}
	return dir, st, nil
}

// openFileEntry opens the regular file name in parent with flag, in the
// same way as openDirEntry opens a directory. The file is opened without
// waiting, so an entry that turned into a pipe cannot block the open.
func openFileEntry(parent *os.Root, name string, flag int) (*os.File, fs.FileInfo, error) {
	fi, err := parent.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, errAbsent
		}
		return nil, nil, fmt.Errorf("look at %s: %w", name, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, errWrongKind
	}
	f, err := parent.OpenFile(name, flag|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, errAbsent
		}
		return nil, nil, fmt.Errorf("open %s: %w", name, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("look at %s: %w", name, err)
	}
	if !os.SameFile(fi, st) || !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, errChanged
	}
	return f, st, nil
}

// entryProblem turns what a look at an entry found into the problem p.
// An error of the operating system is returned as it is.
func entryProblem(err, p error, name string) error {
	if errors.Is(err, errAbsent) || errors.Is(err, errLink) ||
		errors.Is(err, errWrongKind) || errors.Is(err, errChanged) {
		return fmt.Errorf("%w: %s %v", p, name, err)
	}
	return err
}

// entrySafe tests the owner and the mode of an opened entry.
func entrySafe(fi fs.FileInfo, user uint32, forbidden fs.FileMode) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return safeEntry(st.Uid, user, fi.Mode().Perm(), forbidden)
}

// safeEntry reports whether an entry with this owner and these permission
// bits is safe: it belongs to the user, and it has none of the forbidden bits.
func safeEntry(owner, user uint32, perm, forbidden fs.FileMode) bool {
	return owner == user && perm&forbidden == 0
}

// The parts of the canonical text of a store document, around the time
// and the kind.
const (
	docStart  = `{"created":"`
	docMiddle = `","format":1,"kind":"`
	docEnd    = `","type":"store"}`
)

// storeDocument gives the canonical text of the store document.
func storeDocument(kind Kind, created string) string {
	return docStart + created + docMiddle + string(kind) + docEnd
}

// parseStoreDocument accepts exactly the canonical text of a store
// document and nothing after it.
func parseStoreDocument(b []byte) (Kind, time.Time, bool) {
	s := string(b)
	rest, ok := strings.CutPrefix(s, docStart)
	if !ok || len(rest) < len(timeLayout) {
		return "", time.Time{}, false
	}
	created, ok := ParseTime(rest[:len(timeLayout)])
	if !ok {
		return "", time.Time{}, false
	}
	rest, ok = strings.CutPrefix(rest[len(timeLayout):], docMiddle)
	if !ok {
		return "", time.Time{}, false
	}
	for _, kind := range []Kind{Experiment, Operator} {
		if rest == string(kind)+docEnd {
			return kind, created, true
		}
	}
	return "", time.Time{}, false
}

// syncRoot flushes the directory r to disk.
func syncRoot(r *os.Root) error {
	d, err := r.Open(".")
	if err != nil {
		return fmt.Errorf("open %s to flush it: %w", r.Name(), err)
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("flush %s: %w", r.Name(), err)
	}
	return nil
}
