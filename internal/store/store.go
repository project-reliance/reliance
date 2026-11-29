// Package store keeps the evidence of the gate in one directory. The
// directory must be safe from other users, every object in it is named by
// the SHA-256 of its bytes, and one writer at a time holds its lock.
//
// Everything inside a store is reached from the open store directory, one
// name at a time, and every test of an entry is made on the opened entry.
// So the entry that passed a test is the entry that is used. The file
// fd.go holds the one layer that does this.
//
// The mode of every entry that the package makes is set and checked on the
// entry itself. So the mode does not depend on the file creation mask of
// the process, on a default access control list, or on a set-group-ID
// parent.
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

// ErrUnknownObject is wrapped, together with ErrEvidenceMissing, by the
// error of Get when the directory of two digits or the file of the object
// is absent. A command that took the name from its command line reports
// unknown object (docs/interface.md section 9.2). Every other caller keeps
// evidence missing, because an object that another object names must be
// there.
var ErrUnknownObject = errors.New("unknown object")

// These two errors report a wrong use of the package by its caller.
var (
	ErrNotLocked = errors.New("the store is not locked by this process")
	ErrTooLarge  = errors.New("the object is larger than the size limit")
)

// errEmptyPath is given for the empty store path. The command line is
// tested for it first, so it never reaches the file system.
var errEmptyPath = errors.New("the store path is empty")

