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

// The two root files of the layer.
var rootNames = []string{"layer.json", "registry.json"}

// The names that are not root files of the layer, among them the entries
// of the layout and names that leave the store directory.
var notRootNames = []string{"store.json", "lock", "objects", "tmp", "", ".", "..", "../registry.json", "sub/layer.json", "Layer.json", "registry.json.tmp"}

func TestReadRootAbsent(t *testing.T) {
	s := openStore(t, newStore(t))
	for _, name := range rootNames {
		if _, err := s.ReadRoot(name); !errors.Is(err, ErrAbsent) {
			t.Errorf("ReadRoot(%q) = %v; want ErrAbsent", name, err)
		}
	}
}

func TestReplaceRootThenReadRoot(t *testing.T) {
	dir, s := lockedStore(t)
	for _, name := range rootNames {
		for _, data := range []string{"first", "the second content", ""} {
			if err := s.ReplaceRoot(name, []byte(data)); err != nil {
				t.Fatalf("ReplaceRoot(%q) = %v", name, err)
			}
			got, err := s.ReadRoot(name)
			if err != nil {
				t.Fatalf("ReadRoot(%q) = %v", name, err)
			}
			if string(got) != data {
				t.Errorf("ReadRoot(%q) = %q; want %q", name, got, data)
			}
			if m := exactMode(t, filepath.Join(dir, name)); m != 0o600 {
				t.Errorf("%s has mode %o; want 600", name, m)
			}
		}
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %v after ReplaceRoot", got)
	}
}

func TestReplaceRootWithoutLock(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	if err := s.ReplaceRoot("registry.json", []byte("x")); !errors.Is(err, ErrNotLocked) {
		t.Fatalf("ReplaceRoot = %v; want ErrNotLocked", err)
	}
	unlock := lockStore(t, s, 0)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceRoot("registry.json", []byte("x")); !errors.Is(err, ErrNotLocked) {
		t.Fatalf("ReplaceRoot after unlock = %v; want ErrNotLocked", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "registry.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("registry.json is there after ReplaceRoot without the lock: %v", err)
	}
	for _, name := range []string{"tmp", "objects"} {
		if got := entryNames(t, filepath.Join(dir, name)); len(got) != 0 {
			t.Errorf("%s holds %v", name, got)
		}
	}
}

func TestRootRefusesOtherNames(t *testing.T) {
	dir, s := lockedStore(t)
	before, err := os.ReadFile(filepath.Join(dir, "store.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range notRootNames {
		if _, err := s.ReadRoot(name); err == nil || errors.Is(err, ErrAbsent) {
			t.Errorf("ReadRoot(%q) = %v; want a refusal", name, err)
		}
		if err := s.ReplaceRoot(name, []byte("x")); err == nil {
			t.Errorf("ReplaceRoot(%q) was not refused", name)
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, "store.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("store.json changed: %q", after)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %v", got)
	}
}

func TestReadRootRefusesUnsafeEntries(t *testing.T) {
	tests := []struct {
		name  string
		place func(t *testing.T, path string)
	}{
		{"a symbolic link to a good file", func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(target, []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"a dangling symbolic link", func(t *testing.T, path string) {
			if err := os.Symlink(filepath.Join(t.TempDir(), "none"), path); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory", func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"a file the group can write", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o620); err != nil {
				t.Fatal(err)
			}
		}},
		{"a file others can write", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o602); err != nil {
				t.Fatal(err)
			}
		}},
		{"a file over the size limit", func(t *testing.T, path string) {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, MaxObjectBytes+1); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := newStore(t)
			tc.place(t, filepath.Join(dir, "registry.json"))
			s := openStore(t, dir)
			got, err := s.ReadRoot("registry.json")
			if !errors.Is(err, ErrEvidenceMissing) {
				t.Fatalf("ReadRoot = %q, %v; want ErrEvidenceMissing", got, err)
			}
		})
	}
}

func TestReadRootAtTheSizeLimit(t *testing.T) {
	dir := newStore(t)
	path := filepath.Join(dir, "layer.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, MaxObjectBytes); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, dir)
	got, err := s.ReadRoot("layer.json")
	if err != nil || len(got) != MaxObjectBytes {
		t.Fatalf("ReadRoot = %d bytes, %v; want %d bytes", len(got), err, MaxObjectBytes)
	}
}

// ReplaceRoot replaces a symbolic link at the name itself and never
// writes through it.
func TestReplaceRootOverSymbolicLink(t *testing.T) {
	dir, s := lockedStore(t)
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "registry.json")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceRoot("registry.json", []byte("inside")); err != nil {
		t.Fatalf("ReplaceRoot = %v", err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.Mode().IsRegular() {
		t.Errorf("registry.json is %v after ReplaceRoot; want a regular file", fi.Mode())
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "outside" {
		t.Errorf("the target of the link holds %q, %v", b, err)
	}
	if b, err := s.ReadRoot("registry.json"); err != nil || string(b) != "inside" {
		t.Errorf("ReadRoot = %q, %v", b, err)
	}
}

func TestReplaceRootTooLarge(t *testing.T) {
	dir, s := lockedStore(t)
	if err := s.ReplaceRoot("layer.json", make([]byte, MaxObjectBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReplaceRoot = %v; want ErrTooLarge", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "layer.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("layer.json is there: %v", err)
	}
}

// A failed flush of the new file leaves the old file in place.
func TestReplaceRootFailedFlushKeepsOldFile(t *testing.T) {
	dir, s := lockedStore(t)
	if err := s.ReplaceRoot("registry.json", []byte("old")); err != nil {
		t.Fatal(err)
	}
	real := flush
	flush = func(fd int) error { return errors.New("the disk is gone") }
	t.Cleanup(func() { flush = real })
	if err := s.ReplaceRoot("registry.json", []byte("new")); err == nil {
		t.Fatal("ReplaceRoot gave no error when the flush failed")
	}
	flush = real
	if b, err := s.ReadRoot("registry.json"); err != nil || string(b) != "old" {
		t.Errorf("ReadRoot = %q, %v; want the old content", b, err)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %v", got)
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
