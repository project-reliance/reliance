package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newStore makes a store of the kind experiment in a new temporary directory.
func newStore(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "s")
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatal(err)
	}
	return dir
}

// openStore opens dir and closes it at the end of the test.
func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func wantOpenError(t *testing.T, dir string, want error) {
	t.Helper()
	s, err := Open(dir)
	if err == nil {
		s.Close()
	}
	if !errors.Is(err, want) {
		t.Errorf("Open(%q) = %v; want %v", dir, err, want)
	}
}

func TestOpenAfterInit(t *testing.T) {
	for _, kind := range []Kind{Experiment, Operator} {
		dir := filepath.Join(t.TempDir(), "s")
		if err := Init(dir, kind, storeTime.Add(900*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		s := openStore(t, dir)
		if s.Kind() != kind {
			t.Errorf("Kind = %q; want %q", s.Kind(), kind)
		}
		if !s.Created().Equal(storeTime) {
			t.Errorf("Created = %v; want %v", s.Created(), storeTime)
		}
	}
}

func TestOpenNotAStore(t *testing.T) {
	base := t.TempDir()
	wantOpenError(t, filepath.Join(base, "missing"), ErrNotAStore)
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, file, ErrNotAStore)
	empty := filepath.Join(base, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, empty, ErrNotAStore)
}

func TestOpenChangedStoreDocument(t *testing.T) {
	bs := string(rune(0x5c))
	changed := []string{
		experimentDocument + "\n",
		`{"created":"2026-12-01T14:02:00Z", "format":1,"kind":"experiment","type":"store"}`,
		`{"format":1,"created":"2026-12-01T14:02:00Z","kind":"experiment","type":"store"}`,
		`{"created":"2026-12-01T14:02:00Z","format":1,"kind":"other","type":"store"}`,
		`{"created":"2026-12-01T14:02:00Z","format":2,"kind":"experiment","type":"store"}`,
		`{"created":"2026-12-01T14:02:00Z","extra":1,"format":1,"kind":"experiment","type":"store"}`,
		`{"format":1,"kind":"experiment","type":"store"}`,
		`{"created":"2026-02-30T00:00:00Z","format":1,"kind":"experiment","type":"store"}`,
		`{"created":"2026-12-01T14:02:00Z","format":1,"k` + bs + `u0069nd":"experiment","type":"store"}`,
		``,
	}
	if !strings.Contains(changed[8], `"k`+bs+"u0069") || len(changed[8]) != len(experimentDocument)+5 {
		t.Fatalf("the escaped key was not built as intended: %q", changed[8])
	}
	for _, doc := range changed {
		dir := newStore(t)
		if err := os.WriteFile(filepath.Join(dir, "store.json"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(dir)
		if err == nil {
			s.Close()
		}
		if !errors.Is(err, ErrNotAStore) {
			t.Errorf("Open with store.json %q = %v; want ErrNotAStore", doc, err)
		}
	}
}

func TestOpenLongStoreDocument(t *testing.T) {
	dir := newStore(t)
	long := experimentDocument + strings.Repeat(" ", 5000)
	if err := os.WriteFile(filepath.Join(dir, "store.json"), []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrNotAStore)
}

func TestOpenStoreDocumentRemoved(t *testing.T) {
	dir := newStore(t)
	if err := os.Remove(filepath.Join(dir, "store.json")); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrNotAStore)
}

func TestOpenStoreDirectoryMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o750, 0o704, 0o770} {
		dir := newStore(t)
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		wantOpenError(t, dir, ErrUnsafe)
	}
}

func TestOpenReadOnlyStore(t *testing.T) {
	dir := newStore(t)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	restoreMode(t, dir)
	openStore(t, dir)
}

func TestOpenThroughSymbolicLink(t *testing.T) {
	dir := newStore(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, link + "/", link + "/."} {
		wantOpenError(t, p, ErrUnsafe)
	}
}

func TestOpenStoreDocumentMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o620, 0o602} {
		dir := newStore(t)
		if err := os.Chmod(filepath.Join(dir, "store.json"), mode); err != nil {
			t.Fatal(err)
		}
		wantOpenError(t, dir, ErrUnsafe)
	}
	dir := newStore(t)
	if err := os.Chmod(filepath.Join(dir, "store.json"), 0o640); err != nil {
		t.Fatal(err)
	}
	openStore(t, dir)
}

func TestOpenStoreDocumentSymbolicLink(t *testing.T) {
	dir := newStore(t)
	copyPath := filepath.Join(t.TempDir(), "copy.json")
	if err := os.WriteFile(copyPath, []byte(experimentDocument), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(dir, "store.json")
	if err := os.Remove(doc); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(copyPath, doc); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)
}

func TestOpenObjectsMode(t *testing.T) {
	dir := newStore(t)
	if err := os.Chmod(filepath.Join(dir, "objects"), 0o770); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)
}

func TestOpenObjectsSymbolicLink(t *testing.T) {
	dir := newStore(t)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	objects := filepath.Join(dir, "objects")
	if err := os.Remove(objects); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, objects); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)
}

func TestOpenMissingEntries(t *testing.T) {
	dir := newStore(t)
	if err := os.Remove(filepath.Join(dir, "tmp")); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)

	dir = newStore(t)
	if err := os.Remove(filepath.Join(dir, "lock")); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)

	dir = newStore(t)
	lock := filepath.Join(dir, "lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)
}

func TestSafeEntryOtherOwner(t *testing.T) {
	user := uint32(os.Geteuid())
	if safeEntry(user+1, user, 0o700, noAccess) {
		t.Errorf("an entry of another owner is safe")
	}
	if !safeEntry(user, user, 0o700, noAccess) {
		t.Errorf("an entry of the user with mode 0700 is not safe")
	}
	if safeEntry(user, user, 0o720, noWrite) || !safeEntry(user, user, 0o744, noWrite) {
		t.Errorf("the write test is wrong")
	}
}

func TestOpenWritesNothing(t *testing.T) {
	dir := newStore(t)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	doc := filepath.Join(dir, "store.json")
	for _, p := range []string{doc, dir} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{doc, dir} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.ModTime().Equal(old) {
			t.Errorf("%s was changed by Open", p)
		}
	}
}