// These errors describe what the layer found at a name. Callers turn them
// into the problem that their step defines.
var (
	errAbsent  = errors.New("is absent")
	errChanged = errors.New("changed while it was opened")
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

// The names of the layout, apart from store.json and lock.
var storeDirs = []string{"objects", "lines", "counts", "cache", "tmp"}

// Store is an opened store directory. It keeps handles on the store
// directory, on the five directories of the layout and on lock until
// Close. A handle gives no access to content.
type Store struct {
	top     *entry
	objects *entry
	lines   *entry
	counts  *entry
	cache   *entry
	tmp     *entry
	lock    *entry

	kind    Kind
	created time.Time
	user    uint32

	// mu guards lockFile. Put holds it for reading for its whole run,
	// so the lock cannot be given back while an object is written.
	mu       sync.RWMutex
	lockFile *os.File

	// makeMu is held while Put makes a directory of two digits and sets
	// its mode, so that another Put of this Store never uses it before.
	makeMu sync.Mutex
}

// Open runs the test of section 2.2. It writes nothing, and it opens no
// content apart from store.json.
func Open(dir string) (*Store, error) {
	clean, ok := CleanPath(dir)
	if !ok {
		return nil, errEmptyPath
	}
	top, err := openStorePath(clean)
	switch {
	case errors.Is(err, errAbsent):
		return nil, fmt.Errorf("%w: %s %v", ErrNotAStore, clean, err)
	case err != nil:
		return nil, err
	}
	s := &Store{top: top, user: uint32(os.Geteuid())}
	if err := s.test(clean); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// test runs steps 1 to 5 of section 2.2 on the handle of the store
// directory.
func (s *Store) test(clean string) error {
	switch {
	case s.top.isLink():
		return fmt.Errorf("%w: %s is a symbolic link", ErrUnsafe, clean)
	case !s.top.isDir():
		return fmt.Errorf("%w: %s is not a directory", ErrNotAStore, clean)
	case !s.top.safe(s.user, noAccess):
		return fmt.Errorf("%w: the store directory is open to others", ErrUnsafe)
	}

	if err := s.readDocument(); err != nil {
		return err
	}

	lock, err := s.openLayoutEntry("lock")
	if err != nil {
		return err
	}
	s.lock = lock
	if !lock.isRegular() || !lock.safe(s.user, noWrite) {
		return fmt.Errorf("%w: lock is not a regular file of the user, closed to others", ErrUnsafe)
	}

	dirs := []**entry{&s.objects, &s.lines, &s.counts, &s.cache, &s.tmp}
	for i, name := range storeDirs {
		d, err := s.openLayoutEntry(name)
		if err != nil {
			return err
		}
		*dirs[i] = d
		if !d.isDir() || !d.safe(s.user, noWrite) {
			return fmt.Errorf("%w: %s is not a directory of the user, closed to others", ErrUnsafe, name)
		}
	}
	return nil
}

// openLayoutEntry opens the handle of the layout entry name. A missing
// entry is not safe.
func (s *Store) openLayoutEntry(name string) (*entry, error) {
	e, err := openHandle(s.top.fd, name)
	if errors.Is(err, errAbsent) {
		return nil, fmt.Errorf("%w: %v", ErrUnsafe, err)
	}
	return e, err
}

// readDocument runs steps 3 and 4 of section 2.2: it tests store.json on
// its handle, opens its content, tests it again, and reads it.
func (s *Store) readDocument() error {
	h, err := openHandle(s.top.fd, "store.json")
	switch {
	case errors.Is(err, errAbsent):
		return fmt.Errorf("%w: %v", ErrNotAStore, err)
	case err != nil:
		return err
	}
	defer h.close()
	if !h.isRegular() || !h.safe(s.user, noWrite) {
		return fmt.Errorf("%w: store.json is not a regular file of the user, closed to others", ErrUnsafe)
	}
	c, err := openFileContent(s.top.fd, "store.json", h, syscall.O_RDONLY)
	switch {
	case errors.Is(err, errChanged):
		return fmt.Errorf("%w: %v", ErrUnsafe, err)
	case err != nil:
		return err
	}
	defer c.close()
	if !c.safe(s.user, noWrite) {
		return fmt.Errorf("%w: store.json is open to others", ErrUnsafe)
	}
	doc, err := io.ReadAll(io.LimitReader(fdReader(c.fd), maxDocumentBytes))
	if err != nil {
		return fmt.Errorf("read store.json: %w", err)
	}
	kind, created, ok := parseStoreDocument(doc)
	if !ok {
		return fmt.Errorf("%w: store.json is not a store document", ErrNotAStore)
	}
	s.kind, s.created = kind, created
	return nil
}

// Close closes the handles of the store. Every later use of the Store
// fails with an error of the operating system.
func (s *Store) Close() error {
	var first error
	for _, e := range []*entry{s.lock, s.objects, s.lines, s.counts, s.cache, s.tmp, s.top} {
		if err := e.close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Kind gives the kind of the store.
func (s *Store) Kind() Kind { return s.kind }

// Created gives the time at which the store was made, in UTC.
func (s *Store) Created() time.Time { return s.created }

// ErrAbsent is the error of ReadRoot when nothing is at the name.
var ErrAbsent = errors.New("absent")

// ReadRoot reads one of the fixed root files "layer.json" or "registry.json"
// of the store, by the reading steps of interface section 2.3 (no link
// followed, regular file, owned by the effective user, not writable by group
// or others, at most MaxObjectBytes). An absent file gives ErrAbsent.
//
// Every other failure of those steps wraps ErrEvidenceMissing. Any other
// name is refused, so no name from outside reaches the store directory.
func (s *Store) ReadRoot(name string) ([]byte, error) {
	if !isRootFile(name) {
		return nil, fmt.Errorf("%q is not a root file of the layer", name)
	}
	h, err := openHandle(s.top.fd, name)
	switch {
	case errors.Is(err, errAbsent):
		return nil, fmt.Errorf("%w: %s", ErrAbsent, name)
	case err != nil:
		return nil, err
	}
	defer h.close()
	if !h.isRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrEvidenceMissing, name)
	}
	if !h.safe(s.user, noWrite) {
		return nil, fmt.Errorf("%w: %s is open to others", ErrEvidenceMissing, name)
	}
	c, err := openFileContent(s.top.fd, name, h, syscall.O_RDONLY)
	switch {
	case errors.Is(err, errChanged):
		return nil, fmt.Errorf("%w: %v", ErrEvidenceMissing, err)
	case err != nil:
		return nil, err
	}
	defer c.close()
	if !c.safe(s.user, noWrite) {
		return nil, fmt.Errorf("%w: %s is open to others", ErrEvidenceMissing, name)
	}
	data, err := io.ReadAll(io.LimitReader(fdReader(c.fd), MaxObjectBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if tooLarge(int64(len(data))) {
		return nil, fmt.Errorf("%w: %s is too large", ErrEvidenceMissing, name)
	}
	return data, nil
}

// ReplaceRoot replaces one of those two files: write to a new file in tmp/,
// flush it, rename it over the name, flush the store directory. The caller
// holds the lock. Any other name is refused.
//
// These two files are the only ones that the layer replaces, so this is the
// one rename of the package that may replace a name. A link at the name is
// replaced itself and never followed. A failure before the rename leaves the
// old file in place.
func (s *Store) ReplaceRoot(name string, data []byte) error {
	if !isRootFile(name) {
		return fmt.Errorf("%q is not a root file of the layer", name)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lockFile == nil {
		return ErrNotLocked
	}
	if tooLarge(int64(len(data))) {
		return fmt.Errorf("%w: %d bytes", ErrTooLarge, len(data))
	}
	tmpName, err := s.writeTemp(data)
	if err != nil {
		return err
	}
	err = retry(func() error { return syscall.Renameat(s.tmp.fd, tmpName, s.top.fd, name) })
	if err != nil {
		unlinkAt(s.tmp.fd, tmpName)
		return fmt.Errorf("put %s in place: %w", name, err)
	}
	if err := flushDir(s.top, "the store directory"); err != nil {
		return err
	}
	return flushDir(s.tmp, "tmp")
}

// isRootFile reports whether name is one of the two root files of the layer.
func isRootFile(name string) bool {
	return name == "layer.json" || name == "registry.json"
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
